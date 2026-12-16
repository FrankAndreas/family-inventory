// Package pytext has Python's string operations the rules rely on, which the Python backend before this one
// had: names, name keys and limits in the databases follow them, and Go's own differ in places.
package pytext

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/cases"
)

// isSpace is Python's whitespace: Go's unicode.IsSpace lacks the separators U+001C..U+001F.
func isSpace(r rune) bool { return unicode.IsSpace(r) || r >= 0x1c && r <= 0x1f }

// Strip is Python's str.strip(): Python's whitespace trimmed from both ends.
func Strip(s string) string {
	return strings.TrimFunc(s, isSpace)
}

// Casefold is Python's str.casefold(). A cases.Caser keeps state, so each call has its own.
func Casefold(s string) string { return cases.Fold().String(s) }

// Len is Python's len() of a str: code points, as the limits count them.
func Len(s string) int { return utf8.RuneCountInString(s) }

// Cut is s[:n] of a Python str: the first n code points.
func Cut(s string, n int) string {
	for i := range s {
		if n == 0 {
			return s[:i]
		}
		n--
	}
	return s
}

// Split is Python's str.split() without arguments: the pieces between runs of whitespace, none empty.
func Split(s string) []string {
	return strings.FieldsFunc(s, isSpace)
}
