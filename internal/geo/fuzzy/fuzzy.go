// Package fuzzy finds names that were typed with mistakes: "rua da auroa"
// finds "Rua da Aurora".
//
// A name is found when every word typed is one of its words, give or take a
// few mistakes. Capital letters, accents and punctuation never count (see
// package textfold), and neither do the order of the words or the words of
// the name that were not typed: "aurora" alone finds the same street.
//
// A mistake is a letter too many, a letter missing, a letter in the place of
// another, or two letters next to each other swapped. How many a word may
// have is chosen by who asks, up to two, and a short word is given fewer,
// because a short word with two letters changed is another word:
//
//	1 or 2 letters   none
//	3 to 5 letters   one at most
//	6 or more        two at most
package fuzzy

import (
	"strings"

	"portfolio/internal/geo/textfold"
)

// MaxErrors is the most mistakes that can be accepted in a word.
const MaxErrors = 2

// Query is what was typed, ready to be compared with names. It keeps the
// memory its comparisons need, so one Query serves one search at a time.
type Query struct {
	words []queryWord
	name  []rune // the word of the name being compared
	rows  [3][]int
}

// queryWord is one word of what was typed.
type queryWord struct {
	letters []rune
	text    string // the same letters, for the comparison that accepts no mistake
	allowed int    // mistakes this word may have
}

// NewQuery prepares what was typed, accepting up to so many mistakes in each
// word: from none to MaxErrors. It reports false when the text has no letter
// and no digit: there is nothing to look for.
func NewQuery(text string, errors int) (*Query, bool) {
	query := &Query{}
	for _, word := range strings.Fields(textfold.Fold(text)) {
		letters := []rune(word)
		query.words = append(query.words, queryWord{letters: letters, text: word, allowed: max(0, min(errors, allowedIn(len(letters))))})
	}
	return query, len(query.words) > 0
}

// allowedIn returns how many mistakes a word of so many letters may have.
func allowedIn(letters int) int {
	switch {
	case letters <= 2:
		return 0
	case letters <= 5:
		return 1
	}
	return MaxErrors
}

// Match compares a name, as the map writes it, with what was typed. It
// reports whether the name is found and, when it is, the mistakes it took:
// for each word typed, those of the word of the name nearest to it, added up.
func (q *Query) Match(name string) (errors int, matched bool) {
	folded := textfold.Fold(name)
	for i := range q.words {
		typed := &q.words[i]
		best := typed.allowed + 1 // the mistakes of the nearest word so far; this much is too many
		for rest := folded; rest != "" && best > 0; {
			word := rest
			if end := strings.IndexByte(rest, ' '); end >= 0 {
				word, rest = rest[:end], rest[end+1:]
			} else {
				rest = ""
			}
			if typed.allowed == 0 {
				if word == typed.text {
					best = 0
				}
				continue
			}
			q.name = q.name[:0]
			for _, letter := range word {
				q.name = append(q.name, letter)
			}
			best = min(best, q.distance(typed.letters, q.name))
		}
		if best > typed.allowed {
			return 0, false
		}
		errors += best
	}
	return errors, true
}

// distance returns how many mistakes turn one word into the other; for two
// words whose lengths alone put them more than MaxErrors apart, any number
// above MaxErrors.
//
// It is the classic table, filled row by row: the cell of row i and column j
// holds the mistakes between the first i letters of one word and the first j
// of the other. A cell comes from the one before it in its row (a letter too
// many), the one above (a letter missing), the one above and before (the
// same letter, or one in the place of another) or, when the last two letters
// of each are the same two swapped, the one two rows above and two columns
// before. Three rows are kept: the one being filled and the two above it.
func (q *Query) distance(a, b []rune) int {
	if len(a)-len(b) > MaxErrors || len(b)-len(a) > MaxErrors {
		return MaxErrors + 1
	}
	for i := range q.rows {
		if cap(q.rows[i]) <= len(b) {
			q.rows[i] = make([]int, 2*len(b)+8)
		}
		q.rows[i] = q.rows[i][:len(b)+1]
	}
	before, above, row := q.rows[0], q.rows[1], q.rows[2]
	for j := range above {
		above[j] = j
	}
	for i := 1; i <= len(a); i++ {
		row[0] = i
		for j := 1; j <= len(b); j++ {
			changed := 1
			if a[i-1] == b[j-1] {
				changed = 0
			}
			row[j] = min(row[j-1]+1, above[j]+1, above[j-1]+changed)
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				row[j] = min(row[j], before[j-2]+1)
			}
		}
		before, above, row = above, row, before
	}
	return above[len(b)]
}
