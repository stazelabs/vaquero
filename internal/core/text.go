package core

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

const controlMsg = "Remove the hidden control characters."

// HasControl is hasControl, for a client that checks text before sending
// it (vaquero import linear).
func HasControl(s string) bool { return hasControl(s) }

// hasControl reports a control character other than tab, newline or
// carriage return. A NUL in particular would slip past Go's checks and then
// trip SQLite's (its length() stops at NUL).
func hasControl(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool {
		return unicode.IsControl(r) && r != '\t' && r != '\n' && r != '\r'
	})
}

// HasFormat is hasFormat, the rule core applies to every one-line label
// (titles, tag names), for a client that checks them before sending
// (vaquero import linear), so the two can't drift apart.
func HasFormat(s string) bool { return hasFormat(s) }

// hasFormat reports a Unicode format character (category Cf: the bidi
// overrides and isolates, zero-width spaces and marks, the byte order
// mark) that a one-line label must not carry, since it can reorder or hide
// the text around it. The zero-width joiner and the variation selectors
// stay: emoji need them. So do the tag characters U+E0020 to U+E007E, but
// only inside a flag sequence (England's, Scotland's and Wales's flags): U+1F3F4
// then one or more of them, ended by U+E007F. Anywhere else they are
// invisible text. It also covers hasControl.
func hasFormat(s string) bool {
	if hasControl(s) {
		return true
	}
	rs := []rune(s)
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		if r == 0x1F3F4 {
			j := i + 1
			for j < len(rs) && rs[j] >= 0xe0020 && rs[j] <= 0xe007e {
				j++
			}
			if j > i+1 && j < len(rs) && rs[j] == 0xe007f {
				i = j
			}
			continue
		}
		if unicode.Is(unicode.Cf, r) && r != '\u200d' && (r < 0xfe00 || r > 0xfe0f) {
			return true
		}
	}
	return false
}

// lineText is text for a one-line label: it also refuses format
// characters.
func lineText(f fields, field, s string, max int, emptyMsg, longMsg string) string {
	return checkedLine(f, field, strings.TrimSpace(s), max, emptyMsg, longMsg)
}

// checkedLine is checked for a one-line label already trimmed.
func checkedLine(f fields, field, s string, max int, emptyMsg, longMsg string) string {
	if hasFormat(s) {
		f.add(field, controlMsg)
		return s
	}
	return checked(f, field, s, max, emptyMsg, longMsg)
}

// text trims s and records emptyMsg (when non-empty and s is blank),
// longMsg (when s is over max characters) or controlMsg against field.
func text(f fields, field, s string, max int, emptyMsg, longMsg string) string {
	return checked(f, field, strings.TrimSpace(s), max, emptyMsg, longMsg)
}

// checked records the same refusals as text, for an s already trimmed.
func checked(f fields, field, s string, max int, emptyMsg, longMsg string) string {
	switch {
	case hasControl(s):
		f.add(field, controlMsg)
	case s == "" && emptyMsg != "":
		f.add(field, emptyMsg)
	case utf8.RuneCountInString(s) > max:
		f.add(field, longMsg)
	}
	return s
}

// trimBlock trims trailing whitespace and leading blank lines, keeping the
// indentation of the first non-blank line (a comment may open with an
// indented code block).
func trimBlock(s string) string {
	for {
		i := strings.IndexByte(s, '\n')
		if i < 0 || strings.TrimSpace(s[:i]) != "" {
			break
		}
		s = s[i+1:]
	}
	return strings.TrimRightFunc(s, unicode.IsSpace)
}
