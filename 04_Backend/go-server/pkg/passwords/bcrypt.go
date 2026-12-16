// Package passwords hashes passwords with bcrypt, compatible with the hashes jBCrypt wrote
// on the Kotlin server ($2a$, cost 10).
package passwords

import "golang.org/x/crypto/bcrypt"

type Bcrypt struct{ Cost int }

func New() Bcrypt { return Bcrypt{Cost: 10} }

func (b Bcrypt) Hash(password string) (string, error) {
	h, err := bcrypt.GenerateFromPassword([]byte(password), b.Cost)
	return string(h), err
}

// Matches is false for a wrong password and for an unreadable hash alike.
func (b Bcrypt) Matches(hash, password string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}
