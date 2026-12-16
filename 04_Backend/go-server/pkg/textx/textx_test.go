package textx

import "testing"

func TestLengthsCountUTF16Units(t *testing.T) {
	if Len16("Астана") != 6 || Len16("🎉") != 2 {
		t.Fatal("UTF-16 length")
	}
	if Take16("а🎉б", 2) != "а" || Take16("а🎉б", 3) != "а🎉" {
		t.Fatal("take must not split a surrogate pair")
	}
}

func TestInstantNeedsSecondsAndOffset(t *testing.T) {
	for s, ok := range map[string]bool{
		"2026-12-20T19:00:00+05:00": true, "2026-12-20T14:00:00Z": true, "2026-12-20T14:00:00.5Z": true,
		"2026-12-20T19:00": false, "2026-12-20": false, "2026-12-20T19:00:00": false,
	} {
		if _, got := ParseInstant(s); got != ok {
			t.Errorf("%s: got %v want %v", s, got, ok)
		}
	}
}
