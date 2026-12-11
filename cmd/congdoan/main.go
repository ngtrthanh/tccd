// Command congdoan is the trade-union receipts/expenditure manager: it imports
// the monthly .xlsx ledgers into SQLite and serves a local web UI/API.
//
// Desktop usage (no console window): double-click CongDoan-CFC.exe
// → the browser opens http://127.0.0.1:8080 automatically.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	// embed the timezone database: works in scratch/distroless images
	_ "time/tzdata"

	"congdoan/internal/importer"
	"congdoan/internal/store"
	"congdoan/internal/web"
)

const version = "1.2.0"

func main() {
	// If the build was started from a shell, drop the console window: the app
	// is meant to run in the browser, like a normal desktop program.
	detachConsole()

	if len(os.Args) < 2 {
		runApp(nil)
		return
	}
	switch os.Args[1] {
	case "app", "desktop", "open":
		runApp(os.Args[2:])
	case "serve":
		runApp(os.Args[2:])
	case "import", "scan", "backfill":
		runImport(os.Args[2:])
	case "report":
		runReport(os.Args[2:])
	case "doctor":
		runDoctor(os.Args[2:])
	case "ledger", "ledgers":
		runLedger(os.Args[2:])
	case "allowlist", "whitelist", "acl":
		runAllowlist(os.Args[2:])
	case "passwd", "password", "reset-password":
		runPasswd(os.Args[2:])
	case "healthcheck", "health":
		runHealthcheck(os.Args[2:])
	case "version", "-v", "--version":
		fmt.Println("congdoan", version)
	case "help", "-h", "--help":
		usage()
	default:
		// unknown flag: assume desktop launch with flags, e.g. `-port 9000`
		if strings.HasPrefix(os.Args[1], "-") {
			runApp(os.Args[1:])
			return
		}
		fmt.Fprintf(os.Stderr, "lệnh không hợp lệ: %q\n\n", os.Args[1])
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Fprintf(os.Stderr, `CongDoan-CFC %s — quản lý thu chi & báo cáo tài chính công đoàn

Khởi động ứng dụng (mở trình duyệt, không cần cửa sổ cmd):
  CongDoan-CFC.exe                       (nhấp đôi là chạy)
  CongDoan-CFC.exe -port 8080 -no-browser
  CongDoan-CFC.exe -data "D:\CongDoan" -ledgers "\\server\share\so-thang"

Lệnh dòng lệnh:
  congdoan import  [-ledgers <thư mục>] [-since YYYY-MM] [-only-missing] [-save]
  congdoan ledger  [-set <thư mục>]          # đặt & lưu thư mục sổ tháng
  congdoan allowlist -show | -add <ip|cidr> | -remove <ip|cidr> | -set "<ds>" | -enable | -disable
  congdoan passwd  -user admin [-password <pw> | -random] [-disable-mfa] [-enable] [-list]
  congdoan healthcheck [-port 8080 | -url <url>]     # dùng cho Docker HEALTHCHECK
  congdoan report  [-year 2026] [-out report.json] [-no-ledger]
  congdoan doctor
  congdoan version

Cờ chung:
  -data     thư mục dữ liệu (mặc định: <thư mục exe>\data) — chứa congdoan.db, congdoan.log
  -db       tệp SQLite cụ thể (mặc định: <data>\congdoan.db)
  -ledgers  thư mục chứa các tệp sổ tháng .xlsx (mặc định: tự dò quanh exe)
`, version)
}

// fatal logs the error and, in the windowless build, shows a native dialog
// before exiting (there is no console to print to).
func fatal(msg string, err error) {
	if err != nil {
		log.Printf("%s: %v", msg, err)
		msg = msg + ":\n" + err.Error()
	}
	if desktopBuild {
		showError("CongDoan-CFC", msg)
	} else {
		fmt.Fprintln(os.Stderr, "LỖI:", msg)
	}
	os.Exit(1)
}

// appFlags are shared by the desktop/serve modes.
type appFlags struct {
	port       int
	bind       string
	dataDir    string
	dbPath     string
	ledgers    string
	noBrowser  bool
	noAuth     bool
	requireMFA bool
	adminPass  string
}

func (a *appFlags) register(fs *flag.FlagSet) {
	fs.IntVar(&a.port, "port", 8080, "cổng HTTP cục bộ (mặc định 8080)")
	fs.StringVar(&a.bind, "bind", "127.0.0.1", "địa chỉ lắng nghe: 127.0.0.1 (mặc định) hoặc 0.0.0.0 để mở trong LAN")
	fs.StringVar(&a.dataDir, "data", "", "thư mục dữ liệu (mặc định <exe>\\data)")
	fs.StringVar(&a.dbPath, "db", "", "tệp SQLite (mặc định <data>\\congdoan.db)")
	fs.StringVar(&a.ledgers, "ledgers", "", "thư mục sổ tháng .xlsx (mặc định tự dò)")
	fs.BoolVar(&a.noBrowser, "no-browser", false, "không tự mở trình duyệt")
	fs.BoolVar(&a.noAuth, "no-auth", false, "TẮT xác thực (chỉ dùng trên máy tin cậy, không khuyến khích)")
	fs.BoolVar(&a.requireMFA, "require-mfa", false, "bắt buộc mọi tài khoản thiết lập MFA")
	fs.StringVar(&a.adminPass, "admin-pass", "", "mật khẩu cho tài khoản admin tạo ở lần chạy đầu")
}

func (a *appFlags) resolvePaths() {
	if a.dataDir == "" {
		a.dataDir = defaultDataDir()
	}
	a.dataDir = absPath(a.dataDir)
	if a.dbPath == "" {
		a.dbPath = filepath.Join(a.dataDir, "congdoan.db")
	}
	a.dbPath = absPath(a.dbPath)
}

// resolveLedgers picks the scanned folder: flag > stored setting > auto-detect.
func (a *appFlags) resolveLedgers(st *store.Store) {
	if a.ledgers != "" {
		a.ledgers = absPath(a.ledgers)
		return
	}
	if saved, err := st.Setting(store.SettingLedgersDir); err == nil && saved != "" {
		if info, statErr := os.Stat(saved); statErr == nil && info.IsDir() {
			a.ledgers = saved
			return
		}
		log.Printf("thư mục sổ tháng đã lưu không truy cập được: %s — tự dò lại", saved)
	}
	a.ledgers = defaultLedgerDir()
}

// alreadyRunning opens the browser on a live instance and returns true.
func alreadyRunning(port int, dataDir string) bool {
	candidates := []int{port}
	if last := readPortFile(dataDir); last != 0 && last != port {
		candidates = append(candidates, last)
	}
	for _, p := range candidates {
		if probeInstance(p) {
			url := fmt.Sprintf("http://127.0.0.1:%d/", p)
			log.Printf("đã có phiên bản đang chạy tại %s", url)
			openBrowser(url)
			return true
		}
	}
	return false
}

// firstRunImport loads the monthly ledgers automatically when the database is
// still empty, so a freshly copied .exe is usable on the first double-click.
func firstRunImport(st *store.Store, ledgers string) {
	periods, err := st.Periods(0)
	if err != nil || len(periods) > 0 {
		return
	}
	if !hasLedgers(ledgers) {
		log.Printf("chưa có dữ liệu và không tìm thấy sổ tháng trong %s", ledgers)
		return
	}
	log.Printf("lần chạy đầu: nhập sổ tháng từ %s", ledgers)
	im := &importer.Importer{Store: st}
	results, err := im.ScanDir(ledgers)
	if err != nil {
		log.Printf("nhập sổ tháng: %v", err)
		return
	}
	ok, failed := 0, 0
	for _, r := range results {
		if r.Status == "ok" {
			ok++
		}
		if r.Status == "error" {
			failed++
			log.Printf("  %s: %s", r.File, r.Message)
		}
	}
	log.Printf("đã nhập %d/%d tệp (%d lỗi)", ok, len(results), failed)
}

func runApp(args []string) {
	fs := flag.NewFlagSet("app", flag.ContinueOnError)
	var opts appFlags
	opts.register(fs)
	if err := fs.Parse(args); err != nil {
		return
	}
	opts.resolvePaths()

	if alreadyRunning(opts.port, opts.dataDir) {
		return // reuse the running instance, no second server / second window
	}

	logFile, err := setupLog(opts.dataDir)
	if err != nil {
		fatal("Không tạo được tệp nhật ký trong "+opts.dataDir, err)
	}
	defer logFile.Close()

	log.Printf("=== CongDoan-CFC %s khởi động (desktop=%v) ===", version, desktopBuild)

	st, err := store.Open(opts.dbPath)
	if err != nil {
		fatal("Không mở được cơ sở dữ liệu "+opts.dbPath, err)
	}
	defer st.Close()

	opts.resolveLedgers(st)
	firstRunImport(st, opts.ledgers)

	srv, err := web.New(st, opts.ledgers)
	if err != nil {
		fatal("Không khởi tạo được giao diện", err)
	}
	srv.ConfigureAuth(func(cfg *web.AuthConfig) {
		cfg.NoAuth = opts.noAuth
		cfg.RequireMFA = opts.requireMFA
	})
	if _, err := bootstrapAdmin(st, opts.dataDir, opts.adminPass); err != nil {
		log.Printf("bootstrap admin: %v", err)
	}
	if opts.noAuth {
		log.Printf("CẢNH BÁO: xác thực đang bị tắt (-no-auth)")
	}
	ln, port, err := listenOn(opts.bind, opts.port)
	if err != nil {
		fatal("Không mở được cổng HTTP", err)
	}
	writePortFile(opts.dataDir, port)

	srv.SetRuntime(web.Runtime{
		Version: version,
		Port:    port,
		Desktop: desktopBuild,
		DataDir: opts.dataDir,
		DBPath:  opts.dbPath,
	})
	srv.SetBind(net.JoinHostPort(opts.bind, strconv.Itoa(port)))
	if !listenHostIsLocal(opts.bind) {
		log.Printf("CẢNH BÁO: đang mở ra mạng (%s) — hãy đặt danh sách IP được phép trong Cài đặt", opts.bind)
	}
	if err := srv.ReloadIPAllowlist(); err != nil {
		log.Printf("nạp danh sách IP: %v", err)
	}

	httpSrv := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      120 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	srv.SetQuit(func() {
		go func() {
			time.Sleep(300 * time.Millisecond) // let the page render
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = httpSrv.Shutdown(ctx)
		}()
	})

	// Graceful stop on Ctrl+C / SIGTERM (systemd, docker stop, Task Manager).
	stopCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-stopCtx.Done()
		log.Printf("nhận tín hiệu dừng — đang tắt an toàn…")
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(ctx)
	}()

	url := fmt.Sprintf("http://127.0.0.1:%d/", port)
	log.Printf("web: %s", url)
	log.Printf("db: %s | sổ tháng: %s", opts.dbPath, opts.ledgers)

	if !opts.noBrowser {
		openBrowser(url)
	}

	if err := httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		fatal("Máy chủ HTTP dừng bất thường", err)
	}
	clearPortFile(opts.dataDir)
	log.Printf("đã dừng ứng dụng")
}

// ---------------------------------------------------------------- CLI modes

func cliFlags(name string) (*flag.FlagSet, *string, *string, *string) {
	fs := flag.NewFlagSet(name, flag.ExitOnError)
	dataDir := fs.String("data", "", "thư mục dữ liệu (mặc định <exe>\\data)")
	dbPath := fs.String("db", "", "tệp SQLite (mặc định <data>\\congdoan.db)")
	ledgers := fs.String("ledgers", "", "thư mục sổ tháng .xlsx (mặc định tự dò)")
	return fs, dataDir, dbPath, ledgers
}

func openStore(dataDir, dbPath string) (*store.Store, error) {
	if dataDir == "" {
		dataDir = defaultDataDir()
	}
	if dbPath == "" {
		dbPath = filepath.Join(absPath(dataDir), "congdoan.db")
	}
	return store.Open(absPath(dbPath))
}

func runImport(args []string) {
	fs, dataDir, dbPath, ledgers := cliFlags("import")
	since := fs.String("since", "", "chỉ nhập các kỳ từ mốc này (YYYY-MM)")
	onlyMissing := fs.Bool("only-missing", false, "bỏ qua các kỳ đã có trong CSDL")
	save := fs.Bool("save", false, "lưu thư mục -ledgers vào CSDL để dùng cho các lần sau")
	fs.Parse(args)

	st, err := openStore(*dataDir, *dbPath)
	if err != nil {
		fatal("mở CSDL", err)
	}
	defer st.Close()

	dir := *ledgers
	if dir == "" {
		if saved, err := st.Setting(store.SettingLedgersDir); err == nil && saved != "" {
			dir = saved
		}
	}
	if dir == "" {
		dir = defaultLedgerDir()
	}
	dir = absPath(dir)
	if *save {
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			if err := st.SetSetting(store.SettingLedgersDir, dir); err != nil {
				fmt.Fprintf(os.Stderr, "không lưu được thư mục: %v\n", err)
			} else {
				fmt.Printf("Đã lưu thư mục sổ tháng: %s\n", dir)
			}
		}
	}
	im := &importer.Importer{Store: st, Opts: importer.Options{OnlyMissing: *onlyMissing, Since: *since}}
	results, err := im.ScanDir(dir)
	if err != nil {
		fatal("quét thư mục "+dir, err)
	}
	if len(results) == 0 {
		fmt.Printf("Không tìm thấy tệp .xlsx dạng YYYY-Mon.xlsx trong %s\n", dir)
		return
	}
	fmt.Printf("%-18s %-9s %-9s %6s %6s %6s  %s\n", "TỆP", "KỲ", "TRẠNG THÁI", "DÒNG", "SỔ QUỸ", "TK", "GHI CHÚ")
	var okCount, skipped, failed int
	for _, r := range results {
		switch r.Status {
		case "ok":
			okCount++
		case "skipped":
			skipped++
		default:
			failed++
		}
		fmt.Printf("%-18s %-9s %-9s %6d %6d %6d  %s\n", r.File, r.Period, r.Status,
			r.TxCount, r.Lines, r.Deposits, r.Message)
	}
	fmt.Printf("\nTổng: %d tệp · đã nhập %d · bỏ qua %d · lỗi %d · CSDL %s\n",
		len(results), okCount, skipped, failed, st.Path)
	if failed > 0 {
		os.Exit(1)
	}
}

func runReport(args []string) {
	fs, dataDir, dbPath, _ := cliFlags("report")
	year := fs.Int("year", 0, "năm báo cáo (mặc định: năm mới nhất)")
	out := fs.String("out", "", "tệp JSON đầu ra (mặc định: stdout)")
	noLedger := fs.Bool("no-ledger", false, "không kèm sổ chi tiết từng dòng")
	fs.Parse(args)

	st, err := openStore(*dataDir, *dbPath)
	if err != nil {
		fatal("mở CSDL", err)
	}
	defer st.Close()

	y := *year
	if y == 0 {
		years, err := st.Years()
		if err != nil || len(years) == 0 {
			fatal("CSDL chưa có dữ liệu — chạy 'congdoan import' trước", err)
		}
		y = years[0]
	}
	rep, err := web.BuildReport(st, y, !*noLedger)
	if err != nil {
		fatal("tạo báo cáo", err)
	}
	data, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		fatal("mã hoá JSON", err)
	}
	if *out == "" {
		os.Stdout.Write(data)
		os.Stdout.Write([]byte("\n"))
		return
	}
	if err := os.WriteFile(*out, append(data, '\n'), 0o644); err != nil {
		fatal("ghi "+*out, err)
	}
	fmt.Printf("Đã ghi %s (%d bytes)\n", absPath(*out), len(data))
}

func runDoctor(args []string) {
	fs, dataDir, dbPath, _ := cliFlags("doctor")
	fs.Parse(args)

	st, err := openStore(*dataDir, *dbPath)
	if err != nil {
		fatal("mở CSDL", err)
	}
	defer st.Close()

	years, _ := st.Years()
	periods, _ := st.Periods(0)
	fmt.Printf("CSDL: %s\n", st.Path)
	fmt.Printf("Năm: %v\n", years)
	fmt.Printf("Số kỳ: %d\n", len(periods))
	for _, p := range periods {
		fmt.Printf("  %s  tệp=%-16s dòng=%4d  thu=%15s  chi=%15s  dư=%15s\n",
			p.Period, p.SourceFile, p.TxCount,
			fmtMoney(p.RevenueTotal), fmtMoney(p.ExpenditureTotal), fmtMoney(p.ClosingBalance))
	}
	bad := 0
	for _, y := range years {
		rec, err := st.Reconciliation(y)
		if err != nil {
			fatal(fmt.Sprintf("đối chiếu %d", y), err)
		}
		for _, r := range rec {
			if r.Diff != 0 {
				bad++
				fmt.Printf("  LỆCH %s %-14s chi tiết=%s sổ=%s chênh=%s\n",
					r.Period, r.Section, fmtMoney(r.Detail), fmtMoney(r.Book), fmtMoney(r.Diff))
			}
		}
	}
	if bad == 0 {
		fmt.Println("Đối chiếu: khớp toàn bộ.")
	} else {
		fmt.Printf("Đối chiếu: %d cặp lệch.\n", bad)
	}
}

// runAllowlist shows or edits the IP allowlist (rescue path when the UI is
// unreachable from the current machine).
func runAllowlist(args []string) {
	fs, dataDir, dbPath, _ := cliFlags("allowlist")
	add := fs.String("add", "", "thêm IP/dải CIDR")
	remove := fs.String("remove", "", "xoá IP/dải CIDR")
	set := fs.String("set", "", "thay toàn bộ danh sách bằng chuỗi này")
	enable := fs.Bool("enable", false, "bật kiểm tra IP")
	disable := fs.Bool("disable", false, "tắt kiểm tra IP")
	show := fs.Bool("show", true, "hiện cấu hình hiện tại")
	fs.Parse(args)

	st, err := openStore(*dataDir, *dbPath)
	if err != nil {
		fatal("mở CSDL", err)
	}
	defer st.Close()

	raw, _ := st.Setting(store.SettingIPAllowlist)
	on, _ := st.Setting(store.SettingIPAllowlistOn)
	changed := false

	if *set != "" {
		raw = *set
		changed = true
	}
	if *add != "" {
		if raw != "" {
			raw += "\n"
		}
		raw += *add
		changed = true
	}
	if *remove != "" {
		rules, _ := web.ParseIPRules(raw)
		drop, _ := web.ParseIPRules(*remove)
		keep := make([]string, 0, len(rules))
		for _, r := range rules {
			matched := false
			for _, d := range drop {
				if r.String() == d.String() {
					matched = true
				}
			}
			if !matched {
				keep = append(keep, r.String())
			}
		}
		raw = strings.Join(keep, "\n")
		changed = true
	}
	if *enable {
		on = "1"
		changed = true
	}
	if *disable {
		on = "0"
		changed = true
	}

	if changed {
		rules, invalid := web.ParseIPRules(raw)
		if len(invalid) > 0 {
			fmt.Fprintf(os.Stderr, "Mục không hợp lệ: %s\n", strings.Join(invalid, ", "))
			os.Exit(1)
		}
		lines := make([]string, 0, len(rules))
		for _, r := range rules {
			lines = append(lines, r.String())
		}
		raw = strings.Join(lines, "\n")
		if err := st.SetSetting(store.SettingIPAllowlist, raw); err != nil {
			fatal("lưu danh sách", err)
		}
		if err := st.SetSetting(store.SettingIPAllowlistOn, on); err != nil {
			fatal("lưu trạng thái", err)
		}
		fmt.Println("Đã cập nhật danh sách IP được phép.")
		if on == "1" {
			fmt.Println("Lưu ý: máy cục bộ (127.0.0.1 / ::1) luôn được phép.")
		}
	}
	if *show {
		rules, invalid := web.ParseIPRules(raw)
		state := "TẮT (mọi IP đều truy cập được)"
		if on == "1" {
			state = "BẬT"
		}
		fmt.Printf("Kiểm tra IP: %s\n", state)
		fmt.Printf("Số mục: %d\n", len(rules))
		for _, r := range web.SortedRules(rules) {
			fmt.Printf("  %s\n", r)
		}
		if len(invalid) > 0 {
			fmt.Printf("  (không hợp lệ: %s)\n", strings.Join(invalid, ", "))
		}
	}
}

func fmtMoney(v int64) string {
	neg := v < 0
	if neg {
		v = -v
	}
	s := fmt.Sprintf("%d", v)
	var parts []string
	for len(s) > 3 {
		parts = append([]string{s[len(s)-3:]}, parts...)
		s = s[:len(s)-3]
	}
	parts = append([]string{s}, parts...)
	out := strings.Join(parts, ".")
	if neg {
		out = "-" + out
	}
	return out
}

// runLedger shows or stores the folder scanned for monthly ledgers.
func runLedger(args []string) {
	fs, dataDir, dbPath, _ := cliFlags("ledger")
	set := fs.String("set", "", "đặt và lưu thư mục sổ tháng")
	show := fs.Bool("show", true, "hiện thư mục đang dùng")
	fs.Parse(args)

	st, err := openStore(*dataDir, *dbPath)
	if err != nil {
		fatal("mở CSDL", err)
	}
	defer st.Close()

	if *set != "" {
		dir := absPath(*set)
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			fatal("thư mục không tồn tại: "+dir, err)
		}
		if err := st.SetSetting(store.SettingLedgersDir, dir); err != nil {
			fatal("lưu thư mục", err)
		}
		fmt.Printf("Đã lưu thư mục sổ tháng: %s\n", dir)
	}
	if *show {
		saved, _ := st.Setting(store.SettingLedgersDir)
		if saved == "" {
			fmt.Println("Thư mục sổ tháng: (chưa đặt — dùng tự dò quanh exe)")
			return
		}
		files, _ := filepath.Glob(filepath.Join(saved, "*.xlsx"))
		xls, _ := filepath.Glob(filepath.Join(saved, "*.xls"))
		fmt.Printf("Thư mục sổ tháng: %s\n", saved)
		fmt.Printf("  tệp .xlsx: %d · tệp .xls (không hỗ trợ): %d\n", len(files), len(xls))
	}
}
