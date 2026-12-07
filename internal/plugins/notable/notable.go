// Package notable owns the M4 "notable" plugin. The Go port mirrors
// upstream source/plugins/notable: it lists the repositories the page
// user contributed to on *other* users'/organizations' accounts
// (user.repositoriesContributedTo), defaulting to organization-owned
// repositories only and excluding the user's own repositories. See
// issue #447.
package notable

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"

	xerrors "github.com/mjun0812/github-metrics/internal/errors"
	"github.com/mjun0812/github-metrics/internal/githubapi"
	"github.com/mjun0812/github-metrics/internal/plugins"
	"github.com/mjun0812/github-metrics/internal/plugins/pluginutil"
)

// Name is the canonical plugin slug.
const Name = "notable"

// defaultLimit caps the number of aggregated contributions rendered.
// Upstream has no cap (every contribution matching plugin_notable_filter
// is listed), so 0 means unlimited; plugin_notable_limit can still set one.
const defaultLimit = 0

// notablePageSize is the per-page count requested from
// repositoriesContributedTo (upstream defaults to 100 via
// repositories.batch). The connection is already ordered by stargazers
// descending so the most notable contributions surface first.
const notablePageSize = 100

// Plugin is the singleton registered with the global plugin registry.
var Plugin plugins.Plugin = &notablePlugin{}

func init() {
	plugins.Register(Plugin)
}

type notablePlugin struct{}

func (p *notablePlugin) Name() string { return Name }

// Result is the JSON payload published under data.Plugins["notable"].
type Result struct {
	Skipped       bool             `json:"skipped,omitempty"`
	SkippedReason string           `json:"-"`
	List          []NotableContrib `json:"list"`
}

// IsSkipped lets the classic dispatcher detect the skipped path.
func (r *Result) IsSkipped() bool { return r != nil && r.Skipped }

// NotableContrib mirrors one entry from the upstream notable
// contributions list. Each entry renders an avatar + chip label and,
// in indepth mode, additional gauge visualizations for the
// per-repository commit / star / issue / pull counters. See
// source/plugins/notable/index.mjs and source/templates/classic/
// partials/notable.ejs.
type NotableContrib struct {
	// Name is the rendered chip label (without the leading "@").
	// Upstream uses the owner segment (handle.split("/").shift(), e.g.
	// "@huggingface") by default, or the full "owner/repo" handle when
	// plugin_notable_repositories is enabled.
	Name string `json:"name"`
	// AvatarURL is the owner avatar shown on the chip.
	AvatarURL string `json:"avatar,omitempty"`
	// Organization marks the chip as an organization (upstream toggles
	// the `organization` avatar CSS class accordingly).
	Organization bool `json:"organization,omitempty"`

	Login   string `json:"login"`
	Repo    string `json:"repo"`
	Title   string `json:"title"`
	Type    string `json:"type"`
	Indepth bool   `json:"indepth"`

	Description    string `json:"description,omitempty"`
	StargazerCount int    `json:"stargazerCount,omitempty"`
	ForkCount      int    `json:"forkCount,omitempty"`
	WatcherCount   int    `json:"watcherCount,omitempty"`
	// Aggregated counts the repositories collapsed into this chip.
	Aggregated int `json:"aggregated,omitempty"`

	// Indepth-only statistics, mirroring upstream's `history` and
	// `user` fields. History is the repositories' default-branch commit
	// total; Commits / Percentage / Maintainer / Stars are the page
	// user's own share (REST contributor stats and collaborator
	// permission). Issues / Pulls are repository totals from GraphQL;
	// UserIssues / UserPulls count the issues / pull requests the user
	// opened there, collected when plugin_notable_types includes issue /
	// pull_request.
	History    int     `json:"history,omitempty"`
	Commits    int     `json:"commits,omitempty"`
	Stars      int     `json:"stars,omitempty"`
	Issues     int     `json:"issues,omitempty"`
	Pulls      int     `json:"pulls,omitempty"`
	UserIssues int     `json:"userIssues,omitempty"`
	UserPulls  int     `json:"userPulls,omitempty"`
	Maintainer bool    `json:"maintainer,omitempty"`
	Percentage float64 `json:"percentage,omitempty"`
}

// notableRepoNode is the generated GraphQL node type for one
// repositoriesContributedTo entry.
type notableRepoNode = githubapi.UserNotableUserRepositoriesContributedToRepositoryConnectionNodesRepository

// Run wires user.repositoriesContributedTo(orderBy:STARGAZERS DESC) for
// the notable plugin. It honors the upstream owner-type / self /
// contribution-type / repository-label inputs (issue #447).
func (p *notablePlugin) Run(ctx context.Context, pc *plugins.PluginContext) (any, error) {
	if pc == nil || pc.Data == nil {
		return nil, nil
	}
	indepth := pluginutil.Truthy(pc.Inputs["plugin_notable_indepth"])
	base := &Result{List: []NotableContrib{}}
	if reason, skip := plugins.RequireUserMode(pc, Name); skip {
		base.Skipped = true
		base.SkippedReason = reason
		return base, nil
	}
	if pc.GraphQL == nil || !pluginutil.Truthy(pc.Inputs["plugin_notable"]) {
		base.Skipped = true
		base.SkippedReason = "GraphQL client unavailable"
		return base, nil
	}
	login := pluginutil.LoginFromInputs(pc.Inputs)
	if login == "" {
		base.Skipped = true
		base.SkippedReason = "user login unavailable"
		return base, nil
	}

	from := ownerTypeFilter(pc.Inputs)    // default "organization"
	self := includeSelf(pc.Inputs)        // default false (exclude own repos)
	types := contributionTypes(pc.Inputs) // default [COMMIT]
	useHandle := pluginutil.Truthy(pc.Inputs["plugin_notable_repositories"])
	skipped := skippedSet(pc.Inputs)
	limit := notableLimit(pc.Inputs)
	// repositories_skip_private (#656) is a cross-plugin filter;
	// repositoriesContributedTo is fetched here (not via the provider
	// repo list), so the node-level isPrivate check happens locally.
	skipPrivate := pluginutil.Truthy(pc.Inputs["repositories_skip_private"])

	nodes, truncated, err := fetchNotableRepos(ctx, pc.GraphQL, login, types, &self)
	if err != nil {
		base.Skipped = true
		base.SkippedReason = "GraphQL fetch failed"
		pc.Data.AppendError(xerrors.NewRetryableError(err))
		return base, nil
	}
	if truncated {
		// Surface the degraded state (traffic/activity precedent) so
		// operators can distinguish a complete list from a page-capped one.
		pc.Data.AppendError(fmt.Errorf("notable: contributions beyond %d repositories unavailable (page cap reached)", notableMaxPages*notablePageSize))
	}
	filter := strings.TrimSpace(stringInput(pc.Inputs, "plugin_notable_filter"))
	kept := filterNodes(nodes, from, skipped, skipPrivate, filter)
	var stats map[string]userRepoStats
	if indepth {
		handles := make([]string, 0, len(kept))
		for _, n := range kept {
			handles = append(handles, n.NameWithOwner)
		}
		stats = fetchUserStats(ctx, pc.REST, login, handles)
		addUserCounts(ctx, pc, login, types, stats)
	}
	base.List = collectNotable(kept, indepth, useHandle, limit, filter, stats)
	return base, nil
}

// notableMaxPages caps how many repositoriesContributedTo pages the
// plugin walks so a user with thousands of contributions cannot spin an
// unbounded fetch loop. 10 pages * notablePageSize (100) = 1000 repos,
// far beyond any realistic notable render (default limit 5).
const notableMaxPages = 10

// fetchNotableRepos walks repositoriesContributedTo (ordered by
// STARGAZERS DESC) following pageInfo.hasNextPage / endCursor, mirroring
// upstream source/plugins/notable/index.mjs's do-while paging. It stops
// at the last page or notableMaxPages, whichever comes first; truncated
// reports the cap-hit case (more pages remained unfetched).
func fetchNotableRepos(
	ctx context.Context,
	gql *githubapi.GraphQL,
	login string,
	types []githubapi.RepositoryContributionType,
	self *bool,
) (nodes []*notableRepoNode, truncated bool, err error) {
	var cursor *string
	for page := 0; page < notableMaxPages; page++ {
		resp, err := gql.UserNotable(ctx, login, notablePageSize, cursor, types, self)
		if err != nil {
			return nil, false, err
		}
		if resp == nil || resp.User == nil || resp.User.RepositoriesContributedTo == nil {
			return nodes, false, nil
		}
		conn := resp.User.RepositoriesContributedTo
		nodes = append(nodes, conn.Nodes...)
		if conn.PageInfo == nil || !conn.PageInfo.HasNextPage || conn.PageInfo.EndCursor == nil {
			return nodes, false, nil
		}
		cursor = conn.PageInfo.EndCursor
	}
	return nodes, true, nil
}

// filterNodes applies the per-repository filters upstream runs before
// aggregation: skipped repositories, private repositories, owner type
// and the plugin_notable_filter query on name / user / stars /
// watchers / forks.
func filterNodes(nodes []*notableRepoNode, from string, skipped map[string]struct{}, skipPrivate bool, filter string) []*notableRepoNode {
	out := make([]*notableRepoNode, 0, len(nodes))
	for _, n := range nodes {
		if n == nil {
			continue
		}
		if skipPrivate && n.IsPrivate {
			continue
		}
		if !ownerTypeMatches(from, n.IsInOrganization) {
			continue
		}
		if isSkipped(n.NameWithOwner, skipped) {
			continue
		}
		if filter != "" && !matchesFilter(filter, map[string]any{
			"name":     n.NameWithOwner,
			"user":     notableOwnerLogin(n),
			"stars":    n.StargazerCount,
			"watchers": watcherCount(n),
			"forks":    n.ForkCount,
		}) {
			continue
		}
		out = append(out, n)
	}
	return out
}

func collectNotable(
	nodes []*notableRepoNode,
	indepth bool,
	useHandle bool,
	limit int,
	filter string,
	stats map[string]userRepoStats,
) []NotableContrib {
	// Aggregate by chip key (owner segment by default, full handle when
	// plugin_notable_repositories is enabled), mirroring upstream's
	// Map-based dedup so multiple repositories under one owner collapse
	// into a single owner chip.
	order := make([]string, 0, len(nodes))
	byKey := make(map[string]*NotableContrib, len(nodes))
	known := make(map[string]bool, len(nodes))

	for _, n := range nodes {
		owner := notableOwnerLogin(n)
		key := owner
		if useHandle {
			key = n.NameWithOwner
		}
		user, ok := stats[n.NameWithOwner]
		history := notableCommitCount(n.DefaultBranchRef)
		percentage := 0.0
		if ok && user.ok && history > 0 {
			percentage = float64(user.Commits) / float64(history)
		}
		if existing, ok := byKey[key]; ok {
			existing.Aggregated++
			if indepth {
				existing.History += history
				existing.Commits += user.Commits
				existing.Percentage += percentage
				existing.Maintainer = existing.Maintainer || user.Maintainer
				existing.Issues += issueCount(n)
				existing.Pulls += pullCount(n)
				existing.UserIssues += user.Issues
				existing.UserPulls += user.Pulls
				known[key] = known[key] || user.ok
			}
			continue
		}

		desc := ""
		if n.Description != nil {
			desc = *n.Description
		}
		contrib := NotableContrib{
			Name:           key,
			AvatarURL:      notableOwnerAvatar(n),
			Organization:   n.IsInOrganization,
			Login:          owner,
			Repo:           n.NameWithOwner,
			Title:          n.NameWithOwner,
			Type:           "owner",
			Indepth:        indepth,
			Description:    desc,
			StargazerCount: n.StargazerCount,
			ForkCount:      n.ForkCount,
			WatcherCount:   watcherCount(n),
			Aggregated:     1,
		}
		if indepth {
			contrib.History = history
			contrib.Commits = user.Commits
			contrib.Percentage = percentage
			contrib.Maintainer = user.Maintainer
			contrib.Issues = issueCount(n)
			contrib.Pulls = pullCount(n)
			contrib.UserIssues = user.Issues
			contrib.UserPulls = user.Pulls
			known[key] = user.ok
		}
		byKey[key] = &contrib
		order = append(order, key)
	}

	out := make([]NotableContrib, 0, len(order))
	for _, k := range order {
		c := *byKey[k]
		if indepth {
			c.Percentage /= float64(c.Aggregated)
			if c.Maintainer {
				c.Stars = c.StargazerCount
			} else {
				c.Stars = int(math.Round(c.Percentage * float64(c.StargazerCount)))
			}
			// Upstream re-applies the filter with the indepth fields, but
			// only when the user's commits are known: without them the
			// repository is kept.
			if filter != "" && known[k] && c.Commits > 0 && !matchesFilter(filter, map[string]any{
				"handle":        c.Repo,
				"commits":       c.History,
				"commits.user":  c.Commits,
				"commits.user%": c.Percentage * 100,
				"maintainer":    c.Maintainer,
			}) {
				continue
			}
		}
		out = append(out, c)
	}
	if indepth {
		sortIndepth(out)
	}
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// addUserCounts fills the per-repository counts of the user's own
// issues / pull requests into stats, for the contribution types the
// plugin was asked to consider (upstream only collects them then). The
// two pagings are independent and run concurrently.
func addUserCounts(ctx context.Context, pc *plugins.PluginContext, login string, types []githubapi.RepositoryContributionType, stats map[string]userRepoStats) {
	if len(stats) == 0 {
		return
	}
	kinds := []struct {
		t     githubapi.RepositoryContributionType
		fetch func(context.Context, *githubapi.GraphQL, string) (map[string]int, bool, error)
		set   func(*userRepoStats, int)
		label string
	}{
		{githubapi.RepositoryContributionTypeIssue, userIssueCounts, func(s *userRepoStats, n int) { s.Issues = n }, "issues"},
		{githubapi.RepositoryContributionTypePullRequest, userPullRequestCounts, func(s *userRepoStats, n int) { s.Pulls = n }, "pull requests"},
	}
	type result struct {
		counts    map[string]int
		truncated bool
		err       error
		ran       bool
	}
	results := make([]result, len(kinds))
	var wg sync.WaitGroup
	for i, kind := range kinds {
		if !hasType(types, kind.t) {
			continue
		}
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			counts, truncated, err := kinds[i].fetch(ctx, pc.GraphQL, login)
			results[i] = result{counts, truncated, err, true}
		}(i)
	}
	wg.Wait()
	for i, r := range results {
		if !r.ran {
			continue
		}
		if r.err != nil {
			pc.Data.AppendError(xerrors.NewRetryableError(r.err))
			continue
		}
		if r.truncated {
			pc.Data.AppendError(fmt.Errorf("notable: user %s beyond %d unavailable (page cap reached)", kinds[i].label, userCountsMaxPages*userCountsPageSize))
		}
		for handle, s := range stats {
			kinds[i].set(&s, r.counts[handle])
			stats[handle] = s
		}
	}
}

func hasType(types []githubapi.RepositoryContributionType, t githubapi.RepositoryContributionType) bool {
	for _, x := range types {
		if x == t {
			return true
		}
	}
	return false
}

// sortIndepth mirrors upstream's indepth ordering: maintainers first,
// then by descending contribution percentage. A stable sort keeps the
// underlying STARGAZERS-DESC order for ties.
func sortIndepth(list []NotableContrib) {
	score := func(c NotableContrib) float64 {
		if c.Maintainer {
			return c.Percentage + 1
		}
		return c.Percentage
	}
	sort.SliceStable(list, func(i, j int) bool {
		return score(list[i]) > score(list[j])
	})
}

// ownerTypeFilter reads plugin_notable_from (default "organization").
func ownerTypeFilter(in map[string]any) string {
	v := strings.ToLower(strings.TrimSpace(stringInput(in, "plugin_notable_from")))
	switch v {
	case "all", "organization", "user":
		return v
	default:
		return "organization"
	}
}

// ownerTypeMatches applies the from filter to a repository's
// isInOrganization flag.
func ownerTypeMatches(from string, isOrg bool) bool {
	switch from {
	case "all":
		return true
	case "user":
		return !isOrg
	default: // organization
		return isOrg
	}
}

// includeSelf reads plugin_notable_self (default no = exclude own repos).
func includeSelf(in map[string]any) bool {
	return pluginutil.Truthy(in["plugin_notable_self"])
}

// contributionTypes reads plugin_notable_types (default "commit"),
// mapping the comma-separated slugs to the GraphQL enum.
func contributionTypes(in map[string]any) []githubapi.RepositoryContributionType {
	// ReadCSV normalizes every input shape — comma string (INPUT_* env),
	// []string (YAML config), and []any (INPUTS JSON, #664).
	raw := strings.Join(pluginutil.ReadCSV(in, "plugin_notable_types"), ",")
	if raw == "" {
		raw = "commit"
	}
	out := make([]githubapi.RepositoryContributionType, 0, 3)
	seen := make(map[githubapi.RepositoryContributionType]struct{}, 3)
	for _, tok := range strings.Split(raw, ",") {
		var t githubapi.RepositoryContributionType
		switch strings.ToLower(strings.TrimSpace(tok)) {
		case "commit":
			t = githubapi.RepositoryContributionTypeCommit
		case "pull_request":
			t = githubapi.RepositoryContributionTypePullRequest
		case "issue":
			t = githubapi.RepositoryContributionTypeIssue
		default:
			continue
		}
		if _, dup := seen[t]; dup {
			continue
		}
		seen[t] = struct{}{}
		out = append(out, t)
	}
	if len(out) == 0 {
		out = append(out, githubapi.RepositoryContributionTypeCommit)
	}
	return out
}

// skippedSet reads plugin_notable_skipped (newline- or comma-separated
// repository names / handles).
func skippedSet(in map[string]any) map[string]struct{} {
	set := make(map[string]struct{})
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s != "" {
			set[strings.ToLower(s)] = struct{}{}
		}
	}
	// Upstream merges the core repositories_skipped list into every
	// plugin's own skip list (data.shared["repositories.skipped"]).
	for _, key := range []string{"plugin_notable_skipped", "repositories_skipped"} {
		switch v := in[key].(type) {
		case string:
			for _, line := range strings.FieldsFunc(v, func(r rune) bool {
				return r == ',' || r == '\n' || r == '\r'
			}) {
				add(line)
			}
		case []string:
			for _, s := range v {
				add(s)
			}
		case []any:
			// INPUTS-JSON arrays decode to []any (#664).
			for _, s := range pluginutil.ReadCSVValue(v) {
				add(s)
			}
		}
	}
	return set
}

// isSkipped reports whether a repository handle matches the skipped set,
// either by bare repository name or by full "owner/repo" handle.
func isSkipped(nameWithOwner string, skipped map[string]struct{}) bool {
	if len(skipped) == 0 {
		return false
	}
	full := strings.ToLower(nameWithOwner)
	if _, ok := skipped[full]; ok {
		return true
	}
	repo := strings.ToLower(notableRepoName(nameWithOwner))
	_, ok := skipped[repo]
	return ok
}

// notableLimit reads plugin_notable_limit (default 5). ReadInt handles
// the string / float64 shapes that INPUT_* env and INPUTS JSON deliver
// (#661) — a bare v.(int) only ever matched YAML-config values.
func notableLimit(in map[string]any) int {
	if n, ok := pluginutil.ReadInt(in, "plugin_notable_limit"); ok && n > 0 {
		return n
	}
	return defaultLimit
}

// stringInput returns the string value for key, or "".
func stringInput(in map[string]any, key string) string {
	if in == nil {
		return ""
	}
	if v, ok := in[key].(string); ok {
		return v
	}
	return ""
}

// notableRepoName returns the repository name portion of a
// "owner/repo" handle.
func notableRepoName(nameWithOwner string) string {
	if _, repo, ok := strings.Cut(nameWithOwner, "/"); ok {
		return repo
	}
	return nameWithOwner
}

func notableOwnerLogin(n *notableRepoNode) string {
	if n == nil {
		return ""
	}
	if n.Owner != nil {
		if login := n.Owner.GetLogin(); login != "" {
			return login
		}
	}
	owner, _, ok := strings.Cut(n.NameWithOwner, "/")
	if ok {
		return owner
	}
	return ""
}

// notableOwnerAvatar returns the owner avatar URL projected by the
// UserNotable query (avatarUrl(size: 64)).
func notableOwnerAvatar(n *notableRepoNode) string {
	if n == nil || n.Owner == nil {
		return ""
	}
	return n.Owner.GetAvatarUrl()
}

func notableCommitCount(ref *githubapi.UserNotableUserRepositoriesContributedToRepositoryConnectionNodesRepositoryDefaultBranchRef) int {
	if ref == nil || ref.Target == nil || *ref.Target == nil {
		return 0
	}
	commit, ok := (*ref.Target).(*githubapi.UserNotableUserRepositoriesContributedToRepositoryConnectionNodesRepositoryDefaultBranchRefTargetCommit)
	if !ok || commit.History == nil {
		return 0
	}
	return commit.History.TotalCount
}

func watcherCount(n *notableRepoNode) int {
	if n == nil || n.Watchers == nil {
		return 0
	}
	return n.Watchers.TotalCount
}

func issueCount(n *notableRepoNode) int {
	if n == nil || n.Issues == nil {
		return 0
	}
	return n.Issues.TotalCount
}

func pullCount(n *notableRepoNode) int {
	if n == nil || n.PullRequests == nil {
		return 0
	}
	return n.PullRequests.TotalCount
}
