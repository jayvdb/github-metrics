package notable

import "testing"

func TestSkippedSet_MergesRepositoriesSkipped(t *testing.T) {
	t.Parallel()
	set := skippedSet(map[string]any{
		"plugin_notable_skipped": "a/one",
		"repositories_skipped":   "jayvdb/two,\nthree",
	})
	for _, h := range []string{"a/one", "jayvdb/two", "x/three"} {
		if !isSkipped(h, set) {
			t.Errorf("%s not skipped; set=%v", h, set)
		}
	}
	if isSkipped("x/four", set) {
		t.Errorf("x/four unexpectedly skipped")
	}
}
