// Package passwords holds the password rules (12 to 128 characters, not equal to the user name, no other rules) and
// the Argon2id hashing (PHC string format).
package passwords

import (
	"errors"
	"regexp"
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

// Rule is a password rule of the project in addition to the rules above: it returns the reason of a violation
// (a–z and "_", starting with a letter), "" if the password is valid.
type Rule func(name, password string) (reason string)

// ruleReasonFallback is the reason of a violated project rule whose own reason does not follow the contract.
const ruleReasonFallback = "password_rule"

// reasonForm is the form of the reason of a project rule (a–z and "_", starting with a letter).
var reasonForm = regexp.MustCompile(`^[a-z][a-z_]*$`)

// Check checks a password for the user name against the rules above and then the project's rule (nil: none); nil
// if it is valid. A violation of the rules above wins over one of the project's rule.
func Check(extra Rule, name, password string) error {
	if err := CheckRules(name, password); err != nil || extra == nil {
		return err
	}
	reason := extra(name, password)
	switch {
	case reason == "":
		return nil
	case !reasonForm.MatchString(reason):
		return &RuleError{Reason: ruleReasonFallback}
	}
	return &RuleError{Reason: reason}
}

// Violation is the reason of the violated password rule, "" if the password follows all of them.
func Violation(extra Rule, name, password string) string {
	var rule *RuleError
	if errors.As(Check(extra, name, password), &rule) {
		return rule.Reason
	}
	return ""
}
