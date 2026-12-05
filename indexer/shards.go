package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/sourcegraph/zoekt"
	"github.com/sourcegraph/zoekt/index"

	"github.com/DACdigital/gitlab-code-search/internal/gitlab"
)

// Shard metadata contract (ADR-6). The API reads these keys; change them only together with
// docs/architecture.md.
const (
	metaProjectID         = "project_id"
	metaPathWithNamespace = "path_with_namespace"
	metaVisibility        = "visibility"
	metaRepoAccessLevel   = "repository_access_level"
	metaDefaultBranch     = "default_branch"
	metaWebURL            = "web_url"
	metaArchived          = "archived"
	// metaShardSchema changes whenever shard contents change in a way the SHA does not show.
	// Zoekt sees a metadata change and the next resync rebuilds the shard.
	// 2 (GIT-12): documents carry the default branch, so results have Branches and Version.
	metaShardSchema = "shard_schema"
	shardSchema     = "2"
)

// repoDescription is the Zoekt repository metadata for project p at commit sha.
// Zoekt repo ID = GitLab project ID; Name = path_with_namespace.
func repoDescription(p gitlab.Project, sha string) zoekt.Repository {
	web := strings.TrimRight(p.WebURL, "/")
	q := strconv.Quote(web)
	return zoekt.Repository{
		ID:   uint32(p.ID),
		Name: p.PathWithNamespace,
		URL:  web,
		// Rendered by Zoekt; URLJoinPath escapes each element (paths with spaces, "#", …).
		CommitURLTemplate:    `{{URLJoinPath ` + q + ` "-" "commit" .Version}}`,
		FileURLTemplate:      `{{URLJoinPath ` + q + ` "-" "blob" .Version .Path}}`,
		LineFragmentTemplate: "#L{{.LineNumber}}",
		Branches:             []zoekt.RepositoryBranch{{Name: p.DefaultBranch, Version: sha}},
		RawConfig: map[string]string{
			metaProjectID:         strconv.Itoa(p.ID),
			metaPathWithNamespace: p.PathWithNamespace,
			metaVisibility:        p.Visibility,
			metaRepoAccessLevel:   p.RepositoryAccessLevel,
			metaDefaultBranch:     p.DefaultBranch,
			metaWebURL:            web,
			metaArchived:          "0", // archived projects are never indexed
			metaShardSchema:       shardSchema,
		},
	}
}

// buildOptions returns the Zoekt build options for one repository.
func buildOptions(shardDir string, repo zoekt.Repository, sizeMax int) index.Options {
	o := index.Options{
		IndexDir:              shardDir,
		SizeMax:               sizeMax,
		DisableCTags:          true, // no ctags binary in the image; symbols are out of scope
		Parallelism:           1,    // parallelism comes from INDEXER_CONCURRENCY
		RepositoryDescription: repo,
	}
	o.SetDefaults()
	return o
}

// buildShards indexes snap into shards for repo. Files over sizeMax are recorded as skipped
// without reading them; binary files are skipped by Zoekt itself. On any error the old shards
// stay untouched.
func buildShards(ctx context.Context, shardDir string, repo zoekt.Repository, snap *Snapshot, sizeMax int) (files, skipped int, err error) {
	opts := buildOptions(shardDir, repo, sizeMax)
	b, err := index.NewBuilder(opts)
	// Every document belongs to the one indexed branch; without this Zoekt returns matches
	// with no branch and no commit (GIT-12).
	branches := []string{repo.Branches[0].Name}
	if err != nil {
		return 0, 0, err
	}
	err = snap.Walk(func(f File) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		files++
		if f.Size > int64(sizeMax) {
			skipped++
			// Keep the file name searchable, like zoekt does for large files.
			return b.Add(index.Document{Name: f.Path, SkipReason: index.SkipReasonTooLarge, Branches: branches})
		}
		content, err := f.Read()
		if err != nil {
			return fmt.Errorf("read %s: %w", f.Path, err)
		}
		return b.Add(index.Document{Name: f.Path, Content: content, Branches: branches})
	})
	if err != nil {
		b.Abort()
		return files, skipped, err
	}
	if err := b.Finish(); err != nil {
		return files, skipped, err
	}
	return files, skipped, nil
}

// shardInfo describes one shard file on disk.
type shardInfo struct {
	Path    string
	Name    string
	Version string
}

// scanShards reads the metadata of every *.zoekt file in dir, keyed by repo ID.
// Unreadable shards are returned under ID 0 so the caller can remove them.
func scanShards(dir string) (map[uint32][]shardInfo, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return map[uint32][]shardInfo{}, nil
		}
		return nil, err
	}
	out := map[uint32][]shardInfo{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".zoekt") {
			continue
		}
		p := filepath.Join(dir, e.Name())
		repos, _, err := index.ReadMetadataPath(p)
		if err != nil || len(repos) == 0 {
			out[0] = append(out[0], shardInfo{Path: p})
			continue
		}
		for _, r := range repos {
			si := shardInfo{Path: p, Name: r.Name}
			if len(r.Branches) > 0 {
				si.Version = r.Branches[0].Version
			}
			out[r.ID] = append(out[r.ID], si)
		}
	}
	return out, nil
}

// removeShard deletes a shard and its optional metadata sidecar.
func removeShard(path string) error {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := os.Remove(path + ".meta"); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}
