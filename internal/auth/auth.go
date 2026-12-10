// Package auth implements password hashing, TOTP (RFC 6238) and HS256 JWTs
// using only the Go standard library.
package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
)

// Roles supported by the application.
const (
	RoleAdmin      = "admin"
	RoleAccountant = "accountant"
	RoleViewer     = "viewer"
)

// RoleLabel returns the Vietnamese label of a role.
func RoleLabel(role string) string {
	switch role {
	case RoleAdmin:
		return "Quản trị"
	case RoleAccountant:
		return "Kế toán"
	case RoleViewer:
		return "Chỉ xem"
	}
	return role
}

// ValidRole reports whether r is a known role.
func ValidRole(r string) bool {
	return r == RoleAdmin || r == RoleAccountant || r == RoleViewer
}

// CanWrite reports whether the role may modify financial data.
func CanWrite(role string) bool { return role == RoleAdmin || role == RoleAccountant }

// IsAdmin reports whether the role has administrative rights.
func IsAdmin(role string) bool { return role == RoleAdmin }

// ---------------------------------------------------------------- passwords

const (
	hashScheme  = "pbkdf2-sha256"
	hashIters   = 210000
	hashKeyLen  = 32
	hashSaltLen = 16
)

// HashPassword derives a PBKDF2-HMAC-SHA256 hash in a self-describing format:
// pbkdf2-sha256$<iterations>$<base64 salt>$<base64 key>.
func HashPassword(password string) (string, error) {
	if len(password) < 8 {
		return "", fmt.Errorf("mật khẩu phải có ít nhất 8 ký tự")
	}
	salt := make([]byte, hashSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := PBKDF2SHA256([]byte(password), salt, hashIters, hashKeyLen)
	enc := base64.RawStdEncoding
	return fmt.Sprintf("%s$%d$%s$%s", hashScheme, hashIters, enc.EncodeToString(salt), enc.EncodeToString(key)), nil
}

// VerifyPassword compares a password against an encoded hash in constant time.
func VerifyPassword(encoded, password string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != hashScheme {
		return false
	}
	iters, err := strconv.Atoi(parts[1])
	if err != nil || iters < 1000 || iters > 5_000_000 {
		return false
	}
	enc := base64.RawStdEncoding
	salt, err := enc.DecodeString(parts[2])
	if err != nil {
		return false
	}
	want, err := enc.DecodeString(parts[3])
	if err != nil {
		return false
	}
	got := PBKDF2SHA256([]byte(password), salt, iters, len(want))
	return subtle.ConstantTimeCompare(got, want) == 1
}

// NeedsRehash reports whether a stored hash uses outdated parameters.
func NeedsRehash(encoded string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != hashScheme {
		return true
	}
	iters, err := strconv.Atoi(parts[1])
	return err != nil || iters < hashIters
}

// PBKDF2SHA256 implements PBKDF2 (RFC 8018) with HMAC-SHA256.
func PBKDF2SHA256(password, salt []byte, iter, keyLen int) []byte {
	prf := hmac.New(sha256.New, password)
	hashLen := prf.Size()
	blocks := (keyLen + hashLen - 1) / hashLen
	out := make([]byte, 0, blocks*hashLen)
	u := make([]byte, hashLen)
	var counter [4]byte

	for block := 1; block <= blocks; block++ {
		prf.Reset()
		prf.Write(salt)
		counter[0] = byte(block >> 24)
		counter[1] = byte(block >> 16)
		counter[2] = byte(block >> 8)
		counter[3] = byte(block)
		prf.Write(counter[:])
		out = prf.Sum(out)
		t := out[len(out)-hashLen:]
		copy(u, t)
		for n := 2; n <= iter; n++ {
			prf.Reset()
			prf.Write(u)
			u = prf.Sum(u[:0])
			for i := range u {
				t[i] ^= u[i]
			}
		}
	}
	return out[:keyLen]
}

// RandomToken returns n random bytes encoded with base64url.
func RandomToken(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// RandomHex returns n random bytes encoded as hex.
func RandomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}
