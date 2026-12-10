package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	appID   = "congdoan"
	appName = "CongDoan-CFC"
)

// exeDir returns the folder that holds the executable. During development
// (`go run`, `go build` into the temp dir) it falls back to the working
// directory so the app behaves like a normal project.
func exeDir() string {
	ex, err := os.Executable()
	if err != nil {
		return "."
	}
	dir := filepath.Dir(ex)
	if isTempPath(dir) {
		wd, err := os.Getwd()
		if err == nil {
			return wd
		}
		return "."
	}
	return dir
}

func isTempPath(p string) bool {
	lp := strings.ToLower(filepath.Clean(p))
	if strings.Contains(lp, "go-build") {
		return true
	}
	tmp := strings.ToLower(filepath.Clean(os.TempDir()))
	return strings.HasPrefix(lp, tmp)
}

// defaultDataDir is the writable folder that stores the database and the log.
// CONGDOAN_DATA overrides it (used by the container image: /data).
func defaultDataDir() string {
	if v := strings.TrimSpace(os.Getenv("CONGDOAN_DATA")); v != "" {
		return absPath(v)
	}
	return filepath.Join(exeDir(), "data")
}

// defaultDBPath keeps the SQLite file beside the executable, like a portable app.
func defaultDBPath() string { return filepath.Join(defaultDataDir(), "congdoan.db") }

// defaultLedgerDir looks for the monthly .xlsx workbooks near the executable:
// the exe folder itself, its parent (usual layout: app\CongDoan-CFC.exe next to
// the ledger folder) or the grand-parent, and finally $CONGDOAN_LEDGERS.
func defaultLedgerDir() string {
	base := exeDir()
	candidates := []string{
		base,
		filepath.Join(base, ".."),
		filepath.Join(base, "..", ".."),
		filepath.Join(base, "ledgers"),
		filepath.Join(base, "..", "ledgers"),
	}
	if v := strings.TrimSpace(os.Getenv("CONGDOAN_LEDGERS")); v != "" {
		candidates = append([]string{v}, candidates...)
		if info, err := os.Stat(absPath(v)); err == nil && info.IsDir() {
			return absPath(v)
		}
	}
	for _, c := range candidates {
		if hasLedgers(c) {
			return absPath(c)
		}
	}
	return absPath(".")
}

func hasLedgers(dir string) bool {
	for _, pattern := range []string{"*20*.xlsx", "*20*.XLSX"} {
		if m, _ := filepath.Glob(filepath.Join(dir, pattern)); len(m) > 0 {
			return true
		}
	}
	return false
}

func absPath(p string) string {
	if a, err := filepath.Abs(p); err == nil {
		return a
	}
	return p
}

// openBrowser opens the default browser on Windows without a console window.
func openBrowser(url string) {
	if runtime.GOOS != "windows" {
		cmd := "xdg-open"
		if runtime.GOOS == "darwin" {
			cmd = "open"
		}
		_ = exec.Command(cmd, url).Start()
		return
	}
	if err := exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start(); err != nil {
		_ = exec.Command("cmd", "/c", "start", "", url).Start()
	}
}

// probeInstance reports whether one of our servers already answers on the port.
func probeInstance(port int) bool {
	client := &http.Client{Timeout: 500 * time.Millisecond}
	resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/api/health", port))
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	var v struct {
		App string `json:"app"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&v); err != nil {
		return false
	}
	return v.App == appID
}

// listenOn binds addr:port. An empty or loopback addr keeps the app local; a
// wildcard/LAN addr exposes it to the network (the IP allowlist then matters).
func listenOn(addr string, start int) (net.Listener, int, error) {
	if start < 1 || start > 65535 {
		start = 8080
	}
	host := strings.TrimSpace(addr)
	if host == "" {
		host = "127.0.0.1"
	}
	var lastErr error
	for i := 0; i < 25 && start+i <= 65535; i++ {
		port := start + i
		ln, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(port)))
		if err == nil {
			return ln, port, nil
		}
		lastErr = err
	}
	return nil, 0, fmt.Errorf("không mở được cổng từ %d trên %s: %w", start, host, lastErr)
}

// listenHostIsLocal reports whether addr only accepts local connections.
func listenHostIsLocal(addr string) bool {
	host := strings.TrimSpace(addr)
	if host == "" {
		return true
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

func portFilePath(dataDir string) string { return filepath.Join(dataDir, ".last-port") }

func readPortFile(dataDir string) int {
	b, err := os.ReadFile(portFilePath(dataDir))
	if err != nil {
		return 0
	}
	p, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || p < 1 || p > 65535 {
		return 0
	}
	return p
}

func writePortFile(dataDir string, port int) {
	_ = os.MkdirAll(dataDir, 0o755)
	_ = os.WriteFile(portFilePath(dataDir), []byte(strconv.Itoa(port)), 0o644)
}

func clearPortFile(dataDir string) { _ = os.Remove(portFilePath(dataDir)) }

// setupLog sends diagnostics to <data>/congdoan.log (and stderr for console builds).
func setupLog(dataDir string) (*os.File, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, err
	}
	path := filepath.Join(dataDir, "congdoan.log")
	if st, err := os.Stat(path); err == nil && st.Size() > 4<<20 {
		_ = os.Rename(path, path+".1")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, err
	}
	if desktopBuild {
		log.SetOutput(f) // no console attached
	} else {
		log.SetOutput(io.MultiWriter(os.Stderr, f))
	}
	log.SetFlags(log.Ldate | log.Ltime)
	return f, nil
}
