package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"congdoan/internal/auth"
	"congdoan/internal/store"
)

// bootstrapAdmin creates the first administrator account when the database has
// no users yet. It returns the generated password (empty when the account
// already existed or a password was supplied).
func bootstrapAdmin(st *store.Store, dataDir, supplied string) (string, error) {
	n, err := st.CountUsers()
	if err != nil {
		return "", err
	}
	if n > 0 {
		return "", nil
	}
	password := strings.TrimSpace(supplied)
	generated := false
	if password == "" {
		password = "Cd-" + auth.RandomHex(4) + "-" + auth.RandomHex(4)
		generated = true
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return "", err
	}
	admin := &store.User{
		Username:     "admin",
		DisplayName:  "Quản trị viên",
		Role:         auth.RoleAdmin,
		PasswordHash: hash,
		PasswordGen:  generated,
	}
	if _, err := st.CreateUser(admin); err != nil {
		return "", err
	}
	if err := st.SetSetting("bootstrap_notice", time.Now().Format(time.RFC3339)); err != nil {
		log.Printf("bootstrap: %v", err)
	}
	st.Audit(store.AuditEntry{Actor: "system", Role: auth.RoleAdmin, Action: "user.bootstrap",
		Target: "admin", Detail: "tạo quản trị viên đầu tiên", Status: "ok"})

	if generated {
		path := filepath.Join(dataDir, "admin-password.txt")
		body := fmt.Sprintf(`CongDoan-CFC - mật khẩu quản trị khởi tạo
=========================================
Tên đăng nhập : admin
Mật khẩu      : %s
Tạo lúc        : %s

Hãy đăng nhập và ĐỔI MẬT KHẨU ngay, sau đó xoá tệp này.
Ứng dụng sẽ yêu cầu đổi mật khẩu ở lần đăng nhập đầu tiên.
`, password, time.Now().Format("2006-01-02 15:04:05"))
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			return password, fmt.Errorf("không ghi được %s: %w", path, err)
		}
		log.Printf("đã tạo tài khoản admin, mật khẩu tạm ghi tại %s", path)
		return password, nil
	}
	log.Printf("đã tạo tài khoản admin với mật khẩu bạn cung cấp")
	return "", nil
}
