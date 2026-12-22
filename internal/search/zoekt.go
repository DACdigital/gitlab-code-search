package search

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/sourcegraph/zoekt"
)

// HTTPBackend calls the JSON API of zoekt-webserver (started with -rpc): POST /api/search.
type HTTPBackend struct {
	URL    string // ZOEKT_URL, e.g. http://zoekt-webserver:6070
	Client *http.Client
}

type zoektArgs struct {
	Q       string
	RepoIDs *[]uint32 `json:",omitempty"`
	Opts    *zoekt.SearchOptions
}

// MaxResponseBytes caps the Zoekt JSON reply read by the API and MCP. It must stay well below
// their memory limit (256 MiB in the Helm chart): the decoder holds the reply and the decoded
// lines at once. Zoekt returns whole matching lines; the indexer keeps files with lines over
// 16 KiB out of the content index (indexer/shards.go), so a reply within SEARCH_MAX_MATCHES (500)
// lines stays far below this cap. A larger reply fails with ErrTooLarge instead of exhausting
// memory.
const MaxResponseBytes = 32 << 20

type zoektReply struct {
	Result *zoekt.SearchResult
	Error  string
}

// Search implements Backend. A 400 from Zoekt (query it cannot parse) is ErrInvalid; anything
// else that fails is ErrUnavailable.
func (b *HTTPBackend) Search(ctx context.Context, q string, repoIDs []uint32, opts *zoekt.SearchOptions) (*zoekt.SearchResult, error) {
	args := zoektArgs{Q: q, Opts: opts}
	if repoIDs != nil {
		args.RepoIDs = &repoIDs // an empty list still restricts to nothing
	}
	body, err := json.Marshal(args)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(b.URL, "/")+"/api/search", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	req.Header.Set("Content-Type", "application/json")
	hc := b.Client
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer resp.Body.Close()
	var reply zoektReply
	lr := &io.LimitedReader{R: resp.Body, N: MaxResponseBytes + 1}
	if err := json.NewDecoder(lr).Decode(&reply); err != nil {
		if lr.N <= 0 {
			return nil, fmt.Errorf("%w: zoekt reply over %d bytes", ErrTooLarge, MaxResponseBytes)
		}
		return nil, fmt.Errorf("%w: zoekt status %d: decode: %v", ErrUnavailable, resp.StatusCode, err)
	}
	switch {
	case resp.StatusCode == http.StatusBadRequest:
		return nil, invalid("%s", reply.Error)
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("%w: zoekt status %d: %s", ErrUnavailable, resp.StatusCode, reply.Error)
	case reply.Result == nil:
		return nil, fmt.Errorf("%w: zoekt returned no result", ErrUnavailable)
	}
	return reply.Result, nil
}
