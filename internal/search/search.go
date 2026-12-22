// Package search runs permission-filtered code searches against the Zoekt webserver and
// shapes the results (ADR-5 in docs/architecture.md). The API (GIT-12) and the MCP server
// (GIT-13) both call Service; the HTTP contract is docs/openapi.yaml.
//
// Permission model: the caller resolves the user's readable-project set with internal/authz
// and passes it in. The Zoekt query carries that set as its RepoIDs allow-list, so ranking and
// limits only ever see readable repositories, and every result is checked against the set
// again before it is returned.
package search

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/sourcegraph/zoekt"
	"github.com/sourcegraph/zoekt/languages"

	"github.com/DACdigital/gitlab-code-search/internal/authz"
)

// Limits. Numbers here are part of the API contract (docs/openapi.yaml); the OpenAPI check
// in search_test.go keeps both in sync.
const (
	MaxQueryLength    = 1000 // bytes in q
	MaxFilterValues   = 20   // values per repo/lang/path filter
	DefaultPerPage    = 20   // files per page
	MaxPerPage        = 100  // files per page
	MaxLinesPerFile   = 20   // matching lines returned per file (match_count has the total)
	MaxSnippetRunes   = 300  // a longer line is cut to a window around its first match
	snippetLeadRunes  = 60   // context kept before the first match in a cut line
	backendExtraDelay = 5 * time.Second
)

// ErrInvalid wraps request errors; callers answer 400 with the message.
var ErrInvalid = errors.New("invalid request")

// ErrUnavailable: Zoekt could not be reached or failed; callers answer 503.
var ErrUnavailable = errors.New("search backend unavailable")

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, a...))
}

// ErrTooLarge: the search backend's reply exceeded MaxResponseBytes. Callers answer 502 and
// ask the user to narrow the query.
var ErrTooLarge = errors.New("search results too large; narrow the query (repo, path or language filter)")

// ErrBusy: the caller already runs MaxConcurrentPerToken searches. Callers answer 429.
var ErrBusy = errors.New("too many concurrent searches for this token; wait for one to finish")

// Request is one search. Build it with ParseQuery (HTTP) or directly (MCP), then Validate.
type Request struct {
	Query         string   // literal text, or an RE2 regex when Regex is set
	Regex         bool     // RE2 syntax for Query and Paths
	CaseSensitive bool     // default: case-insensitive
	Repos         []string // path_with_namespace, exact (case-insensitive); OR
	Langs         []string // language names or aliases (Zoekt/linguist); OR
	Paths         []string // file path filter: substring, or RE2 regex when Regex is set; OR
	Page          int      // 1-based
	PerPage       int
}

// ParseQuery reads a Request from the query string of GET /app/api/search.
func ParseQuery(v url.Values) (Request, error) {
	r := Request{Query: v.Get("q"), Page: 1, PerPage: DefaultPerPage}
	var err error
	if r.Regex, err = parseBool(v, "regex"); err != nil {
		return r, err
	}
	if r.CaseSensitive, err = parseBool(v, "case"); err != nil {
		return r, err
	}
	r.Repos, r.Langs, r.Paths = nonEmpty(v["repo"]), nonEmpty(v["lang"]), nonEmpty(v["path"])
	if r.Page, err = parseInt(v, "page", 1); err != nil {
		return r, err
	}
	if r.PerPage, err = parseInt(v, "per_page", DefaultPerPage); err != nil {
		return r, err
	}
	if r.Page < 1 {
		return r, invalid("page must be 1 or more")
	}
	if r.PerPage < 1 {
		return r, invalid("per_page must be between 1 and %d", MaxPerPage)
	}
	return r, r.Validate()
}

func parseBool(v url.Values, name string) (bool, error) {
	switch strings.ToLower(v.Get(name)) {
	case "", "0", "false", "no":
		return false, nil
	case "1", "true", "yes":
		return true, nil
	}
	return false, invalid("%s must be true or false", name)
}

func parseInt(v url.Values, name string, def int) (int, error) {
	s := v.Get(name)
	if s == "" {
		return def, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, invalid("%s must be an integer", name)
	}
	return n, nil
}

func nonEmpty(in []string) []string {
	var out []string
	for _, s := range in {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// Validate checks limits, regex syntax (RE2) and language names.
func (r *Request) Validate() error {
	if r.Page == 0 {
		r.Page = 1
	}
	if r.PerPage == 0 {
		r.PerPage = DefaultPerPage
	}
	switch {
	case strings.TrimSpace(r.Query) == "":
		return invalid("q is required")
	case len(r.Query) > MaxQueryLength:
		return invalid("q is longer than %d bytes", MaxQueryLength)
	case !utf8.ValidString(r.Query):
		return invalid("q is not valid UTF-8")
	case r.Page < 1:
		return invalid("page must be 1 or more")
	case r.PerPage < 1 || r.PerPage > MaxPerPage:
		return invalid("per_page must be between 1 and %d", MaxPerPage)
	case len(r.Repos) > MaxFilterValues || len(r.Langs) > MaxFilterValues || len(r.Paths) > MaxFilterValues:
		return invalid("at most %d values per filter", MaxFilterValues)
	}
	if r.Regex {
		if _, err := regexp.Compile(r.Query); err != nil {
			return invalid("invalid regex in q: %s", reErr(err))
		}
		for _, p := range r.Paths {
			if _, err := regexp.Compile(p); err != nil {
				return invalid("invalid regex in path: %s", reErr(err))
			}
		}
	}
	for i, l := range r.Langs {
		canonical, ok := languages.GetLanguageByNameOrAlias(l)
		if !ok {
			return invalid("unknown language %q", l)
		}
		r.Langs[i] = canonical
	}
	return nil
}

// reErr drops Go's "error parsing regexp: " prefix.
func reErr(err error) string {
	return strings.TrimPrefix(err.Error(), "error parsing regexp: ")
}

// zoektQuery renders the request in Zoekt query syntax. Every user value is a quoted string
// literal, so it can never inject query operators.
func (r *Request) zoektQuery() string {
	var b strings.Builder
	if r.CaseSensitive {
		b.WriteString("case:yes ")
	} else {
		b.WriteString("case:no ")
	}
	content := r.Query
	if !r.Regex {
		content = regexp.QuoteMeta(content)
	}
	b.WriteString("content:" + quote(content))
	or := func(prefix string, vals []string, f func(string) string) {
		if len(vals) == 0 {
			return
		}
		b.WriteString(" (")
		for i, v := range vals {
			if i > 0 {
				b.WriteString(" or ")
			}
			b.WriteString(prefix + quote(f(v)))
		}
		b.WriteString(")")
	}
	or("repo:", r.Repos, func(s string) string { return "(?i)^" + regexp.QuoteMeta(strings.Trim(s, "/")) + "$" })
	or("lang:", r.Langs, func(s string) string { return s })
	or("file:", r.Paths, func(s string) string {
		if r.Regex {
			return s
		}
		return regexp.QuoteMeta(s)
	})
	return b.String()
}

// quote renders s as a Zoekt string literal: "..." with \" and \\ escaped.
func quote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// Backend runs a Zoekt query. repoIDs nil means no allow-list (admins only); an empty,
// non-nil slice means "no repositories".
type Backend interface {
	Search(ctx context.Context, q string, repoIDs []uint32, opts *zoekt.SearchOptions) (*zoekt.SearchResult, error)
}

// Service runs searches.
type Service struct {
	Backend    Backend
	GitLabURL  string        // browser-facing GitLab base URL for result links
	Timeout    time.Duration // SEARCH_TIMEOUT
	MaxMatches int           // SEARCH_MAX_MATCHES
	Log        *slog.Logger
}

// Response is the search result page (schema SearchResponse in docs/openapi.yaml).
type Response struct {
	Page    int      `json:"page"`
	PerPage int      `json:"per_page"`
	HasMore bool     `json:"has_more"`
	Stats   Stats    `json:"stats"`
	Results []Result `json:"results"`
}

// Stats summarises the search.
type Stats struct {
	Files      int   `json:"files"`       // files with matches found (capped by the limits)
	Matches    int   `json:"matches"`     // matches found (capped by the limits)
	DurationMS int64 `json:"duration_ms"` // time spent in Zoekt
	// Truncated: limits or the timeout stopped the search early, so more results may exist.
	Truncated bool `json:"truncated"`
}

// Result is one file.
type Result struct {
	ProjectID  int     `json:"project_id"`
	Repo       string  `json:"repo"`
	Path       string  `json:"path"`
	Branch     string  `json:"branch"`
	Commit     string  `json:"commit"`
	Language   string  `json:"language,omitempty"`
	URL        string  `json:"url"`
	MatchCount int     `json:"match_count"` // matching lines in this file
	Matches    []Match `json:"matches"`     // first MaxLinesPerFile of them
}

// Match is one matching line.
type Match struct {
	Line    int    `json:"line"` // 1-based
	URL     string `json:"url"`  // GitLab blob URL with #L<line>
	Snippet string `json:"snippet"`
	// Ranges are the matched parts of Snippet as [start, end) offsets in UTF-16 code units
	// (JavaScript string indices).
	Ranges []Range `json:"ranges"`
	// SnippetTruncated: the line was longer than MaxSnippetRunes and Snippet is a window of it.
	SnippetTruncated bool `json:"snippet_truncated,omitempty"`
}

// Range is a half-open [Start, End) interval.
type Range struct {
	Start int `json:"start"`
	End   int `json:"end"`
}

// MaxFiles is the largest page*per_page that can be served: the file cap of one search.
func (s *Service) MaxFiles() int { return s.MaxMatches }

// Search runs req for the user whose readable set is acc. req must be validated.
func (s *Service) Search(ctx context.Context, acc *authz.Access, req Request) (*Response, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}
	if acc == nil {
		return nil, errors.New("search: no access set")
	}
	want := req.Page * req.PerPage
	if want > s.MaxFiles() {
		return nil, invalid("page * per_page must not exceed %d", s.MaxFiles())
	}
	resp := &Response{Page: req.Page, PerPage: req.PerPage, Results: []Result{}}

	ids, all := acc.RepoIDs()
	if !all {
		ids = s.narrow(acc, ids, req.Repos)
		if len(ids) == 0 {
			return resp, nil // nothing readable: no need to ask Zoekt
		}
	} else {
		ids = nil
	}
	opts := &zoekt.SearchOptions{
		MaxWallTime:        s.Timeout,
		ShardMaxMatchCount: s.MaxMatches,
		TotalMaxMatchCount: s.MaxMatches,
		// Always the same cap, whatever the page: Zoekt breaks score ties arbitrarily, so a
		// page-dependent cap would let pages overlap. The files are then sorted
		// deterministically and sliced.
		MaxDocDisplayCount:   s.MaxFiles() + 1,
		MaxMatchDisplayCount: s.MaxMatches,
	}
	ctx, cancel := context.WithTimeout(ctx, s.Timeout+backendExtraDelay)
	defer cancel()
	res, err := s.Backend.Search(ctx, req.zoektQuery(), ids, opts)
	if err != nil {
		return nil, err
	}

	files := make([]zoekt.FileMatch, 0, len(res.Files))
	for _, f := range res.Files {
		// Defense in depth (ADR-5): never return a file the user may not read, whatever the
		// backend sent back.
		if !acc.CanRead(int(f.RepositoryID)) {
			s.logger().Error("search: backend returned a file outside the allow-list; dropped",
				"repo_id", f.RepositoryID, "user_id", acc.UserID)
			continue
		}
		files = append(files, f)
	}
	sort.SliceStable(files, func(i, j int) bool {
		a, b := files[i], files[j]
		if a.Score != b.Score {
			return a.Score > b.Score
		}
		if a.Repository != b.Repository {
			return a.Repository < b.Repository
		}
		return a.FileName < b.FileName
	})
	resp.Stats = Stats{
		Files:      len(files),
		Matches:    res.Stats.MatchCount,
		DurationMS: res.Stats.Duration.Milliseconds(),
		Truncated: res.Stats.FilesSkipped > 0 || res.Stats.ShardsSkipped > 0 ||
			res.Stats.FilesSkippedDueToCancellation > 0 || res.Stats.FlushReason == zoekt.FlushReasonTimerExpired ||
			len(res.Files) > s.MaxFiles(),
	}
	start := (req.Page - 1) * req.PerPage
	if start < len(files) {
		end := min(start+req.PerPage, len(files))
		for _, f := range files[start:end] {
			resp.Results = append(resp.Results, s.result(f))
		}
	}
	resp.HasMore = len(files) > want && want < s.MaxFiles() // the next page must still be servable
	return resp, nil
}

// narrow intersects the allow-list with the repo filter (non-admins). Repos the user cannot
// read are silently dropped: the response is the same as for a repo that does not exist.
func (s *Service) narrow(acc *authz.Access, ids []uint32, repos []string) []uint32 {
	if len(repos) == 0 {
		return ids
	}
	keep := map[uint32]bool{}
	for _, r := range repos {
		if p, ok := acc.Lookup(r); ok && p.Path != "" && strings.EqualFold(p.Path, strings.Trim(r, "/")) {
			keep[uint32(p.ID)] = true
		}
	}
	out := []uint32{}
	for _, id := range ids {
		if keep[id] {
			out = append(out, id)
		}
	}
	return out
}

func (s *Service) logger() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.Default()
}

func (s *Service) result(f zoekt.FileMatch) Result {
	branch := ""
	if len(f.Branches) > 0 {
		branch = f.Branches[0]
	}
	ref := f.Version
	if ref == "" {
		ref = branch
	}
	fileURL := BlobURL(s.GitLabURL, f.Repository, ref, f.FileName)
	r := Result{
		ProjectID: int(f.RepositoryID),
		Repo:      f.Repository,
		Path:      f.FileName,
		Branch:    branch,
		Commit:    f.Version,
		Language:  f.Language,
		URL:       fileURL,
		Matches:   []Match{},
	}
	for _, lm := range f.LineMatches {
		if lm.FileName {
			continue // a match on the path, not on a line
		}
		r.MatchCount++
		if len(r.Matches) >= MaxLinesPerFile {
			continue
		}
		snippet, ranges, cut := snippetOf(lm)
		r.Matches = append(r.Matches, Match{
			Line:             lm.LineNumber,
			URL:              fileURL + "#L" + strconv.Itoa(lm.LineNumber),
			Snippet:          snippet,
			Ranges:           ranges,
			SnippetTruncated: cut,
		})
	}
	return r
}

// BlobURL is the GitLab URL of a file at ref: <gitlab>/<repo>/-/blob/<ref>/<path>.
func BlobURL(gitlabURL, repo, ref, path string) string {
	u := strings.TrimRight(gitlabURL, "/")
	for _, seg := range strings.Split(strings.Trim(repo, "/"), "/") {
		u += "/" + url.PathEscape(seg)
	}
	u += "/-/blob/" + escapeRef(ref)
	for _, seg := range strings.Split(path, "/") {
		u += "/" + url.PathEscape(seg)
	}
	return u
}

// escapeRef keeps "/" in branch names (GitLab resolves feature/x in blob URLs).
func escapeRef(ref string) string {
	parts := strings.Split(ref, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return strings.Join(parts, "/")
}

// snippetOf converts a Zoekt line match into text plus UTF-16 match ranges. Invalid UTF-8
// bytes become U+FFFD one by one, so byte offsets map exactly.
func snippetOf(lm zoekt.LineMatch) (string, []Range, bool) {
	line := bytes.TrimRight(lm.Line, "\r\n")
	runes := make([]rune, 0, len(line))
	byteToRune := make([]int, len(line)+1)
	for i := 0; i < len(line); {
		r, size := utf8.DecodeRune(line[i:])
		if r == utf8.RuneError && size <= 1 {
			size = 1
		}
		for k := 0; k < size; k++ {
			byteToRune[i+k] = len(runes)
		}
		runes = append(runes, r)
		i += size
	}
	byteToRune[len(line)] = len(runes)

	type span struct{ s, e int } // rune offsets
	var spans []span
	for _, fr := range lm.LineFragments {
		bs, be := fr.LineOffset, fr.LineOffset+fr.MatchLength
		if bs < 0 || be > len(line) || bs >= be {
			continue
		}
		spans = append(spans, span{byteToRune[bs], byteToRune[be]})
	}

	lo, hi := 0, len(runes)
	cut := false
	if len(runes) > MaxSnippetRunes {
		cut = true
		if len(spans) > 0 {
			lo = max(0, spans[0].s-snippetLeadRunes)
		}
		hi = min(len(runes), lo+MaxSnippetRunes)
		lo = max(0, hi-MaxSnippetRunes)
	}
	window := runes[lo:hi]
	// rune index (within window) -> UTF-16 offset
	u16 := make([]int, len(window)+1)
	for i, r := range window {
		n := 1
		if r >= 0x10000 {
			n = 2
		}
		u16[i+1] = u16[i] + n
	}
	ranges := []Range{}
	for _, sp := range spans {
		s, e := max(sp.s, lo)-lo, min(sp.e, hi)-lo
		if s < e {
			ranges = append(ranges, Range{u16[s], u16[e]})
		}
	}
	return string(window), ranges, cut
}
