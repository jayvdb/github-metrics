package dataprovider_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/mjun0812/github-metrics/internal/dataprovider"
)

// varsTransport wraps countingTransport and records the GraphQL
// variables sent for each operation.
type varsTransport struct {
	*countingTransport
	mu   sync.Mutex
	vars map[string][]map[string]any
}

func newVarsTransport() *varsTransport {
	return &varsTransport{countingTransport: newCountingTransport(), vars: map[string][]map[string]any{}}
}

func (v *varsTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	body, _ := io.ReadAll(req.Body)
	_ = req.Body.Close()
	var doc struct {
		OperationName string         `json:"operationName"`
		Variables     map[string]any `json:"variables"`
	}
	_ = json.Unmarshal(body, &doc)
	v.mu.Lock()
	v.vars[doc.OperationName] = append(v.vars[doc.OperationName], doc.Variables)
	v.mu.Unlock()
	req.Body = io.NopCloser(strings.NewReader(string(body)))
	return v.countingTransport.RoundTrip(req)
}

func (v *varsTransport) first(op string) map[string]any {
	v.mu.Lock()
	defer v.mu.Unlock()
	if len(v.vars[op]) == 0 {
		return nil
	}
	return v.vars[op][0]
}

// Upstream base excludes forks at query time unless repositories_forks
// is set, and pages with repositories_batch.
func TestProvider_Repositories_ForkFilterAndBatch(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		opts      dataprovider.Options
		wantFork  any // nil = no filter sent
		wantFirst float64
	}{
		{"default excludes forks", dataprovider.Options{}, false, 100},
		{"include forks", dataprovider.Options{IncludeForks: true}, nil, 100},
		{"custom batch", dataprovider.Options{RepoBatch: 25}, false, 25},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tr := newVarsTransport()
			tr.setResponse("User", userResponseBody)
			tr.setResponse("UserRepositories", userRepositoriesResponseBody)
			p := newProviderWithOpts(t, tr, tc.opts)
			if _, err := p.Repositories(context.Background()); err != nil {
				t.Fatalf("Repositories: %v", err)
			}
			v := tr.first("UserRepositories")
			if v == nil {
				t.Fatal("no UserRepositories request")
			}
			if got := v["isFork"]; got != tc.wantFork {
				t.Errorf("isFork = %v, want %v", got, tc.wantFork)
			}
			if got := v["first"]; got != tc.wantFirst {
				t.Errorf("first = %v, want %v", got, tc.wantFirst)
			}
		})
	}
}

func setContributionFixtures(tr *varsTransport) {
	tr.setResponse("User", userResponseBody)
	tr.setResponse("UserContributionCommits", `{"data":{"user":{"contributionsCollection":{"totalCommitContributions":10}}}}`)
	tr.setResponse("UserContributionPullRequestReviews", `{"data":{"user":{"contributionsCollection":{"totalPullRequestReviewContributions":2}}}}`)
	tr.setResponse("UserContributionPullRequests", `{"data":{"user":{"contributionsCollection":{"totalPullRequestContributions":3}}}}`)
	tr.setResponse("UserContributionIssues", `{"data":{"user":{"contributionsCollection":{"totalIssueContributions":4}}}}`)
	tr.setResponse("UserContributionRestricted", `{"data":{"user":{"contributionsCollection":{"restrictedContributionsCount":1}}}}`)
	tr.setResponse("UserIsocalendar", oneDayWindowBody)
}

// Upstream core: commits = totalCommitContributions + restrictedContributionsCount.
func TestProvider_Profile_CommitsIncludeRestricted(t *testing.T) {
	t.Parallel()
	tr := newVarsTransport()
	setContributionFixtures(tr)
	p := newProviderWithOpts(t, tr, dataprovider.Options{})
	u, err := p.User(context.Background())
	if err != nil {
		t.Fatalf("User: %v", err)
	}
	if u.Commits != 11 {
		t.Errorf("Commits = %d, want 10 + 1 restricted", u.Commits)
	}
	if v := tr.first("UserContributionCommits"); v["from"] != nil || v["to"] != nil {
		t.Errorf("trailing-year query sent a window: %v", v)
	}
}

// base_indepth sums each aggregate over one-year windows from createdAt.
func TestProvider_Profile_IndepthSumsLifetimeWindows(t *testing.T) {
	t.Parallel()
	tr := newVarsTransport()
	setContributionFixtures(tr)
	p := newProviderWithOpts(t, tr, dataprovider.Options{Indepth: true})
	u, err := p.User(context.Background())
	if err != nil {
		t.Fatalf("User: %v", err)
	}
	// One trailing-year call plus one call per window (createdAt is
	// 2010-01-01, so well over 15 windows).
	windows := tr.count("UserContributionCommits") - 1
	if windows < 15 {
		t.Fatalf("windows = %d, want >= 15", windows)
	}
	w := int(windows)
	if u.Commits != (10+1)*w || u.PullRequestsReviewed != 2*w || u.PullRequestsOpened != 3*w || u.IssuesOpened != 4*w {
		t.Errorf("lifetime totals = %d/%d/%d/%d over %d windows",
			u.Commits, u.PullRequestsReviewed, u.PullRequestsOpened, u.IssuesOpened, w)
	}
	// Call 0 is the trailing year; windows follow with from/to.
	tr.mu.Lock()
	second := tr.vars["UserContributionCommits"][1]
	tr.mu.Unlock()
	if second["from"] != "2010-01-01T00:00:00Z" {
		t.Errorf("first window from = %v, want account createdAt", second["from"])
	}
}

// A failing optional total (restricted) must not abort the profile.
func TestProvider_Profile_RestrictedIsOptional(t *testing.T) {
	t.Parallel()
	tr := newVarsTransport()
	setContributionFixtures(tr)
	tr.setResponse("UserContributionRestricted", `{"errors":[{"message":"RESOURCE_LIMITS_EXCEEDED"}]}`)
	p := newProviderWithOpts(t, tr, dataprovider.Options{})
	u, err := p.User(context.Background())
	if err != nil {
		t.Fatalf("User: %v", err)
	}
	if u.Commits != 10 {
		t.Errorf("Commits = %d, want 10", u.Commits)
	}
}
