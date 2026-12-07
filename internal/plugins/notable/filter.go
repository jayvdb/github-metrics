package notable

import (
	"math"
	"regexp"
	"strconv"
	"strings"
)

// filterSplit mirrors upstream's `text.split(/(?<!NOT) /)`: criteria are
// space-separated, except that "NOT " keeps the negated value attached.
// Go's regexp has no lookbehind, so NOT-prefixed spaces are protected by
// a placeholder before splitting.
const notPlaceholder = "\x00NOT\x00"

var (
	filterGT    = regexp.MustCompile(`^>(\d+)$`)
	filterGE    = regexp.MustCompile(`^>=(\d+)$`)
	filterLT    = regexp.MustCompile(`^<(\d+)$`)
	filterLE    = regexp.MustCompile(`^<=(\d+)$`)
	filterEQ    = regexp.MustCompile(`^(\d+)$`)
	filterRange = regexp.MustCompile(`^(\d+)..(\d+)$`)
)

// matchesFilter ports upstream source/app/metrics/utils.mjs
// filters.github: a GitHub-search-like query ("stars:>50 forks:<10")
// evaluated against a flat object. Every criterion must match (AND);
// comma-separated values within one criterion are alternatives (OR).
// A criterion whose field is absent from the object is treated as
// matching, so fields that only exist in indepth mode are ignored in
// basic mode.
func matchesFilter(text string, object map[string]any) bool {
	text = strings.ReplaceAll(text, "NOT ", notPlaceholder)
	for _, criteria := range strings.Split(text, " ") {
		criteria = strings.TrimSpace(strings.ReplaceAll(criteria, notPlaceholder, "NOT "))
		if criteria == "" {
			continue
		}
		if !matchCriteria(criteria, object) {
			return false
		}
	}
	return true
}

func matchCriteria(criteria string, object map[string]any) bool {
	parts := strings.Split(criteria, ":")
	key := parts[0]
	filters := ""
	if len(parts) > 1 {
		filters = parts[1]
	}
	field := strings.TrimSpace(key)
	switch {
	case strings.HasPrefix(field, "NOT "):
		field = strings.TrimSpace(field[3:])
	case strings.HasPrefix(field, "-"):
		field = strings.TrimSpace(field[1:])
	}
	value, ok := object[field]
	if !ok || value == nil {
		return true
	}
	for _, filter := range strings.Split(filters, ",") {
		filter = strings.TrimSpace(filter)
		if filter == "" {
			continue
		}
		if matchValue(key, filter, value) {
			return true
		}
	}
	return false
}

func matchValue(key, filter string, value any) bool {
	n, numeric := numericValue(value)
	if !numeric {
		s, _ := value.(string)
		switch {
		case strings.HasPrefix(filter, "NOT "):
			return s != strings.TrimSpace(filter[3:])
		case strings.HasPrefix(key, "-"):
			return s != filter
		default:
			return s == filter
		}
	}
	if b, isBool := value.(bool); isBool {
		switch filter {
		case "true":
			return b
		case "false":
			return !b
		}
	}
	num := func(m []string, i int) float64 {
		f, _ := strconv.ParseFloat(m[i], 64)
		return f
	}
	switch {
	case filter == "true" || filter == "false":
		return false
	case filterGT.MatchString(filter):
		return n > num(filterGT.FindStringSubmatch(filter), 1)
	case filterGE.MatchString(filter):
		return n >= num(filterGE.FindStringSubmatch(filter), 1)
	case filterLT.MatchString(filter):
		return n < num(filterLT.FindStringSubmatch(filter), 1)
	case filterLE.MatchString(filter):
		return n <= num(filterLE.FindStringSubmatch(filter), 1)
	case filterEQ.MatchString(filter):
		return n == num(filterEQ.FindStringSubmatch(filter), 1)
	case filterRange.MatchString(filter):
		m := filterRange.FindStringSubmatch(filter)
		return n >= num(m, 1) && n <= num(m, 2)
	default:
		return false
	}
}

// numericValue mirrors JavaScript's Number.isFinite(Number(value)) for
// the value types the notable plugin passes (ints, floats, bools,
// strings).
func numericValue(v any) (float64, bool) {
	switch x := v.(type) {
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case float64:
		return x, !math.IsNaN(x) && !math.IsInf(x, 0)
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return 0, true
		}
		f, err := strconv.ParseFloat(s, 64)
		return f, err == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
	default:
		return 0, false
	}
}
