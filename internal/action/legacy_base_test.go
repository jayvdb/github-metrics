package action

import "testing"

func TestApplyLegacyBaseCSV(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		in   map[string]any
		want map[string]any // expected chrome_* keys (exact set)
	}{
		{
			name: "csv maps to chrome keys",
			in:   map[string]any{"base": "header, activity,repositories"},
			want: map[string]any{"chrome_header": "yes", "chrome_activity": "yes", "chrome_repositories": "yes"},
		},
		{
			name: "empty base maps nothing",
			in:   map[string]any{"base": ""},
			want: map[string]any{},
		},
		{
			name: "explicit chrome keys win",
			in:   map[string]any{"base": "header,activity", "chrome_metadata": "yes"},
			want: map[string]any{"chrome_metadata": "yes"},
		},
		{
			name: "chrome defaults from the Actions runner do not block mapping",
			in:   map[string]any{"base": "header", "chrome_header": "false", "chrome_metadata": "no"},
			want: map[string]any{"chrome_header": "yes", "chrome_metadata": "no"},
		},
		{
			name: "no base input",
			in:   map[string]any{},
			want: map[string]any{},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			sources := map[string]string{}
			applyLegacyBaseCSV(tc.in, sources)
			got := map[string]any{}
			for k, v := range tc.in {
				if len(k) > 7 && k[:7] == "chrome_" {
					got[k] = v
				}
			}
			if len(got) != len(tc.want) {
				t.Fatalf("chrome keys = %v, want %v", got, tc.want)
			}
			for k, v := range tc.want {
				if got[k] != v {
					t.Errorf("%s = %v, want %v", k, got[k], v)
				}
			}
		})
	}
}
