package notable

import (
	"context"
	"errors"
	"fmt"

	"github.com/vektah/gqlparser/v2/gqlerror"

	"github.com/mjun0812/github-metrics/internal/githubapi"
)

// userCountsMaxPages caps the user issue / pull request paging at
// 100 pages of 100 (10,000 items each).
const userCountsMaxPages = 100

// userCountsPageSize is the page size for the user issue / pull request
// paging (the GraphQL maximum).
const userCountsPageSize = 100

// page is one page of repository handles from a user's issues or pull
// requests.
type page struct {
	repos     []string
	next      *string
	hasNext   bool
	exhausted bool
}

// countByRepository pages through fetch and counts the items per
// repository handle, mirroring upstream notable/index.mjs's indepth
// issue / pull request maps. truncated reports that the page cap was
// reached before the last page.
func countByRepository(ctx context.Context, fetch func(ctx context.Context, after *string) (page, error)) (counts map[string]int, truncated bool, err error) {
	counts = make(map[string]int)
	var cursor *string
	for i := 0; i < userCountsMaxPages; i++ {
		p, err := fetch(ctx, cursor)
		if err != nil {
			return nil, false, err
		}
		for _, r := range p.repos {
			if r != "" {
				counts[r]++
			}
		}
		if p.exhausted || !p.hasNext || p.next == nil {
			return counts, false, nil
		}
		cursor = p.next
	}
	return counts, true, nil
}

// userIssueCounts counts the issues login opened, per repository.
func userIssueCounts(ctx context.Context, gql *githubapi.GraphQL, login string) (map[string]int, bool, error) {
	return countByRepository(ctx, func(ctx context.Context, after *string) (page, error) {
		resp, err := gql.UserNotableIssues(ctx, login, userCountsPageSize, after)
		if err != nil && (!isPartial(err) || resp == nil || resp.User == nil || resp.User.Issues == nil) {
			return page{}, fmt.Errorf("notable: user issues: %w", err)
		}
		if resp == nil || resp.User == nil || resp.User.Issues == nil {
			return page{exhausted: true}, nil
		}
		conn := resp.User.Issues
		p := page{repos: make([]string, 0, len(conn.Nodes))}
		for _, n := range conn.Nodes {
			if n != nil && n.Repository != nil {
				p.repos = append(p.repos, n.Repository.NameWithOwner)
			}
		}
		if conn.PageInfo != nil {
			p.hasNext, p.next = conn.PageInfo.HasNextPage, conn.PageInfo.EndCursor
		}
		return p, nil
	})
}

// userPullRequestCounts counts the pull requests login opened, per
// repository.
func userPullRequestCounts(ctx context.Context, gql *githubapi.GraphQL, login string) (map[string]int, bool, error) {
	return countByRepository(ctx, func(ctx context.Context, after *string) (page, error) {
		resp, err := gql.UserNotablePullRequests(ctx, login, userCountsPageSize, after)
		if err != nil && (!isPartial(err) || resp == nil || resp.User == nil || resp.User.PullRequests == nil) {
			return page{}, fmt.Errorf("notable: user pull requests: %w", err)
		}
		if resp == nil || resp.User == nil || resp.User.PullRequests == nil {
			return page{exhausted: true}, nil
		}
		conn := resp.User.PullRequests
		p := page{repos: make([]string, 0, len(conn.Nodes))}
		for _, n := range conn.Nodes {
			if n != nil && n.Repository != nil {
				p.repos = append(p.repos, n.Repository.NameWithOwner)
			}
		}
		if conn.PageInfo != nil {
			p.hasNext, p.next = conn.PageInfo.HasNextPage, conn.PageInfo.EndCursor
		}
		return p, nil
	})
}

// isPartial reports a GraphQL response that carried errors alongside
// data, e.g. issues in an organization that blocks access until the
// token owner enables a stricter 2FA method: those nodes come back null
// and the rest of the page is still usable for counting.
func isPartial(err error) bool {
	var list gqlerror.List
	return errors.As(err, &list)
}
