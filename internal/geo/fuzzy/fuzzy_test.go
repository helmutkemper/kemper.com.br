package fuzzy

import (
	"math/rand"
	"testing"
)

func TestMatch(t *testing.T) {
	for _, test := range []struct {
		typed   string
		allowed int
		name    string
		errors  int // -1: not found
	}{
		// No mistake accepted: the words as they are, whatever the capitals,
		// the accents, the punctuation, the order and the words left out.
		{"rua da aurora", 0, "Rua da Aurora", 0},
		{"RUA DA AURORA", 0, "Rua da Aurora", 0},
		{"aurora", 0, "Rua da Aurora", 0},
		{"aurora rua", 0, "Rua da Aurora", 0},
		{"sao joao", 0, "Avenida São João", 0},
		{"São João", 0, "Avenida Sao Joao", 0},
		{"d'agua", 0, "Rua Olho d'Água", 0},
		{"rua da auroa", 0, "Rua da Aurora", -1},
		{"aurora boreal", 0, "Rua da Aurora", -1},
		{"auro", 0, "Rua da Aurora", -1}, // a piece of a word is not the word

		// One mistake in a word: a letter missing, too many, changed, or two
		// swapped.
		{"rua da auroa", 1, "Rua da Aurora", 1},
		{"rua da auurora", 1, "Rua da Aurora", 1},
		{"rua da aurira", 1, "Rua da Aurora", 1},
		{"rua da auorra", 1, "Rua da Aurora", 1},
		{"rua da aruroa", 1, "Rua da Aurora", -1}, // two swaps
		{"rua da auro", 1, "Rua da Aurora", -1},
		{"ruo da aurira", 1, "Rua da Aurora", 2}, // one in each of two words
		{"aurora", 1, "Rua Aurea", -1},
		{"aurea", 1, "Rua Aurora", -1},

		// Two mistakes, in a word long enough for them.
		{"rua da aruroa", 2, "Rua da Aurora", 2},
		{"rua da auro", 2, "Rua da Aurora", -1}, // "auro" has four letters: one mistake at most
		{"conselhero agiar", 2, "Avenida Conselheiro Aguiar", 2},
		{"conselhero agiar", 1, "Avenida Conselheiro Aguiar", 2},
		{"conselro", 2, "Avenida Conselheiro Aguiar", -1},
		{"aurora", 2, "Rua Aurea", 2},

		// Short words accept fewer mistakes, whatever was asked.
		{"de", 2, "Rua da Aurora", -1},
		{"da", 2, "Rua da Aurora", 0},
		{"sol", 2, "Rua do Sul", 1},
		{"sol", 2, "Rua dos Sais", -1},
		{"sol", 0, "Rua do Sul", -1},

		// The nearest word of the name is the one that counts.
		{"aurora", 2, "Rua Aurea da Aurora", 0},
		{"marques", 1, "Rua Marquez do Marques", 0},

		// A word typed twice asks nothing more than typed once.
		{"aurora aurora", 0, "Rua da Aurora", 0},

		// Names with nothing to compare, and letters of other alphabets.
		{"aurora", 2, "", -1},
		{"aurora", 2, "---", -1},
		{"улица", 1, "Улица Ленина", 0},
		{"улиса", 1, "Улица Ленина", 1},
		{"1", 2, "Rua 1", 0},
		{"1", 2, "Rua 2", -1},
		{"12", 2, "Rua 21", -1},
		{"121", 2, "Rua 211", 1},
	} {
		query, ok := NewQuery(test.typed, test.allowed)
		if !ok {
			t.Fatalf("NewQuery(%q) found nothing to look for", test.typed)
		}
		errors, matched := query.Match(test.name)
		if want := test.errors >= 0; matched != want || (matched && errors != test.errors) || (!matched && errors != 0) {
			t.Errorf("%q with %d mistakes against %q: %d, %v; want %d", test.typed, test.allowed, test.name, errors, matched, test.errors)
		}
	}
}

func TestNewQuery(t *testing.T) {
	for _, text := range []string{"", "   ", "-- ' .", "\t\n"} {
		if _, ok := NewQuery(text, 1); ok {
			t.Errorf("NewQuery(%q) found something to look for", text)
		}
	}
	// A number of mistakes out of range is brought into it.
	if query, _ := NewQuery("conselheiro", 99); query.words[0].allowed != MaxErrors {
		t.Errorf("99 mistakes asked: %d allowed", query.words[0].allowed)
	}
	query, _ := NewQuery("conselheiro", -3)
	if query.words[0].allowed != 0 {
		t.Errorf("-3 mistakes asked: %d allowed", query.words[0].allowed)
	}
	if _, matched := query.Match("Avenida Conselheiro Aguiar"); !matched {
		t.Error("a negative number of mistakes does not find the word as it is")
	}
	for letters, want := range map[int]int{1: 0, 2: 0, 3: 1, 5: 1, 6: 2, 30: 2} {
		if got := allowedIn(letters); got != want {
			t.Errorf("a word of %d letters may have %d mistakes; want %d", letters, got, want)
		}
	}
}

// slowDistance counts mistakes by trying everything: the definition, with
// no table.
func slowDistance(a, b []rune) int {
	switch {
	case len(a) == 0:
		return len(b)
	case len(b) == 0:
		return len(a)
	}
	changed := 1
	if a[len(a)-1] == b[len(b)-1] {
		changed = 0
	}
	best := min(slowDistance(a[:len(a)-1], b)+1, slowDistance(a, b[:len(b)-1])+1, slowDistance(a[:len(a)-1], b[:len(b)-1])+changed)
	if len(a) > 1 && len(b) > 1 && a[len(a)-1] == b[len(b)-2] && a[len(a)-2] == b[len(b)-1] {
		best = min(best, slowDistance(a[:len(a)-2], b[:len(b)-2])+1)
	}
	return best
}

func TestDistanceSameAsTheDefinition(t *testing.T) {
	random := rand.New(rand.NewSource(7))
	word := func() []rune {
		letters := make([]rune, random.Intn(8))
		for i := range letters {
			letters[i] = rune('a' + random.Intn(3)) // few letters: many repeated, many swaps
		}
		return letters
	}
	query := &Query{}
	for round := 0; round < 20_000; round++ {
		a, b := word(), word()
		got, want := query.distance(a, b), slowDistance(a, b)
		if apart := max(len(a)-len(b), len(b)-len(a)); apart > MaxErrors {
			// Lengths too far apart: only "more than MaxErrors" is promised.
			if got <= MaxErrors || want <= MaxErrors {
				t.Fatalf("distance(%q, %q) = %d, by the definition %d: lengths %d apart", string(a), string(b), got, want, apart)
			}
			continue
		}
		if got != want {
			t.Fatalf("distance(%q, %q) = %d; by the definition, %d", string(a), string(b), got, want)
		}
	}
}

// The rows of the table grow with the words, also when a word is exactly as
// long as the rows already are.
func TestDistanceOfWordsThatGrow(t *testing.T) {
	query := &Query{}
	for round := 0; round < 6; round++ {
		length := max(cap(query.rows[0]), 1) // as long as the rows are now
		word := make([]rune, length)
		for i := range word {
			word[i] = rune('a' + i%26)
		}
		longer := append(append([]rune{}, word...), 'x')
		if got := query.distance(word, word); got != 0 {
			t.Fatalf("a word of %d letters and itself: %d mistakes", length, got)
		}
		if got := query.distance(word, longer); got != 1 {
			t.Fatalf("a word of %d letters and the same with one more: %d mistakes", length, got)
		}
		if got := query.distance(longer, word); got != 1 {
			t.Fatalf("a word of %d letters and the same with one fewer: %d mistakes", length+1, got)
		}
	}
	if cap(query.rows[0]) < 100 {
		t.Fatalf("the rows only grew to %d", cap(query.rows[0]))
	}
}

func TestMatchDoesNotAllocateForPlainNames(t *testing.T) {
	query, _ := NewQuery("rua da auroa", 2)
	query.Match("Avenida Conselheiro Rosa e Silva") // the first comparison makes the rows
	// A name with a capital letter is folded into a new text: one piece of
	// memory, and no other.
	if allocations := testing.AllocsPerRun(200, func() { query.Match("Rua da Aurora") }); allocations > 1 {
		t.Fatalf("Match allocates %.1f times per name", allocations)
	}
}

func BenchmarkMatch(b *testing.B) {
	query, _ := NewQuery("conselhero aguiar", 1)
	names := []string{"Avenida Conselheiro Aguiar", "Rua da Aurora", "Rua Um", "Travessa do Bom Jesus", "Avenida Governador Agamenon Magalhães", "Rua José de Alencar"}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		query.Match(names[i%len(names)])
	}
}
