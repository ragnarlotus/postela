package storage

import (
	"strings"
	"unicode"

	"modernc.org/sqlite"
)

// Register before any SQLite connections are opened, including connections
// used for backup snapshots and migration operations.
func init() {
	sqlite.MustRegisterCollationUtf8("UNICODE_NOCASE", compareUnicodeNoCase)
}

// unicodeCaseKey maps each code point to the smallest code point in its
// Unicode simple case-folding equivalence class. Unlike lowercasing alone,
// this also handles characters with more than two case variants (e.g. sigma).
// It does not remove accents or transliterate characters.
func unicodeCaseKey(value string) string {
	return strings.Map(func(r rune) rune {
		minimum := r
		for folded := unicode.SimpleFold(r); folded != r; folded = unicode.SimpleFold(folded) {
			if folded < minimum {
				minimum = folded
			}
		}
		return minimum
	}, value)
}

// Use one canonical ordering for all comparisons, including equality, so
// SQLite's unique indexes have a consistent, transitive ordering.
func compareUnicodeNoCase(left, right string) int {
	return strings.Compare(unicodeCaseKey(left), unicodeCaseKey(right))
}
