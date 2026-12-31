package sourcecode

import "testing"

// TestLanguageByFilename asserts the repository's reported languages
// settle an extension that several languages share, and that files with
// one candidate keep enry's pick whatever the repository reports.
func TestLanguageByFilename(t *testing.T) {
	t.Parallel()
	rust := map[string]struct{}{"Rust": {}}
	tests := map[string]struct {
		filename string
		reported map[string]struct{}
		want     string
	}{
		// .rs is shared by XML, Rust and RenderScript; with no content
		// enry alone picks XML.
		"ambiguous, repository reports a candidate": {filename: "src/lib.rs", reported: rust, want: "Rust"},
		"ambiguous, no repository languages":        {filename: "src/lib.rs", want: "XML"},
		"ambiguous, no candidate reported": {
			filename: "src/lib.rs",
			reported: map[string]struct{}{"Go": {}},
			want:     "XML",
		},
		"single candidate ignores the report": {
			filename: "web/app.ts",
			reported: map[string]struct{}{"Rust": {}},
			want:     "TypeScript",
		},
		"unknown extension": {filename: "LICENSE.xyzzy", reported: rust, want: ""},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got := LanguageByFilename(tc.filename, tc.reported); got != tc.want {
				t.Fatalf("LanguageByFilename(%q) = %q, want %q", tc.filename, got, tc.want)
			}
		})
	}
}
