package notable

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"github.com/mjun0812/github-metrics/internal/githubapi"
)

// indepthConcurrency bounds the parallel REST calls made per repository
// in indepth mode.
const indepthConcurrency = 4

// userRepoStats is the user-specific indepth data for one repository,
// mirroring upstream notable/index.mjs `contribution.user`.
type userRepoStats struct {
	// Commits is the user's commit total from
	// GET /repos/{o}/{r}/stats/contributors; ok is false when GitHub
	// could not answer (stats still being computed, or an error).
	Commits    int
	ok         bool
	pending    bool
	Maintainer bool
	// Issues / Pulls count the issues / pull requests the user opened on
	// the repository (only collected for the matching
	// plugin_notable_types).
	Issues int
	Pulls  int
}

// fetchUserStats collects per-repository user statistics for every
// handle. Repositories whose contributor stats are still being computed
// by GitHub (HTTP 202) are retried once after the first pass, by which
// time the statistics are usually ready.
func fetchUserStats(ctx context.Context, rest *githubapi.REST, login string, handles []string) map[string]userRepoStats {
	out := make(map[string]userRepoStats, len(handles))
	for _, h := range handles {
		out[h] = userRepoStats{}
	}
	if rest == nil || len(handles) == 0 {
		return out
	}
	var mu sync.Mutex
	run := func(list []string, withMaintainer bool) {
		sem := make(chan struct{}, indepthConcurrency)
		var wg sync.WaitGroup
		for _, h := range list {
			wg.Add(1)
			sem <- struct{}{}
			go func(handle string) {
				defer wg.Done()
				defer func() { <-sem }()
				commits, ok, pending := contributorCommits(ctx, rest, login, handle)
				maintainer := false
				if withMaintainer {
					maintainer = isMaintainer(ctx, rest, login, handle)
				}
				mu.Lock()
				defer mu.Unlock()
				s := out[handle]
				s.Commits, s.ok, s.pending = commits, ok, pending
				if withMaintainer {
					s.Maintainer = maintainer
				}
				out[handle] = s
			}(h)
		}
		wg.Wait()
	}
	run(handles, true)

	var retry []string
	for _, h := range handles {
		if out[h].pending {
			retry = append(retry, h)
		}
	}
	if len(retry) > 0 {
		run(retry, false)
	}
	return out
}

// contributorCommits returns the user's total commits on a repository
// via GET /repos/{owner}/{repo}/stats/contributors.
func contributorCommits(ctx context.Context, rest *githubapi.REST, login, handle string) (commits int, ok, pending bool) {
	body, resp, err := rest.Get(ctx, "/repos/"+escapeHandle(handle)+"/stats/contributors", nil)
	if err != nil || resp == nil {
		return 0, false, false
	}
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusAccepted:
		return 0, false, true
	default:
		return 0, false, false
	}
	var stats []struct {
		Author *struct {
			Login string `json:"login"`
		} `json:"author"`
		Total int `json:"total"`
	}
	if err := json.Unmarshal(body, &stats); err != nil {
		return 0, false, false
	}
	for _, s := range stats {
		if s.Author != nil && strings.EqualFold(s.Author.Login, login) {
			commits += s.Total
		}
	}
	return commits, true, false
}

// isMaintainer reports whether login has admin / maintain / write access
// to the repository. Upstream lists collaborators and checks role_name;
// the permission endpoint answers the same question in one call. Both
// need push access on the token, so errors mean "not a maintainer".
func isMaintainer(ctx context.Context, rest *githubapi.REST, login, handle string) bool {
	path := fmt.Sprintf("/repos/%s/collaborators/%s/permission", escapeHandle(handle), url.PathEscape(login))
	body, resp, err := rest.Get(ctx, path, nil)
	if err != nil || resp == nil || resp.StatusCode != http.StatusOK {
		return false
	}
	var perm struct {
		RoleName string `json:"role_name"`
	}
	if err := json.Unmarshal(body, &perm); err != nil {
		return false
	}
	switch perm.RoleName {
	case "admin", "maintain", "write":
		return true
	}
	return false
}

func escapeHandle(handle string) string {
	owner, repo, _ := strings.Cut(handle, "/")
	return url.PathEscape(owner) + "/" + url.PathEscape(repo)
}
