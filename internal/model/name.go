package model

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// foldLetters maps accented letters to the plain ones that some sources use.
var foldLetters = strings.NewReplacer(
	"á", "a", "à", "a", "â", "a", "ä", "a", "ã", "a", "å", "a", "ą", "a", "ă", "a", "æ", "ae",
	"ç", "c", "ć", "c", "č", "c", "ď", "d", "đ", "d", "ð", "d",
	"é", "e", "è", "e", "ê", "e", "ë", "e", "ę", "e", "ě", "e", "ė", "e", "ğ", "g",
	"í", "i", "ì", "i", "î", "i", "ï", "i", "ı", "i", "ł", "l", "ñ", "n", "ń", "n", "ň", "n",
	"ó", "o", "ò", "o", "ô", "o", "ö", "o", "õ", "o", "ø", "o", "ő", "o", "œ", "oe",
	"ř", "r", "ś", "s", "š", "s", "ş", "s", "ș", "s", "ß", "ss", "ť", "t", "ţ", "t", "ț", "t",
	"ú", "u", "ù", "u", "û", "u", "ü", "u", "ů", "u", "ű", "u", "ý", "y", "ÿ", "y",
	"ź", "z", "ż", "z", "ž", "z", "þ", "th",
)

// FoldText lowercases text and removes accents, so that the same word compares
// equal however a source spells it.
func FoldText(s string) string {
	s = foldLetters.Replace(strings.ToLower(s))
	return strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Mn, r) { // accents stored as separate characters
			return -1
		}
		return r
	}, s)
}

var nameSuffixes = []string{"jr", "sr", "ii", "iii", "iv"}

// NameParts returns the surname and all words of a name, in lower case without
// accents or punctuation.
func NameParts(name string) (surname string, words []string) {
	split := func(s string) []string {
		return strings.FieldsFunc(FoldText(s), func(r rune) bool { return !unicode.IsLetter(r) && r != '\'' && r != '’' && r != '-' })
	}
	words = split(name)
	last, _, comma := strings.Cut(name, ",")
	if first := split(last); comma && len(first) > 0 {
		return first[len(first)-1], words
	}
	// The surname is the last word, apart from initials ("Lovelace A") and
	// suffixes ("King Jr").
	for _, w := range slices.Backward(words) {
		if utf8.RuneCountInString(w) > 1 && !slices.Contains(nameSuffixes, w) {
			return w, words
		}
	}
	return "", words
}
