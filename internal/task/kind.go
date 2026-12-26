package task

import "strings"

// CompareKind orders kinds for grouping: the same kind in any case is equal,
// and no kind comes last.
func CompareKind(a, b string) int {
	a, b = strings.ToLower(a), strings.ToLower(b)
	if (a == "") != (b == "") {
		if a == "" {
			return 1
		}
		return -1
	}
	return strings.Compare(a, b)
}
