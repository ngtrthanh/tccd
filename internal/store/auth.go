package store

import (
	"database/sql"
	"encoding/json"
	"strings"
	"time"
)

// User is an application account.
type User struct {
	ID            int64    `json:"id"`
	Username      string   `json:"username"`
	DisplayName   string   `json:"display_name"`
	Role          string   `json:"role"`
	PasswordHash  string   `json:"-"`
	TOTPSecret    string   `json:"-"`
	MFAEnabled    bool     `json:"mfa_enabled"`
	RecoveryCodes []string `json:"-"`
	TokenVersion  int      `json:"-"`
	Disabled      bool     `json:"disabled"`
	PasswordGen   bool     `json:"password_generated"`
	CreatedAt     string   `json:"created_at"`
	UpdatedAt     string   `json:"updated_at"`
	LastLoginAt   string   `json:"last_login_at"`
}

const userSelect = `SELECT id, username, display_name, role, password_hash,
	COALESCE(totp_secret,''), mfa_enabled, COALESCE(recovery_codes,'[]'), token_version,
	disabled, password_gen, COALESCE(created_at,''), COALESCE(updated_at,''), COALESCE(last_login_at,'')
	FROM users`

func scanUser(sc interface{ Scan(...any) error }) (*User, error) {
	var u User
	var mfa, dis, gen int
	var codes string
	if err := sc.Scan(&u.ID, &u.Username, &u.DisplayName, &u.Role, &u.PasswordHash,
		&u.TOTPSecret, &mfa, &codes, &u.TokenVersion, &dis, &gen,
		&u.CreatedAt, &u.UpdatedAt, &u.LastLoginAt); err != nil {
		return nil, err
	}
	u.MFAEnabled = mfa == 1
	u.Disabled = dis == 1
	u.PasswordGen = gen == 1
	_ = json.Unmarshal([]byte(codes), &u.RecoveryCodes)
	return &u, nil
}

// UserByUsername looks up an account by login name (case-insensitive).
func (s *Store) UserByUsername(username string) (*User, error) {
	u, err := scanUser(s.db.QueryRow(userSelect+" WHERE lower(username) = lower(?)", strings.TrimSpace(username)))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return u, nil
}

// UserByID looks up an account by id.
func (s *Store) UserByID(id int64) (*User, error) {
	u, err := scanUser(s.db.QueryRow(userSelect+" WHERE id = ?", id))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return u, nil
}

// Users lists all accounts.
func (s *Store) Users() ([]User, error) {
	rows, err := s.db.Query(userSelect + " ORDER BY role, username")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *u)
	}
	return out, rows.Err()
}

// CountUsers returns how many accounts exist.
func (s *Store) CountUsers() (int, error) {
	var n int
	return n, s.db.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&n)
}

// CountActiveAdmins returns how many enabled admin accounts exist.
func (s *Store) CountActiveAdmins() (int, error) {
	var n int
	return n, s.db.QueryRow(`SELECT COUNT(*) FROM users WHERE role = 'admin' AND disabled = 0`).Scan(&n)
}

// CreateUser inserts an account.
func (s *Store) CreateUser(u *User) (int64, error) {
	codes, _ := json.Marshal(u.RecoveryCodes)
	gen := 0
	if u.PasswordGen {
		gen = 1
	}
	res, err := s.db.Exec(`INSERT INTO users
		(username, display_name, role, password_hash, totp_secret, mfa_enabled,
		 recovery_codes, token_version, disabled, password_gen, created_at, updated_at)
		VALUES (?,?,?,?,?,?,?,1,?,?,?,?)`,
		strings.TrimSpace(u.Username), u.DisplayName, u.Role, u.PasswordHash,
		u.TOTPSecret, boolInt(u.MFAEnabled), string(codes), boolInt(u.Disabled), gen,
		now(), now())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// UpdateUser saves role, name, enabled flag, password hash and token version.
func (s *Store) UpdateUser(u *User) error {
	codes, _ := json.Marshal(u.RecoveryCodes)
	_, err := s.db.Exec(`UPDATE users SET display_name = ?, role = ?, password_hash = ?,
		totp_secret = ?, mfa_enabled = ?, recovery_codes = ?, disabled = ?, password_gen = ?,
		token_version = ?, updated_at = ? WHERE id = ?`,
		u.DisplayName, u.Role, u.PasswordHash, u.TOTPSecret, boolInt(u.MFAEnabled),
		string(codes), boolInt(u.Disabled), boolInt(u.PasswordGen), u.TokenVersion, now(), u.ID)
	return err
}

// SetPassword changes the password and revokes existing sessions.
func (s *Store) SetPassword(id int64, hash string, generated bool) error {
	_, err := s.db.Exec(`UPDATE users SET password_hash = ?, password_gen = ?,
		token_version = token_version + 1, updated_at = ? WHERE id = ?`,
		hash, boolInt(generated), now(), id)
	return err
}

// SetUserMFA stores the TOTP secret, flag and hashed recovery codes.
func (s *Store) SetUserMFA(id int64, secret string, enabled bool, hashedCodes []string) error {
	codes, _ := json.Marshal(hashedCodes)
	_, err := s.db.Exec(`UPDATE users SET totp_secret = ?, mfa_enabled = ?, recovery_codes = ?,
		token_version = token_version + 1, updated_at = ? WHERE id = ?`,
		secret, boolInt(enabled), string(codes), now(), id)
	return err
}

// RevokeSessions invalidates every issued JWT of a user.
func (s *Store) RevokeSessions(id int64) error {
	_, err := s.db.Exec(`UPDATE users SET token_version = token_version + 1, updated_at = ? WHERE id = ?`,
		now(), id)
	return err
}

// TouchLogin records a successful login.
func (s *Store) TouchLogin(id int64) error {
	_, err := s.db.Exec(`UPDATE users SET last_login_at = ? WHERE id = ?`, now(), id)
	return err
}

// DeleteUser removes an account.
func (s *Store) DeleteUser(id int64) error {
	_, err := s.db.Exec(`DELETE FROM users WHERE id = ?`, id)
	return err
}

// ---------------------------------------------------------------- settings

// SettingLedgersDir is the key holding the configured monthly-ledger folder.
const SettingLedgersDir = "ledgers_dir"

// IP allowlist settings.
const (
	SettingIPAllowlist   = "ip_allowlist"         // newline/comma separated IPs and CIDRs
	SettingIPAllowlistOn = "ip_allowlist_enabled" // "1" = enforced
)

// Setting reads a key from the settings table ("" when absent).
func (s *Store) Setting(key string) (string, error) {
	var v string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return v, err
}

// SetSetting writes a key/value pair.
func (s *Store) SetSetting(key, value string) error {
	_, err := s.db.Exec(`INSERT INTO settings (key, value) VALUES (?,?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

// DeleteSetting removes a key.
func (s *Store) DeleteSetting(key string) error {
	_, err := s.db.Exec(`DELETE FROM settings WHERE key = ?`, key)
	return err
}

// ---------------------------------------------------------------- audit log

// AuditEntry is one security-relevant event.
type AuditEntry struct {
	ID     int64  `json:"id"`
	At     string `json:"at"`
	Actor  string `json:"actor"`
	Role   string `json:"role"`
	Action string `json:"action"`
	Target string `json:"target"`
	Detail string `json:"detail"`
	IP     string `json:"ip"`
	Status string `json:"status"`
}

// Audit appends an event.
func (s *Store) Audit(e AuditEntry) {
	if e.At == "" {
		e.At = time.Now().Format(time.RFC3339)
	}
	_, _ = s.db.Exec(`INSERT INTO audit_log (at, actor, role, action, target, detail, ip, status)
		VALUES (?,?,?,?,?,?,?,?)`, e.At, e.Actor, e.Role, e.Action, e.Target, e.Detail, e.IP, e.Status)
}

// AuditLog returns the newest events first.
func (s *Store) AuditLog(limit int) ([]AuditEntry, error) {
	if limit <= 0 {
		limit = 200
	}
	rows, err := s.db.Query(`SELECT id, at, COALESCE(actor,''), COALESCE(role,''),
		COALESCE(action,''), COALESCE(target,''), COALESCE(detail,''), COALESCE(ip,''),
		COALESCE(status,'') FROM audit_log ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AuditEntry
	for rows.Next() {
		var e AuditEntry
		if err := rows.Scan(&e.ID, &e.At, &e.Actor, &e.Role, &e.Action, &e.Target,
			&e.Detail, &e.IP, &e.Status); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
