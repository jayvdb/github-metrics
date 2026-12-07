package notable

import "testing"

func TestMatchesFilter(t *testing.T) {
	t.Parallel()
	obj := map[string]any{"name": "rust-lang/rust", "user": "rust-lang", "stars": 1000, "forks": 10, "maintainer": true, "commits.user%": 12.5}
	cases := []struct {
		filter string
		want   bool
	}{
		{"", true},
		{"stars:>50", true},
		{"stars:>1000", false},
		{"stars:>=1000", true},
		{"stars:<1000", false},
		{"stars:<=1000", true},
		{"stars:1000", true},
		{"stars:500..2000", true},
		{"stars:1..5", false},
		{"stars:>50 forks:<5", false},
		{"stars:>50 forks:<20", true},
		{"stars:1..5,>900", true},
		{"user:rust-lang", true},
		{"user:other", false},
		{"user:other,rust-lang", true},
		{"-user:rust-lang", false},
		{"-user:other", true},
		{"user:NOT rust-lang", false},
		{"user:NOT other", true},
		{"maintainer:true", true},
		{"maintainer:false", false},
		{"commits.user%:>10", true},
		{"watchers:>5", true},
	}
	for _, c := range cases {
		if got := matchesFilter(c.filter, obj); got != c.want {
			t.Errorf("matchesFilter(%q) = %v, want %v", c.filter, got, c.want)
		}
	}
}
