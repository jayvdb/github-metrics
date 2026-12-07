package render_test

import (
	"testing"

	"github.com/mjun0812/github-metrics/internal/render"
)

func TestHashJSON(t *testing.T) {
	t.Parallel()
	a, err := render.HashJSON(`{"b":1,"a":[1,2,{"y":true,"x":null}]}`)
	if err != nil {
		t.Fatalf("HashJSON: %v", err)
	}
	b, err := render.HashJSON("{\n  \"a\": [1, 2, {\"x\": null, \"y\": true}],\n  \"b\": 1\n}\n")
	if err != nil {
		t.Fatalf("HashJSON: %v", err)
	}
	if a != b || len(a) != 32 {
		t.Errorf("formatting / key order changed the hash: %q vs %q", a, b)
	}
	c, _ := render.HashJSON(`{"b":2,"a":[1,2,{"y":true,"x":null}]}`)
	if a == c {
		t.Errorf("different data produced the same hash")
	}
	if h, err := render.HashJSON("  "); h != "" || err != nil {
		t.Errorf("blank input = (%q, %v), want empty, nil", h, err)
	}
	if _, err := render.HashJSON(`{"a":`); err == nil {
		t.Errorf("invalid JSON should error")
	}
}
