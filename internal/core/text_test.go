package core

import "testing"

func TestCleanLineAndText(t *testing.T) {
	const (
		tagLetter = "\U000E0041" // hidden "A"
		variation = "\U000E0100"
		filler    = "\u3164" // a letter that looks like nothing
		override  = "\u202E" // shows the text after it backwards
	)
	tests := []struct{ name, in, line, text string }{
		{"line breaks", "x\ny\tz", "x y z", "x\ny\tz"},
		{"spaces", "  x \u00a0 y  ", "x y", "  x \u00a0 y  "},
		{"a character that looks like a space", "x\u2800\u2800y", "x y", "x\u2800\u2800y"},
		{"windows and old mac line ends", "x\r\ny\rz", "x y z", "x\ny\nz"},
		{"control characters", "x\x07y\x1b[31m", "xy[31m", "xy[31m"},
		{"hidden characters", "x" + tagLetter + variation + filler + override + "\u200by", "xy", "xy"},
		{"letters of other alphabets", "ø\tλ\n李", "ø λ 李", "ø\tλ\n李"},
		{"nothing visible", filler + filler, "", ""},
		{"code", "if a {\n\treturn\n}", "if a { return }", "if a {\n\treturn\n}"},
		{"broken bytes", "x\xffy", "x\uFFFDy", "x\uFFFDy"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := cleanLine(tt.in); got != tt.line {
				t.Errorf("cleanLine(%q) = %q, want %q", tt.in, got, tt.line)
			}
			if got := cleanText(tt.in); got != tt.text {
				t.Errorf("cleanText(%q) = %q, want %q", tt.in, got, tt.text)
			}
		})
	}
}
