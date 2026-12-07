package action

import (
	"context"
	"fmt"
	"testing"
)

func jsonComparator(t *testing.T, existing, next string) (bool, error) {
	t.Helper()
	body := fmt.Sprintf(`{"content":%q,"encoding":"base64"}`, b64(existing))
	cmp := &HashComparator{
		REST:      newRESTComparator(t, &contentsMock{body: body}),
		RepoOwner: "o", RepoName: "r", Branch: "main",
		Filename: "github-metrics.json",
		NewBody:  []byte(next),
	}
	return cmp.Equal(context.Background())
}

func TestHashComparator_Equal_JSONSameData(t *testing.T) {
	t.Parallel()
	eq, err := jsonComparator(t, "{\n  \"b\": 1,\n  \"a\": [1, 2]\n}\n", `{"a":[1,2],"b":1}`)
	if err != nil {
		t.Fatalf("Equal: %v", err)
	}
	if !eq {
		t.Errorf("JSON with the same data should compare equal")
	}
}

func TestHashComparator_Equal_JSONChangedData(t *testing.T) {
	t.Parallel()
	eq, err := jsonComparator(t, `{"a":[1,2],"b":1}`, `{"a":[1,2],"b":2}`)
	if err != nil {
		t.Fatalf("Equal: %v", err)
	}
	if eq {
		t.Errorf("JSON with different data should differ")
	}
}

func TestHashComparator_Equal_JSONReplacesNonJSON(t *testing.T) {
	t.Parallel()
	eq, err := jsonComparator(t, sampleSVG, `{"a":1}`)
	if err != nil {
		t.Fatalf("Equal: %v", err)
	}
	if eq {
		t.Errorf("non-JSON existing content should count as changed")
	}
}
