// Package textx holds the string rules of the Kotlin server. Lengths count UTF-16 units,
// as Kotlin's String.length and take() did, so limits cut at the same place.
package textx

import (
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
)

func Len16(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}

// Take16 keeps the first n UTF-16 units; a surrogate pair is not split.
func Take16(s string, n int) string {
	used := 0
	for i, r := range s {
		l := utf16.RuneLen(r)
		if used+l > n {
			return s[:i]
		}
		used += l
	}
	return s
}

func Trim(s string) string { return strings.TrimFunc(s, unicode.IsSpace) }

func IsBlank(s string) bool { return Trim(s) == "" }

// HasControl: a control character other than newline and tab, or DEL.
func HasControl(s string) bool {
	for _, r := range s {
		if (r < 32 && r != '\n' && r != '\t') || r == 127 {
			return true
		}
	}
	return false
}

// NonEmptyTrimmed is Kotlin's s?.trim()?.takeIf { it.isNotEmpty() }.
func NonEmptyTrimmed(s *string) *string {
	if s == nil {
		return nil
	}
	t := Trim(*s)
	if t == "" {
		return nil
	}
	return &t
}

// Full reports a whole-string match, like Kotlin's Regex.matches.
func Full(re *regexp.Regexp, s string) bool {
	loc := re.FindStringIndex(s)
	return loc != nil && loc[0] == 0 && loc[1] == len(s)
}

// MustFull compiles an anchored pattern.
func MustFull(pattern string) *regexp.Regexp { return regexp.MustCompile(`^(?:` + pattern + `)$`) }

// ParseInstant accepts what java.time.Instant.parse accepts on JDK 17: an ISO date-time with
// seconds, optional fraction and a Z or ±hh:mm offset.
func ParseInstant(s string) (time.Time, bool) {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

func ParseDate(s string) (time.Time, bool) {
	t, err := time.Parse("2006-01-02", s)
	return t, err == nil
}

func Ptr[T any](v T) *T { return &v }

func Deref[T any](p *T, def T) T {
	if p == nil {
		return def
	}
	return *p
}

// Sub16 is Kotlin's substring(from, to) in UTF-16 units; callers check the length first.
func Sub16(s string, from, to int) string {
	u := utf16.Encode([]rune(s))
	if from < 0 || to > len(u) || from > to {
		return ""
	}
	return string(utf16.Decode(u[from:to]))
}
