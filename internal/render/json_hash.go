package render

import (
	"bytes"
	"crypto/md5" //nolint:gosec // MD5 is a non-security comparison key, matching Hash
	"encoding/hex"
	"encoding/json"
	"strings"

	xerrors "github.com/mjun0812/github-metrics/internal/errors"
)

// HashJSON returns the MD5 hex digest of the canonical form of a JSON
// document (keys sorted, insignificant whitespace removed), so two
// renders that differ only in formatting or key order compare equal.
// It backs `output_condition=data-changed` for `config_output: json`.
//
// Edge cases:
//
//   - Whitespace-only or empty input → ("", nil)
//   - Invalid JSON → ("", *xerrors.InputError)
func HashJSON(rendered string) (string, error) {
	if strings.TrimSpace(rendered) == "" {
		return "", nil
	}

	dec := json.NewDecoder(strings.NewReader(rendered))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return "", xerrors.NewInputError("rendered", err)
	}

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", xerrors.NewInputError("rendered", err)
	}

	sum := md5.Sum(buf.Bytes()) //nolint:gosec // hash is a non-security key
	return hex.EncodeToString(sum[:]), nil
}
