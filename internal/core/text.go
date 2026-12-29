package core

import (
	"strings"
	"unicode"
)

// hidden reports characters that a screen doesn't show but a model still
// reads. Without them the owner approves exactly what the agent will get.
func hidden(r rune) bool {
	return unicode.In(r, unicode.Cc, unicode.Cf, unicode.Variation_Selector, unicode.Other_Default_Ignorable_Code_Point)
}

// cleanLine makes one visible line out of a summary, a description or a name.
func cleanLine(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r), r == '\u2800': // looks like a space, and an owner has to see all that they approve
			return ' '
		case hidden(r):
			return -1
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

var lineEnds = strings.NewReplacer("\r\n", "\n", "\r", "\n")

// cleanText removes hidden characters from a text and keeps its layout.
func cleanText(s string) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && hidden(r) {
			return -1
		}
		return r
	}, lineEnds.Replace(s))
}
