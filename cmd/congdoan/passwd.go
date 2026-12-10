package main

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"congdoan/internal/auth"
	"congdoan/internal/store"
)

// runPasswd is the local rescue path for forgotten passwords: it works without
// the web UI and without knowing the old password, but requires access to the
// database file (i.e. the machine that runs the app).
func runPasswd(args []string) {
	fs, dataDir, dbPath, _ := cliFlags("passwd")
	user := fs.String("user", "admin", "tên đăng nhập cần đặt lại")
	newPass := fs.String("password", "", "mật khẩu mới (bỏ trống + -random để sinh tự động)")
	random := fs.Bool("random", false, "sinh mật khẩu mạnh ngẫu nhiên")
	disableMFA := fs.Bool("disable-mfa", false, "tắt MFA và xoá mã dự phòng")
	enable := fs.Bool("enable", false, "mở khoá tài khoản")
	disable := fs.Bool("disable", false, "khoá tài khoản")
	list := fs.Bool("list", false, "chỉ liệt kê tài khoản")
	role := fs.String("role", "", "đổi vai trò (admin|accountant|viewer)")
	fs.Parse(args)

	st, err := openStore(*dataDir, *dbPath)
	if err != nil {
		fatal("mở CSDL", err)
	}
	defer st.Close()

	if *list {
		users, err := st.Users()
		if err != nil {
			fatal("đọc danh sách người dùng", err)
		}
		fmt.Printf("%-4s %-16s %-12s %-10s %-6s %-8s %s\n",
			"ID", "TÊN ĐĂNG NHẬP", "VAI TRÒ", "MFA", "KHOÁ", "MẬT KHẨU", "ĐĂNG NHẬP CUỐI")
		for _, u := range users {
			mfa, lock, pw := "tắt", "", ""
			if u.MFAEnabled {
				mfa = "bật"
			}
			if u.Disabled {
				lock = "đã khoá"
			}
			if u.PasswordGen {
				pw = "tạm"
			}
			fmt.Printf("%-4d %-16s %-12s %-10s %-6s %-8s %s\n",
				u.ID, u.Username, auth.RoleLabel(u.Role), mfa, lock, pw, u.LastLoginAt)
		}
		return
	}

	u, err := st.UserByUsername(*user)
	if err != nil {
		fatal("tìm người dùng", err)
	}
	if u == nil {
		fatal(fmt.Sprintf("không có tài khoản %q — dùng -user <tên> hoặc -list", *user), nil)
	}

	changed := false
	password := *newPass
	generated := false
	if password == "" {
		password = "Cd-" + auth.RandomHex(4) + "-" + auth.RandomHex(4)
		generated = true
	}
	_ = random
	hash, err := auth.HashPassword(password)
	if err != nil {
		fatal("mật khẩu không hợp lệ", err)
	}
	if err := st.SetPassword(u.ID, hash, false); err != nil {
		fatal("đặt mật khẩu", err)
	}
	changed = true

	if *disableMFA {
		if err := st.SetUserMFA(u.ID, "", false, nil); err != nil {
			fatal("tắt MFA", err)
		}
	}
	if *enable || *disable {
		u.Disabled = *disable
		if err := st.UpdateUser(u); err != nil {
			fatal("cập nhật trạng thái", err)
		}
	}
	if *role != "" {
		if !auth.ValidRole(*role) {
			fatal("vai trò không hợp lệ: "+*role, nil)
		}
		u.Role = *role
		u.TokenVersion++
		if err := st.UpdateUser(u); err != nil {
			fatal("đổi vai trò", err)
		}
	}

	st.Audit(store.AuditEntry{Actor: "cli", Role: "admin", Action: "user.password_reset",
		Target: u.Username, Detail: "đặt lại mật khẩu bằng dòng lệnh", IP: "local", Status: "ok"})

	if changed {
		fmt.Printf("Đã đặt lại mật khẩu cho %q.\n", u.Username)
		if generated {
			path := filepath.Join(absPath(orDefault(*dataDir, defaultDataDir())), "admin-password.txt")
			body := fmt.Sprintf(`CongDoan-CFC - mật khẩu đặt lại bằng dòng lệnh
================================================
Tên đăng nhập : %s
Mật khẩu      : %s
Thời điểm     : %s

Hãy đăng nhập và ĐỔI MẬT KHẨU ngay, sau đó xoá tệp này.
`, u.Username, password, time.Now().Format("2006-01-02 15:04:05"))
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				fmt.Fprintf(os.Stderr, "không ghi được %s: %v\n", path, err)
			} else {
				fmt.Printf("Mật khẩu tạm: %s\n", password)
				fmt.Printf("Đã ghi vào:    %s\n", path)
			}
		}
	}
	if *disableMFA {
		fmt.Println("Đã tắt MFA và xoá mã dự phòng.")
	}
	if *enable {
		fmt.Println("Đã mở khoá tài khoản.")
	}
	if *disable {
		fmt.Println("Đã khoá tài khoản.")
	}
	if *role != "" {
		fmt.Printf("Vai trò mới: %s\n", auth.RoleLabel(*role))
	}
	fmt.Println("Mọi phiên đăng nhập cũ đã bị thu hồi.")
}

func orDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}
