package passwords

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"
)

// Parameters after the OWASP Password Storage Cheat Sheet (Argon2id, 19 MiB, 2 iterations, 1 thread).
const (
	memoryKiB  = 19 * 1024
	iterations = 2
	threads    = 1
	saltLength = 16
	keyLength  = 32
	// maxHashBytes bounds the hash length read from a stored hash.
	maxHashBytes = 1024
)

// argon2id hashes with the parameters above; verifying uses the parameters stored in the hash.
type argon2id struct{}

// NewArgon2id returns the Argon2id hasher with the parameters of the service.
func NewArgon2id() Hasher { return argon2id{} }

var b64 = base64.RawStdEncoding

// Hash returns the PHC string $argon2id$v=19$m=…,t=…,p=…$<salt>$<hash>.
func (argon2id) Hash(password string) (string, error) {
	salt := make([]byte, saltLength)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(password), salt, iterations, memoryKiB, threads, keyLength)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, memoryKiB, iterations, threads,
		b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

var errNotArgon2id = errors.New("passwords: not an Argon2id hash")

// Verify compares the password with the hash in constant time.
func (argon2id) Verify(password, encoded string) (bool, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, errNotArgon2id
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return false, errNotArgon2id
	}
	var memory, time uint32
	var parallel uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &time, &parallel); err != nil {
		return false, errNotArgon2id
	}
	salt, err := b64.DecodeString(parts[4])
	if err != nil {
		return false, errNotArgon2id
	}
	want, err := b64.DecodeString(parts[5])
	if err != nil || len(want) == 0 || len(want) > maxHashBytes {
		return false, errNotArgon2id
	}
	got := argon2.IDKey([]byte(password), salt, time, memory, parallel, uint32(len(want))) //nolint:gosec // G115: len(want) ≤ maxHashBytes
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}
