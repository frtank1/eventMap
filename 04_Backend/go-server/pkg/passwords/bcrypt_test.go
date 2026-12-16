package passwords

import "testing"

// Compatibility with hashes jBCrypt wrote is checked end to end by scripts/parity.py:
// an account registered on the Kotlin server logs in on the Go server.
func TestHashesRoundTripAndWrongPasswordsFail(t *testing.T) {
	b := Bcrypt{Cost: 4}
	h, err := b.Hash("пароль-123")
	if err != nil {
		t.Fatal(err)
	}
	if h[:4] != "$2a$" {
		t.Fatalf("prefix %q, jBCrypt reads $2a$", h[:4])
	}
	if !b.Matches(h, "пароль-123") || b.Matches(h, "пароль-124") || b.Matches("garbage", "x") {
		t.Fatal("match rules broken")
	}
}
