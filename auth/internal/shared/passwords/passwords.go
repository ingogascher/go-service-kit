// Package passwords holds the password rules (12 to 128 characters, not equal to the user name, no other rules) and
// the Argon2id hashing (PHC string format).
package passwords

import (
	"strings"
	"unicode/utf8"
)

// Length limits in characters (not bytes).
const (
	MinLength = 12
	MaxLength = 128
)

// RuleError names the violated rule: "too_short", "too_long" or "equals_name".
type RuleError struct{ Reason string }

func (e *RuleError) Error() string { return "password rule violated: " + e.Reason }

// CheckRules checks a password for the user name; nil if it is valid.
func CheckRules(name, password string) error {
	switch n := utf8.RuneCountInString(password); {
	case n < MinLength:
		return &RuleError{Reason: "too_short"}
	case n > MaxLength:
		return &RuleError{Reason: "too_long"}
	case strings.EqualFold(password, name):
		return &RuleError{Reason: "equals_name"}
	}
	return nil
}

// Hasher hashes passwords and verifies a password against a stored hash.
type Hasher interface {
	Hash(password string) (string, error)
	Verify(password, encoded string) (bool, error)
}
