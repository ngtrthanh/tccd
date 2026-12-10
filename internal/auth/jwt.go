package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// SessionTTL is how long an authenticated session (JWT) stays valid.
const SessionTTL = 8 * time.Hour

// MFAStageTTL is the lifetime of the short-lived token issued between the
// password step and the TOTP step.
const MFAStageTTL = 5 * time.Minute

// Token purposes.
const (
	PurposeSession = "session"
	PurposeMFA     = "mfa"
)

// ErrTokenInvalid is returned for malformed, expired or forged tokens.
var ErrTokenInvalid = errors.New("phiên đăng nhập không hợp lệ hoặc đã hết hạn")

// Claims is the JWT payload.
type Claims struct {
	Subject      int64  `json:"sub"`
	Username     string `json:"usr"`
	Name         string `json:"name"`
	Role         string `json:"role"`
	TokenVersion int    `json:"tv"`
	MFA          bool   `json:"mfa"`
	Purpose      string `json:"pur"`
	IssuedAt     int64  `json:"iat"`
	ExpiresAt    int64  `json:"exp"`
}

type header struct {
	Alg string `json:"alg"`
	Typ string `json:"typ"`
}

// Sign creates a compact HS256 JWT.
func Sign(secret []byte, c Claims) (string, error) {
	if c.IssuedAt == 0 {
		c.IssuedAt = time.Now().Unix()
	}
	if c.ExpiresAt == 0 {
		c.ExpiresAt = time.Now().Add(SessionTTL).Unix()
	}
	h, err := json.Marshal(header{Alg: "HS256", Typ: "JWT"})
	if err != nil {
		return "", err
	}
	p, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	enc := base64.RawURLEncoding
	signing := enc.EncodeToString(h) + "." + enc.EncodeToString(p)
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(signing))
	return signing + "." + enc.EncodeToString(mac.Sum(nil)), nil
}

// Verify parses and validates a JWT, returning its claims.
func Verify(secret []byte, token string) (*Claims, error) {
	parts := strings.Split(strings.TrimSpace(token), ".")
	if len(parts) != 3 {
		return nil, ErrTokenInvalid
	}
	enc := base64.RawURLEncoding
	hb, err := enc.DecodeString(parts[0])
	if err != nil {
		return nil, ErrTokenInvalid
	}
	var h header
	if err := json.Unmarshal(hb, &h); err != nil || h.Alg != "HS256" {
		return nil, ErrTokenInvalid
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(parts[0] + "." + parts[1]))
	sig, err := enc.DecodeString(parts[2])
	if err != nil || subtle.ConstantTimeCompare(sig, mac.Sum(nil)) != 1 {
		return nil, ErrTokenInvalid
	}
	pb, err := enc.DecodeString(parts[1])
	if err != nil {
		return nil, ErrTokenInvalid
	}
	var c Claims
	if err := json.Unmarshal(pb, &c); err != nil {
		return nil, ErrTokenInvalid
	}
	if c.ExpiresAt == 0 || time.Now().Unix() > c.ExpiresAt {
		return nil, fmt.Errorf("%w (hết hạn)", ErrTokenInvalid)
	}
	if c.Subject == 0 || c.Role == "" {
		return nil, ErrTokenInvalid
	}
	if c.Purpose == "" {
		c.Purpose = PurposeSession
	}
	return &c, nil
}
