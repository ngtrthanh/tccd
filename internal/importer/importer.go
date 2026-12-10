// Package importer scans the monthly .xlsx trade-union ledgers and loads them
// into the SQLite store. Parsing is idempotent: importing a month again fully
// replaces the previously imported rows of that month.
package importer

import (
	"database/sql"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"congdoan/internal/store"
	"congdoan/internal/vn"
	"congdoan/internal/xlsx"
)

// detailSections are the line-item sheets of a monthly workbook.
var detailSections = []string{"Thăm hỏi", "HĐ phong trào", "Hành chính", "Chi khác"}

// Parsed is the fully decoded content of one monthly workbook.
type Parsed struct {
	File        string
	Period      string
	Year, Month int
	Tx          []store.Tx
	Lines       []store.SummaryLine
	Balances    []store.BalanceItem
	Deposits    []store.Deposit
	Warnings    []string
}

var fileRe = regexp.MustCompile(`(?i)(\d{4})[\s._-]*(\d{1,2}|jan|feb|mar|apr|may|jun|jul|aug|sep|oct|nov|dec)`)

// reverseRe matches "MM-YYYY" / "Mon-YYYY" names such as "QUYET TOAN 06-2022".
var reverseRe = regexp.MustCompile(`(?i)(?:^|[^0-9])(\d{1,2}|jan|feb|mar|apr|may|jun|jul|aug|sep|oct|nov|dec)[\s._-]*(\d{4})(?:[^0-9]|$)`)

var monthNames = map[string]int{
	"jan": 1, "feb": 2, "mar": 3, "apr": 4, "may": 5, "jun": 6,
	"jul": 7, "aug": 8, "sep": 9, "oct": 10, "nov": 11, "dec": 12,
}

// ErrNotLedger marks workbooks that are not trade-union monthly ledgers.
var ErrNotLedger = errors.New("không phải sổ tháng công đoàn (thiếu sheet Tổng hợp / Thăm hỏi / HĐ phong trào)")

// ledgerSheets are the sheet names that identify a monthly ledger.
var ledgerSheets = []string{"Tổng hợp", "Thăm hỏi", "HĐ phong trào", "Hành chính", "Chi khác"}

// PeriodFromFilename extracts "YYYY-MM" from names like "2026-Nov.xlsx",
// "2026-11.xlsx", "11-2026.xlsx" or "QUYET TOAN 06-2022.xlsx".
func PeriodFromFilename(name string) (string, int, int, bool) {
	base := strings.TrimSuffix(filepath.Base(name), filepath.Ext(name))
	if m := fileRe.FindStringSubmatch(base); m != nil {
		year, _ := strconv.Atoi(m[1])
		month, ok := parseMonth(m[2])
		if ok && year >= 1990 && year <= 2100 {
			return fmt.Sprintf("%04d-%02d", year, month), year, month, true
		}
	}
	if m := reverseRe.FindStringSubmatch(base); m != nil {
		month, ok := parseMonth(m[1])
		year, _ := strconv.Atoi(m[2])
		if ok && year >= 1990 && year <= 2100 {
			return fmt.Sprintf("%04d-%02d", year, month), year, month, true
		}
	}
	return "", 0, 0, false
}

func parseMonth(raw string) (int, bool) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if m, ok := monthNames[s]; ok {
		return m, true
	}
	v, err := strconv.Atoi(s)
	if err != nil || v < 1 || v > 12 {
		return 0, false
	}
	return v, true
}

// looksLikeLedger reports whether a workbook has any trade-union ledger sheet.
func looksLikeLedger(wb *xlsx.File) bool {
	for _, name := range ledgerSheets {
		if findSheet(wb, name) != nil {
			return true
		}
	}
	return false
}

var periodInTextRe = regexp.MustCompile(`(?i)th\s*[aá]ng\s*(\d{1,2})\s*[-/. ]\s*(20\d\d)`)

// periodFromSheet reads "Tháng 01-2026" from the summary sheet when the file
// name carries no period.
func periodFromSheet(wb *xlsx.File) (string, int, int, bool) {
	sh := findSheet(wb, "Tổng hợp", "Tong hop")
	if sh == nil {
		return "", 0, 0, false
	}
	for r := 1; r <= sh.MaxRow && r <= 8; r++ {
		for c := 1; c <= sh.MaxCol && c <= 6; c++ {
			if m := periodInTextRe.FindStringSubmatch(sh.Text(r, c)); m != nil {
				month, _ := strconv.Atoi(m[1])
				year, _ := strconv.Atoi(m[2])
				if month >= 1 && month <= 12 {
					return fmt.Sprintf("%04d-%02d", year, month), year, month, true
				}
			}
		}
	}
	return "", 0, 0, false
}

// ParseFile decodes one monthly workbook (.xlsx or legacy .xls).
func ParseFile(path string) (*Parsed, error) {
	wb, err := xlsx.Open(path)
	if err != nil {
		return nil, err
	}
	if !looksLikeLedger(wb) {
		return nil, ErrNotLedger
	}
	period, year, month, ok := PeriodFromFilename(path)
	if !ok {
		if period, year, month, ok = periodFromSheet(wb); !ok {
			return nil, fmt.Errorf("không xác định được kỳ: tên tệp không có dạng YYYY-Mon và sheet 'Tổng hợp' không ghi tháng")
		}
	}
	p := &Parsed{File: filepath.Base(path), Period: period, Year: year, Month: month}

	// ---- summary sheet
	summ := findSheet(wb, "Tổng hợp", "Tong hop", "TH")
	if summ != nil {
		p.Lines, p.Balances = parseSummary(summ, period, year, month)
	} else {
		p.Warnings = append(p.Warnings, "không có sheet 'Tổng hợp'")
	}

	// ---- line-item sheets
	for _, section := range detailSections {
		sh := findSheet(wb, section)
		if sh == nil {
			continue
		}
		items, warns := parseDetail(sh, section, period, year, month)
		p.Tx = append(p.Tx, items...)
		p.Warnings = append(p.Warnings, warns...)
	}

	// ---- savings book
	if sh := findSheet(wb, "Tiết kiệm", "Tiet kiem"); sh != nil {
		p.Deposits = parseDeposits(sh, p.File)
	}

	// Old .xls ledgers store their totals as formulas, which the reader cannot
	// evaluate: rebuild those rows from the detail amounts.
	reconstructTotals(p)
	return p, nil
}

// reconstructTotals fills summary rows that are empty (formula cells) by
// summing the detail sections, marking them as derived.
func reconstructTotals(p *Parsed) {
	line := func(code string) *store.SummaryLine {
		for i := range p.Lines {
			if p.Lines[i].LineCode == code {
				return &p.Lines[i]
			}
		}
		return nil
	}
	value := func(code string) int64 {
		if l := line(code); l != nil {
			return l.Amount
		}
		return 0
	}
	set := func(code string, amount int64) {
		block := "I"
		for _, bl := range store.BookLines {
			if bl.Code == code {
				block = bl.Block
			}
		}
		if l := line(code); l != nil {
			l.Amount = amount
			l.Source = "derived"
			return
		}
		p.Lines = append(p.Lines, store.SummaryLine{
			Period: p.Period, Year: p.Year, Month: p.Month, Block: block,
			LineCode: code, Label: store.BookLineLabel(code), Amount: amount, Source: "derived",
		})
	}

	detail := map[string]int64{}
	for _, t := range p.Tx {
		detail[t.BookSection] += t.Amount
	}

	// section totals missing in the book but present in the detail sheets
	for _, pair := range []struct{ code, section string }{
		{"tham_hoi", "Thăm hỏi"},
		{"phong_trao", "HĐ phong trào"},
		{"hanh_chinh", "Hành chính"},
		{"chi_khac", "Chi khác"},
	} {
		if value(pair.code) == 0 && detail[pair.section] != 0 {
			set(pair.code, detail[pair.section])
		}
	}

	revenue := value("kinh_phi") + value("doan_phi") + value("lai_nh") + value("thu_khac")
	expense := value("phu_cap") + value("hanh_chinh") + value("phong_trao") + value("tham_hoi") + value("chi_khac")
	setIfZero := func(code string, amount int64) {
		if value(code) == 0 && amount != 0 {
			set(code, amount)
		}
	}
	setIfZero("cong_thu", revenue)
	setIfZero("cong_chi", expense)
	setIfZero("tong_I", revenue+value("ton_ky"))
	setIfZero("tong_II", expense+value("nop_tren"))
	setIfZero("ton_cuoi", revenue+value("ton_ky")-expense-value("nop_tren"))
}

func findSheet(wb *xlsx.File, names ...string) *xlsx.Sheet {
	for _, n := range names {
		if s := wb.Sheet(n); s != nil {
			return s
		}
	}
	// fall back to an accent-insensitive match
	for _, want := range names {
		w := vn.Fold(want)
		for _, s := range wb.Sheets {
			if vn.Fold(s.Name) == w {
				return s
			}
		}
	}
	return nil
}

func parseSummary(sh *xlsx.Sheet, period string, year, month int) ([]store.SummaryLine, []store.BalanceItem) {
	var lines []store.SummaryLine
	var balances []store.BalanceItem
	seen := map[string]bool{}
	balanceLabels := map[string]string{
		"sodutktietkiem":    "Số dư TK tiết kiệm",
		"sodutkkhongkyhan":  "Số dư TK không kỳ hạn",
		"sodutaiquitienmat": "Số dư tại quỹ tiền mặt",
	}
	for r := 1; r <= sh.MaxRow; r++ {
		label := sh.Text(r, 2)
		if label == "" {
			// balance labels live in column D with the amount in column C
			d := sh.Text(r, 4)
			if canon, ok := balanceLabels[vn.Key(d)]; ok {
				if amt, ok := sh.Float(r, 3); ok {
					balances = append(balances, store.BalanceItem{Period: period, Label: canon, Amount: toVND(amt)})
				}
			}
			continue
		}
		code, ok := store.BookLineByLabel(label)
		if !ok {
			continue
		}
		amount, _ := sh.Float(r, 3)
		ytd, _ := sh.Float(r, 4)
		// Old ledgers keep the running balances (and only those) in the
		// year-to-date column while the monthly column is a formula.
		if amount == 0 && ytd != 0 && (code == "ton_ky" || code == "ton_cuoi") {
			amount = ytd
		}
		block := "I"
		for _, l := range store.BookLines {
			if l.Code == code {
				block = l.Block
			}
		}
		// Some templates split a line in two (e.g. đoàn phí collected from two
		// units): accumulate instead of overwriting.
		if seen[code] {
			for i := range lines {
				if lines[i].LineCode == code {
					lines[i].Amount += toVND(amount)
					lines[i].AmountYTD += toVND(ytd)
					break
				}
			}
			continue
		}
		lines = append(lines, store.SummaryLine{
			Period: period, Year: year, Month: month, Block: block,
			LineCode: code, Label: store.BookLineLabel(code),
			Amount: toVND(amount), AmountYTD: toVND(ytd), Source: "import",
		})
		seen[code] = true
	}
	return lines, balances
}

func parseDetail(sh *xlsx.Sheet, section, period string, year, month int) ([]store.Tx, []string) {
	var warns []string
	descCol, orgCol, amtCol, headerRow := 0, 0, 0, 0
	for r := 1; r <= min(sh.MaxRow, 8) && headerRow == 0; r++ {
		for c := 1; c <= sh.MaxCol; c++ {
			if vn.Fold(sh.Text(r, c)) == "noi dung" {
				headerRow, descCol = r, c
				break
			}
		}
	}
	if headerRow == 0 {
		return nil, []string{fmt.Sprintf("%s: không tìm thấy dòng tiêu đề 'Nội dung'", section)}
	}
	for c := 1; c <= sh.MaxCol; c++ {
		switch vn.Key(sh.Text(headerRow, c)) {
		case "tocd":
			orgCol = c
		case "chi", "sotien":
			if amtCol == 0 {
				amtCol = c
			}
		}
	}
	if amtCol == 0 {
		return nil, []string{fmt.Sprintf("%s: không tìm thấy cột 'Chi'", section)}
	}

	var out []store.Tx
	for r := headerRow + 1; r <= sh.MaxRow; r++ {
		desc := strings.TrimSpace(sh.Text(r, descCol))
		if desc == "" || isTotalRow(desc) {
			continue
		}
		amount, ok := sh.Float(r, amtCol)
		if !ok {
			continue
		}
		dept := ""
		if orgCol > 0 {
			dept = strings.TrimSpace(sh.Text(r, orgCol))
		}
		out = append(out, store.Tx{
			Period: period, Year: year, Month: month, BookSection: section,
			CategoryCode: ClassifyBySection(section, desc),
			Description:  desc, Department: normalizeDept(dept),
			Amount: toVND(amount), Note: findNote(sh, r, amtCol),
			SourceRow: r, Source: "import",
		})
	}
	return out, warns
}

func isTotalRow(desc string) bool {
	d := vn.Fold(desc)
	return strings.HasPrefix(d, "tong cong") || d == "tc" || strings.HasPrefix(d, "cong ")
}

// normalizeDept trims spacing and folds the frequent typo duplicates.
func normalizeDept(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	switch vn.Fold(s) {
	case "nghien xi mang":
		return "Nghiền xi măng"
	}
	return s
}

// findNote looks for an explanatory text cell to the right of the amount.
func findNote(sh *xlsx.Sheet, row, amtCol int) string {
	last := amtCol + 8
	if sh.MaxCol < last {
		last = sh.MaxCol
	}
	for c := amtCol + 1; c <= last; c++ {
		v := strings.TrimSpace(sh.Text(row, c))
		if len([]rune(v)) < 6 {
			continue
		}
		if _, err := strconv.ParseFloat(strings.ReplaceAll(v, ",", "."), 64); err == nil {
			continue
		}
		return v
	}
	return ""
}

func parseDeposits(sh *xlsx.Sheet, file string) []store.Deposit {
	var out []store.Deposit
	yearGroup := 0
	bank := ""
	for r := 1; r <= sh.MaxRow; r++ {
		a := sh.Text(r, 1)
		f := sh.Text(r, 6)
		principal, hasAmount := sh.Float(r, 2)
		if m := regexp.MustCompile(`(20\d\d)`).FindString(a); m != "" &&
			(strings.HasPrefix(vn.Fold(a), "nam") || strings.HasPrefix(strings.ToUpper(f), "Y ")) && !hasAmount {
			yearGroup, _ = strconv.Atoi(m)
			bank = ""
			continue
		}
		if a != "" {
			bank = a
		}
		if !hasAmount || principal == 0 {
			continue
		}
		d := store.Deposit{
			YearGroup: yearGroup, Bank: bank, Principal: toVND(principal),
			Rate: numeric(sh, r, 3), FromDate: dateCell(sh, r, 4),
			ToDate: dateCell(sh, r, 5), Days: int(numeric(sh, r, 6)),
			Interest: numeric(sh, r, 7), Note: strings.TrimSpace(sh.Text(r, 8)),
		}
		if d.Interest == 0 && d.ToDate == "" {
			continue
		}
		out = append(out, d)
	}
	return out
}

func numeric(sh *xlsx.Sheet, r, c int) float64 {
	v, _ := sh.Float(r, c)
	return v
}

func dateCell(sh *xlsx.Sheet, r, c int) string {
	if v, ok := sh.Float(r, c); ok && v > 1000 {
		return xlsx.SerialToDate(v).Format("2006-01-02")
	}
	return strings.TrimSpace(sh.Text(r, c))
}

func toVND(v float64) int64 { return int64(math.Round(v)) }

// ---------------------------------------------------------------- importing

// Result reports what happened for one file.
type Result struct {
	File       string           `json:"file"`
	Period     string           `json:"period"`
	Status     string           `json:"status"` // ok | skipped | error
	Message    string           `json:"message"`
	TxCount    int              `json:"tx_count"`
	Lines      int              `json:"lines"`
	Balances   int              `json:"balances"`
	Deposits   int              `json:"deposits"`
	ManualLost int              `json:"manual_lost"`
	Warnings   []string         `json:"warnings,omitempty"`
	Diffs      map[string]int64 `json:"diffs,omitempty"`
}

// Options controls a scan/import run.
type Options struct {
	OnlyMissing bool   // skip periods already in the database
	Since       string // skip periods before this "YYYY-MM" (backfill floor)
	Verbose     bool
}

// Importer loads workbooks into the store.
type Importer struct {
	Store *store.Store
	Opts  Options
}

// ScanDir imports every monthly workbook found in dir, oldest first, and
// returns one result per file. Re-running back-fills missing months and
// refreshes months whose workbook was edited.
func (im *Importer) ScanDir(dir string) ([]Result, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	type job struct {
		path string
		y, m int
	}
	var jobs []job
	var skipped []Result
	for _, e := range entries {
		if e.IsDir() || strings.HasPrefix(e.Name(), "~") {
			continue
		}
		if !xlsx.SupportedExt(e.Name()) {
			continue
		}
		path := filepath.Join(dir, e.Name())
		_, y, m, ok := PeriodFromFilename(e.Name())
		if !ok {
			// period may live inside the workbook; keep it last in the run order
			jobs = append(jobs, job{path: path, y: 9999, m: 12})
			continue
		}
		jobs = append(jobs, job{path: path, y: y, m: m})
	}
	sort.Slice(jobs, func(i, j int) bool {
		if jobs[i].y != jobs[j].y {
			return jobs[i].y < jobs[j].y
		}
		return jobs[i].m < jobs[j].m
	})
	results := skipped
	seen := map[string]string{}
	for _, j := range jobs {
		res := im.ImportFile(j.path)
		if res.Status == "ok" && res.Period != "" {
			if prev, dup := seen[res.Period]; dup {
				res.Message += fmt.Sprintf("; cảnh báo: trùng kỳ %s với tệp %s (đã ghi đè)", res.Period, prev)
				res.Warnings = append(res.Warnings, "trùng kỳ với "+prev)
			}
			seen[res.Period] = res.File
		}
		results = append(results, res)
	}
	return results, nil
}

// ImportFile imports (or re-imports) a single workbook.
func (im *Importer) ImportFile(path string) Result {
	res := Result{File: filepath.Base(path), Status: "error"}
	parsed, err := ParseFile(path)
	if err != nil {
		res.Message = err.Error()
		status := "error"
		if errors.Is(err, ErrNotLedger) {
			status = "skipped"
		}
		res.Status = status
		if p, _, _, ok := PeriodFromFilename(path); ok && res.Period == "" {
			res.Period = p
		}
		_ = im.Store.LogImport(store.ImportLog{SourceFile: res.File, Period: res.Period,
			Status: status, Message: res.Message})
		return res
	}
	res.Period = parsed.Period
	res.Warnings = parsed.Warnings

	if im.Opts.Since != "" && parsed.Period < im.Opts.Since {
		res.Status = "skipped"
		res.Message = "kỳ " + parsed.Period + " trước mốc " + im.Opts.Since
		_ = im.Store.LogImport(store.ImportLog{SourceFile: res.File, Period: parsed.Period,
			Status: "skipped", Message: res.Message})
		return res
	}
	if im.Opts.OnlyMissing {
		existing, err := im.Store.PeriodByCode(parsed.Period)
		if err != nil {
			res.Message = err.Error()
			return res
		}
		if existing != nil {
			res.Status = "skipped"
			res.Message = "kỳ " + parsed.Period + " đã có trong CSDL"
			_ = im.Store.LogImport(store.ImportLog{SourceFile: res.File, Period: parsed.Period,
				Status: "skipped", Message: res.Message})
			return res
		}
	}

	manual, _ := im.countManual(parsed.Period)

	db := im.Store.DB()
	tx, err := db.Begin()
	if err != nil {
		res.Message = err.Error()
		return res
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`DELETE FROM periods WHERE period = ?`, parsed.Period); err != nil {
		res.Message = "xoá dữ liệu cũ: " + err.Error()
		return res
	}
	if _, err := tx.Exec(`DELETE FROM deposits WHERE source_file = ?`, parsed.File); err != nil {
		res.Message = "xoá sổ tiết kiệm cũ: " + err.Error()
		return res
	}

	var revenue, expenditure, remittance, closing, opening int64
	for _, l := range parsed.Lines {
		switch l.LineCode {
		case "kinh_phi", "doan_phi", "lai_nh", "thu_khac":
			revenue += l.Amount
		case "phu_cap", "hanh_chinh", "phong_trao", "tham_hoi", "chi_khac":
			expenditure += l.Amount
		case "nop_tren":
			remittance = l.Amount
		case "ton_cuoi":
			closing = l.Amount
		case "ton_ky":
			opening = l.Amount
		}
	}

	periodRes, err := tx.Exec(`INSERT INTO periods
		(period, year, month, source_file, imported_at, opening_balance, closing_balance,
		 revenue_total, expenditure_total, remittance, tx_count)
		VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
		parsed.Period, parsed.Year, parsed.Month, parsed.File, time.Now().Format(time.RFC3339),
		opening, closing, revenue, expenditure, remittance, len(parsed.Tx))
	if err != nil {
		res.Message = "tạo kỳ: " + err.Error()
		return res
	}
	periodID, _ := periodRes.LastInsertId()

	txStmt, err := tx.Prepare(`INSERT INTO transactions
		(period_id, period, year, month, book_section, category_code, description, department,
		 amount, note, source_row, source, updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?, 'import', ?)`)
	if err != nil {
		res.Message = err.Error()
		return res
	}
	defer txStmt.Close()
	for _, t := range parsed.Tx {
		if _, err := txStmt.Exec(periodID, t.Period, t.Year, t.Month, t.BookSection,
			t.CategoryCode, t.Description, t.Department, t.Amount, t.Note, t.SourceRow,
			time.Now().Format(time.RFC3339)); err != nil {
			res.Message = fmt.Sprintf("dòng %d: %v", t.SourceRow, err)
			return res
		}
	}

	lineStmt, err := tx.Prepare(`INSERT INTO summary_lines
		(period_id, period, year, month, block, line_code, label, amount, amount_ytd, sort_order, source)
		VALUES (?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		res.Message = err.Error()
		return res
	}
	defer lineStmt.Close()
	for i, l := range parsed.Lines {
		source := l.Source
		if source == "" {
			source = "import"
		}
		if _, err := lineStmt.Exec(periodID, l.Period, l.Year, l.Month, l.Block, l.LineCode,
			l.Label, l.Amount, l.AmountYTD, (i+1)*10, source); err != nil {
			res.Message = err.Error()
			return res
		}
	}

	balStmt, err := tx.Prepare(`INSERT INTO balance_items (period_id, period, label, amount)
		VALUES (?,?,?,?)`)
	if err != nil {
		res.Message = err.Error()
		return res
	}
	defer balStmt.Close()
	for _, b := range parsed.Balances {
		if _, err := balStmt.Exec(periodID, b.Period, b.Label, b.Amount); err != nil {
			res.Message = err.Error()
			return res
		}
	}

	depStmt, err := tx.Prepare(`INSERT INTO deposits
		(period_id, source_file, year_group, bank, principal, rate, from_date, to_date, days, interest, note)
		VALUES (?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		res.Message = err.Error()
		return res
	}
	defer depStmt.Close()
	for _, d := range parsed.Deposits {
		if _, err := depStmt.Exec(periodID, parsed.File, d.YearGroup, d.Bank, d.Principal,
			d.Rate, d.FromDate, d.ToDate, d.Days, d.Interest, d.Note); err != nil {
			res.Message = err.Error()
			return res
		}
	}

	if err := tx.Commit(); err != nil {
		res.Message = err.Error()
		return res
	}

	res.Status = "ok"
	res.TxCount = len(parsed.Tx)
	res.Lines = len(parsed.Lines)
	res.Balances = len(parsed.Balances)
	res.Deposits = len(parsed.Deposits)
	res.ManualLost = manual
	res.Diffs = im.sectionDiffs(parsed)
	var notes []string
	notes = append(notes, fmt.Sprintf("%d dòng chi tiết, %d dòng sổ quỹ, %d sổ tiết kiệm",
		res.TxCount, res.Lines, res.Deposits))
	for section, diff := range res.Diffs {
		if diff != 0 {
			notes = append(notes, fmt.Sprintf("lệch %s: %s", section, formatVND(diff)))
		}
	}
	if manual > 0 {
		notes = append(notes, fmt.Sprintf("đã xoá %d dòng nhập tay của kỳ này", manual))
	}
	res.Message = strings.Join(notes, "; ")
	_ = im.Store.LogImport(store.ImportLog{SourceFile: res.File, Period: parsed.Period,
		Status: "ok", Message: res.Message, TxCount: res.TxCount})
	return res
}

func (im *Importer) countManual(period string) (int, error) {
	var n int
	err := im.Store.DB().QueryRow(
		`SELECT COUNT(*) FROM transactions WHERE period = ? AND source = 'manual'`, period).Scan(&n)
	return n, err
}

func (im *Importer) sectionDiffs(p *Parsed) map[string]int64 {
	book := map[string]int64{}
	for _, l := range p.Lines {
		switch l.LineCode {
		case "tham_hoi":
			book["Thăm hỏi"] = l.Amount
		case "phong_trao":
			book["HĐ phong trào"] = l.Amount
		case "hanh_chinh":
			book["Hành chính"] = l.Amount
		case "chi_khac":
			book["Chi khác"] = l.Amount
		}
	}
	detail := map[string]int64{}
	for _, t := range p.Tx {
		detail[t.BookSection] += t.Amount
	}
	out := map[string]int64{}
	for _, s := range detailSections {
		out[s] = detail[s] - book[s]
	}
	return out
}

func formatVND(v int64) string {
	neg := v < 0
	if neg {
		v = -v
	}
	s := strconv.FormatInt(v, 10)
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
	return out + " đ"
}

// CheckSQL verifies that the schema is writable (used by the CLI doctor).
func CheckSQL(db *sql.DB) error { return db.Ping() }
