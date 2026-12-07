package languages

import "testing"

func TestParseInputs_MergesRepositoriesSkipped(t *testing.T) {
	t.Parallel()
	in := parseInputs(map[string]any{
		"plugin_languages_skipped": "a/one",
		"repositories_skipped":     "jayvdb/two, jayvdb/three",
	})
	for _, h := range []string{"a/one", "jayvdb/two", "jayvdb/three"} {
		if _, ok := in.skipped[h]; !ok {
			t.Errorf("%s missing from skipped=%v", h, in.skipped)
		}
	}
}
