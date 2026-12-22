package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/DACdigital/gitlab-code-search/internal/gitlab"
)

// registerHookCLI creates or updates the GitLab hook that feeds /hooks/gitlab (GIT-10).
//
//	service register-hook [-gitlab URL] [-url HOOK_URL] [-project ID|PATH] [-token-file F|-] [-delete]
//
// Default: a system hook (push, tag push, repository update; GitLab always sends project
// create/destroy/rename/transfer/update to system hooks). With -project: a push webhook on
// that project (the fallback when no admin can add system hooks). The hook secret is taken
// from GITLAB_HOOK_SECRET; the GitLab token (api scope; admin for system hooks) from
// -token-file (default "-" = stdin), never from a flag or the command line. It is idempotent:
// an existing hook with the same URL is updated, so re-running it rotates the secret.
func registerHookCLI(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("register-hook", flag.ContinueOnError)
	fs.SetOutput(stderr)
	defGitLab := os.Getenv("GITLAB_INTERNAL_URL")
	if defGitLab == "" {
		defGitLab = os.Getenv("GITLAB_URL")
	}
	defHook := ""
	if pub := strings.TrimRight(os.Getenv("PUBLIC_URL"), "/"); pub != "" {
		defHook = pub + "/hooks/gitlab"
	}
	gitlabURL := fs.String("gitlab", defGitLab, "GitLab base URL (default $GITLAB_INTERNAL_URL or $GITLAB_URL)")
	hookURL := fs.String("url", defHook, "URL GitLab calls (default $PUBLIC_URL/hooks/gitlab)")
	project := fs.String("project", "", "register a push webhook on this project (ID or path) instead of a system hook")
	tokenFile := fs.String("token-file", "-", `file holding a GitLab token with the api scope ("-" = stdin)`)
	del := fs.Bool("delete", false, "remove the hook with this URL instead of creating it")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *gitlabURL == "" || *hookURL == "" {
		fmt.Fprintln(stderr, "register-hook: -gitlab and -url are required (or set GITLAB_URL and PUBLIC_URL)")
		return 2
	}
	secret := os.Getenv("GITLAB_HOOK_SECRET")
	if secret == "" && !*del {
		fmt.Fprintln(stderr, "register-hook: GITLAB_HOOK_SECRET is not set")
		return 2
	}
	if err := checkHookSecret(secret); err != nil && !*del {
		fmt.Fprintf(stderr, "register-hook: %v\n", err)
		return 2
	}
	token, err := readToken(*tokenFile, stdin)
	if err != nil {
		fmt.Fprintf(stderr, "register-hook: %v\n", err)
		return 2
	}
	gl, err := gitlab.New(*gitlabURL, token, nil)
	if err != nil {
		fmt.Fprintf(stderr, "register-hook: %v\n", err)
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	kind := "system hook"
	if *project != "" {
		kind = "webhook of project " + *project
	}
	h, err := registerHook(ctx, gl, *project, *hookURL, secret, *del)
	if err != nil {
		fmt.Fprintf(stderr, "register-hook: %s: %v\n", kind, err)
		return 1
	}
	switch {
	case *del && h == nil:
		fmt.Fprintf(stdout, "no %s with url %s\n", kind, *hookURL)
	case *del:
		fmt.Fprintf(stdout, "deleted %s %d (%s)\n", kind, h.ID, h.URL)
	default:
		fmt.Fprintf(stdout, "%s %d -> %s (push=%t tag_push=%t repository_update=%t ssl_verify=%t)\n",
			kind, h.ID, h.URL, h.PushEvents, h.TagPushEvents, h.RepositoryUpdateEvents, h.EnableSSLVerification)
	}
	return 0
}

// hookAPI is the part of the GitLab client registerHook uses (faked in tests).
type hookAPI interface {
	ListHooks(ctx context.Context, projectID string) ([]gitlab.Hook, error)
	SaveHook(ctx context.Context, projectID string, id int, form url.Values) (*gitlab.Hook, error)
	DeleteHook(ctx context.Context, projectID string, id int) error
}

// registerHook creates or updates (or with del, deletes) the hook with URL hookURL.
func registerHook(ctx context.Context, gl hookAPI, project, hookURL, secret string, del bool) (*gitlab.Hook, error) {
	hooks, err := gl.ListHooks(ctx, project)
	if err != nil {
		return nil, err
	}
	var existing *gitlab.Hook
	for i := range hooks {
		if hooks[i].URL == hookURL {
			existing = &hooks[i]
			break
		}
	}
	if del {
		if existing == nil {
			return nil, nil
		}
		return existing, gl.DeleteHook(ctx, project, existing.ID)
	}
	form := url.Values{
		"url":                      {hookURL},
		"token":                    {secret},
		"push_events":              {"true"},
		"tag_push_events":          {"true"},
		"repository_update_events": {strconv.FormatBool(project == "")},
		"merge_requests_events":    {"false"},
		"enable_ssl_verification":  {strconv.FormatBool(strings.HasPrefix(hookURL, "https://"))},
	}
	id := 0
	if existing != nil {
		id = existing.ID
	}
	return gl.SaveHook(ctx, project, id, form)
}

// readToken reads the first line of path ("-" = r) and trims it.
func readToken(path string, r io.Reader) (string, error) {
	if path != "-" {
		f, err := os.Open(path)
		if err != nil {
			return "", fmt.Errorf("token file: %w", err)
		}
		defer f.Close()
		r = f
	}
	line, err := bufio.NewReader(r).ReadString('\n')
	if err != nil && err != io.EOF {
		return "", fmt.Errorf("read token: %w", err)
	}
	t := strings.TrimSpace(line)
	if t == "" {
		return "", fmt.Errorf("no GitLab token on %s", map[bool]string{true: "stdin", false: path}[path == "-"])
	}
	return t, nil
}
