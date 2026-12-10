package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/hex"
	"fmt"
	"net/url"
	"strings"
	"time"
)

const (
	totpDigits = 6
	totpPeriod = 30 // seconds
	totpSkew   = 1  // accept +/- 1 step for clock drift
)

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// NewTOTPSecret returns a fresh base32-encoded 160-bit secret.
func NewTOTPSecret() string {
	b := make([]byte, 20)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return b32.EncodeToString(b)
}

// TOTPCode computes the 6-digit code for the given counter step.
func TOTPCode(secret string, t time.Time) (string, error) {
	key, err := b32.DecodeString(strings.ToUpper(strings.TrimSpace(secret)))
	if err != nil {
		return "", fmt.Errorf("khoá TOTP không hợp lệ")
	}
	counter := uint64(t.Unix() / totpPeriod)
	var msg [8]byte
	for i := 7; i >= 0; i-- {
		msg[i] = byte(counter)
		counter >>= 8
	}
	mac := hmac.New(sha1.New, key)
	mac.Write(msg[:])
	sum := mac.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	bin := (uint32(sum[off])&0x7f)<<24 |
		uint32(sum[off+1])<<16 |
		uint32(sum[off+2])<<8 |
		uint32(sum[off+3])
	return fmt.Sprintf("%0*d", totpDigits, bin%1_000_000), nil
}

// ValidateTOTP checks a code allowing one step of clock drift.
func ValidateTOTP(secret, code string, now time.Time) bool {
	code = strings.Join(strings.Fields(code), "")
	if len(code) != totpDigits {
		return false
	}
	for offset := -totpSkew; offset <= totpSkew; offset++ {
		want, err := TOTPCode(secret, now.Add(time.Duration(offset*totpPeriod)*time.Second))
		if err != nil {
			return false
		}
		if subtle.ConstantTimeCompare([]byte(want), []byte(code)) == 1 {
			return true
		}
	}
	return false
}

// OtpAuthURL builds the otpauth:// URI used by authenticator apps and QR codes.
func OtpAuthURL(issuer, account, secret string) string {
	label := url.PathEscape(issuer) + ":" + url.PathEscape(account)
	q := url.Values{}
	q.Set("secret", secret)
	q.Set("issuer", issuer)
	q.Set("algorithm", "SHA1")
	q.Set("digits", fmt.Sprint(totpDigits))
	q.Set("period", fmt.Sprint(totpPeriod))
	return "otpauth://totp/" + label + "?" + q.Encode()
}

// NewRecoveryCodes returns n human-friendly single-use recovery codes.
func NewRecoveryCodes(n int) []string {
	out := make([]string, 0, n)
	for i := 0; i < n; i++ {
		raw := RandomHex(5) // 10 hex chars
		out = append(out, strings.ToUpper(raw[0:5])+"-"+strings.ToUpper(raw[5:10]))
	}
	return out
}

// HashRecoveryCode hashes a recovery code for storage.
func HashRecoveryCode(code string) string {
	sum := sha256.Sum256([]byte(NormalizeRecoveryCode(code)))
	return hex.EncodeToString(sum[:])
}

// NormalizeRecoveryCode strips separators and upper-cases a code.
func NormalizeRecoveryCode(code string) string {
	code = strings.ToUpper(strings.TrimSpace(code))
	code = strings.ReplaceAll(code, "-", "")
	code = strings.ReplaceAll(code, " ", "")
	return code
}

// MatchRecoveryCode finds the index of a matching hashed recovery code.
func MatchRecoveryCode(hashed []string, code string) int {
	target := HashRecoveryCode(code)
	for i, h := range hashed {
		if subtle.ConstantTimeCompare([]byte(h), []byte(target)) == 1 {
			return i
		}
	}
	return -1
}
