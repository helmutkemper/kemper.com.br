// Package textfold reduces text to a form in which names written in different
// ways compare as equal: "Itaú", "ITAU" and "itau" all become "itau".
package textfold

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Fold returns text in lower case, without accents, with every run of spaces
// and punctuation replaced by a single space and none at the ends:
//
//	"Banco do Brasil S.A."  -> "banco do brasil s a"
//	"São João - Centro"     -> "sao joao centro"
//
// The accents removed are the ones of Portuguese and of the other languages
// written with Latin letters that show up in Brazilian names. Letters of
// other alphabets are kept, in lower case.
func Fold(text string) string {
	// Most names are plain ASCII: those are folded without decoding runes.
	var builder strings.Builder
	builder.Grow(len(text))
	pendingSpace := false
	write := func(folded string) {
		if pendingSpace && builder.Len() > 0 {
			builder.WriteByte(' ')
		}
		pendingSpace = false
		builder.WriteString(folded)
	}
	for index := 0; index < len(text); {
		if char := text[index]; char < utf8.RuneSelf {
			index++
			switch {
			case char >= 'a' && char <= 'z', char >= '0' && char <= '9':
				write(text[index-1 : index])
			case char >= 'A' && char <= 'Z':
				write(lowerASCII[char-'A' : char-'A'+1])
			default:
				pendingSpace = true
			}
			continue
		}
		char, size := utf8.DecodeRuneInString(text[index:])
		index += size
		switch {
		case unicode.Is(unicode.Mn, char):
			// A combining accent that follows its letter ("a" + "~"): dropped,
			// without breaking the word.
		case unicode.IsLetter(char) || unicode.IsDigit(char):
			lower := unicode.ToLower(char)
			if plain, ok := unaccented[lower]; ok {
				write(plain)
			} else {
				write(string(lower))
			}
		default:
			pendingSpace = true
		}
	}
	return builder.String()
}

// Contains reports whether text, once folded, contains the already folded
// words: Contains("Banco do Brasil S.A.", "banco do brasil") is true. An
// empty folded matches everything.
func Contains(text, folded string) bool {
	return strings.Contains(Fold(text), folded)
}

const lowerASCII = "abcdefghijklmnopqrstuvwxyz"

// unaccented maps lower-case letters to their plain form.
var unaccented = map[rune]string{
	'à': "a", 'á': "a", 'â': "a", 'ã': "a", 'ä': "a", 'å': "a", 'ā': "a", 'ă': "a", 'ą': "a",
	'ç': "c", 'ć': "c", 'č': "c",
	'ď': "d", 'đ': "d",
	'è': "e", 'é': "e", 'ê': "e", 'ë': "e", 'ē': "e", 'ė': "e", 'ę': "e", 'ě': "e",
	'ğ': "g",
	'ì': "i", 'í': "i", 'î': "i", 'ï': "i", 'ī': "i", 'ı': "i",
	'ł': "l",
	'ñ': "n", 'ń': "n", 'ň': "n",
	'ò': "o", 'ó': "o", 'ô': "o", 'õ': "o", 'ö': "o", 'ø': "o", 'ō': "o", 'ő': "o",
	'ř': "r",
	'ś': "s", 'š': "s", 'ş': "s",
	'ť': "t", 'ţ': "t",
	'ù': "u", 'ú': "u", 'û': "u", 'ü': "u", 'ū': "u", 'ů': "u", 'ű': "u",
	'ý': "y", 'ÿ': "y",
	'ź': "z", 'ż': "z", 'ž': "z",
	'ß': "ss", 'æ': "ae", 'œ': "oe",
	'ª': "a", 'º': "o", // ordinal marks: "1ª", "nº"
}
