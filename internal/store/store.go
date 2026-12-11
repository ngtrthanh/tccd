// Package store holds the SQLite persistence layer for the trade-union
// receipts/expenditure (thu chi) application.
package store

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"congdoan/internal/vn"

	_ "modernc.org/sqlite"
)

// Store wraps the SQLite database.
type Store struct {
	db   *sql.DB
	Path string
}

// Open opens (creating when needed) the SQLite database file.
func Open(path string) (*Store, error) {
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
	}
	dsn := "file:" + filepath.ToSlash(path) +
		"?_pragma=busy_timeout(8000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // modernc/sqlite: single writer keeps things simple and safe
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, err
	}
	s := &Store{db: db, Path: path}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	if err := s.seedCategories(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// Close closes the underlying database.
func (s *Store) Close() error { return s.db.Close() }

// DB exposes the raw handle (used by the importer).
func (s *Store) DB() *sql.DB { return s.db }

func (s *Store) migrate() error {
	if _, err := s.db.Exec(schema); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	return s.migratePeriodColumns()
}

func now() string { return time.Now().Format(time.RFC3339) }

// ---------------------------------------------------------------- categories

// Category is an expense classification.
type Category struct {
	Code        string `json:"code"`
	NameVI      string `json:"name_vi"`
	BookSection string `json:"book_section"`
	Kind        string `json:"kind"`
	Gift        bool   `json:"gift"`
	SortOrder   int    `json:"sort_order"`
}

var seedCategories = []Category{
	// Sổ "Thăm hỏi" — chăm lo đoàn viên
	{"illness_visit", "Thăm ốm / điều trị bệnh", "Thăm hỏi", "expense", true, 10},
	{"surgery_support", "Thăm hỗ trợ phẫu thuật", "Thăm hỏi", "expense", true, 20},
	{"condolence_visit", "Viếng / phúng viếng (tang lễ)", "Thăm hỏi", "expense", true, 30},
	{"birth_congratulation", "Chúc mừng sinh con", "Thăm hỏi", "expense", true, 40},
	{"wedding_congratulation", "Chúc mừng kết hôn", "Thăm hỏi", "expense", true, 50},
	{"special_support", "Trợ cấp, hỗ trợ đặc biệt (TNLĐ, TNGT, khó khăn)", "Thăm hỏi", "expense", true, 60},
	{"retirement_gift", "Quà nghỉ hưu, tri ân đoàn viên", "Thăm hỏi", "expense", true, 70},
	{"general_support", "Thăm hỏi, động viên khác", "Thăm hỏi", "expense", true, 80},
	// Sổ "HĐ phong trào"
	{"tourism", "Du lịch – nghỉ dưỡng cho đoàn viên", "HĐ phong trào", "expense", false, 110},
	{"holiday_gifts", "Quà tặng dịp lễ, Tết & phúc lợi đoàn viên", "HĐ phong trào", "expense", false, 120},
	{"sports", "Thể thao – rèn luyện sức khỏe", "HĐ phong trào", "expense", false, 130},
	{"community", "Hoạt động cộng đồng – môi trường", "HĐ phong trào", "expense", false, 140},
	{"external_pr", "Thi đua – tuyên truyền – đối ngoại", "HĐ phong trào", "expense", false, 150},
	{"other_movement", "Hoạt động phong trào khác", "HĐ phong trào", "expense", false, 160},
	// Sổ "Hành chính"
	{"phone_support", "Hỗ trợ chi phí điện thoại cán bộ CĐ", "Hành chính", "expense", false, 210},
	{"meeting_allowance", "Phụ cấp, bồi dưỡng họp BCH/BTV", "Hành chính", "expense", false, 220},
	{"propaganda", "Băng-rôn, tuyên truyền", "Hành chính", "expense", false, 230},
	{"other_admin", "Hành chính khác", "Hành chính", "expense", false, 240},
	// Sổ "Chi khác"
	{"bank_fees", "Phí ngân hàng, chuyển tiền", "Chi khác", "expense", false, 310},
	{"external_relations", "Tiếp khách, quà đối ngoại", "Chi khác", "expense", false, 320},
	{"external_condolence", "Viếng hỏi ngoài đơn vị (khối thi đua, cấp trên)", "Chi khác", "expense", false, 330},
	{"other", "Chi khác", "Chi khác", "expense", false, 340},
}

func (s *Store) seedCategories() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.Prepare(`INSERT INTO categories (code, name_vi, book_section, kind, gift, sort_order)
		VALUES (?,?,?,?,?,?)
		ON CONFLICT(code) DO UPDATE SET name_vi=excluded.name_vi, book_section=excluded.book_section,
			gift=excluded.gift, sort_order=excluded.sort_order`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, c := range seedCategories {
		gift := 0
		if c.Gift {
			gift = 1
		}
		if _, err := stmt.Exec(c.Code, c.NameVI, c.BookSection, c.Kind, gift, c.SortOrder); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Categories returns all categories ordered for display.
func (s *Store) Categories() ([]Category, error) {
	rows, err := s.db.Query(`SELECT code, name_vi, book_section, kind, gift, sort_order
		FROM categories ORDER BY sort_order`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Category
	for rows.Next() {
		var c Category
		var gift int
		if err := rows.Scan(&c.Code, &c.NameVI, &c.BookSection, &c.Kind, &gift, &c.SortOrder); err != nil {
			return nil, err
		}
		c.Gift = gift == 1
		out = append(out, c)
	}
	return out, rows.Err()
}

// ---------------------------------------------------------------- periods

// Period is one monthly ledger book.
type Period struct {
	ID               int64  `json:"id"`
	Period           string `json:"period"`
	Year             int    `json:"year"`
	Month            int    `json:"month"`
	SourceFile       string `json:"source_file"`
	ImportedAt       string `json:"imported_at"`
	OpeningBalance   int64  `json:"opening_balance"`
	ClosingBalance   int64  `json:"closing_balance"`
	RevenueTotal     int64  `json:"revenue_total"`
	ExpenditureTotal int64  `json:"expenditure_total"`
	Remittance       int64  `json:"remittance"`
	TxCount          int    `json:"tx_count"`
}

// Periods lists periods, newest first (year filter optional).
func (s *Store) Periods(year int) ([]Period, error) {
	q := `SELECT id, period, year, month, COALESCE(source_file,''), COALESCE(imported_at,''),
		opening_balance, closing_balance, revenue_total, expenditure_total, remittance, tx_count
		FROM periods`
	args := []any{}
	if year > 0 {
		q += ` WHERE year = ?`
		args = append(args, year)
	}
	q += ` ORDER BY year DESC, month DESC`
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Period
	for rows.Next() {
		var p Period
		if err := rows.Scan(&p.ID, &p.Period, &p.Year, &p.Month, &p.SourceFile, &p.ImportedAt,
			&p.OpeningBalance, &p.ClosingBalance, &p.RevenueTotal, &p.ExpenditureTotal,
			&p.Remittance, &p.TxCount); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// PeriodByCode returns a single period.
func (s *Store) PeriodByCode(period string) (*Period, error) {
	var p Period
	err := s.db.QueryRow(`SELECT id, period, year, month, COALESCE(source_file,''), COALESCE(imported_at,''),
		opening_balance, closing_balance, revenue_total, expenditure_total, remittance, tx_count
		FROM periods WHERE period = ?`, period).Scan(&p.ID, &p.Period, &p.Year, &p.Month,
		&p.SourceFile, &p.ImportedAt, &p.OpeningBalance, &p.ClosingBalance, &p.RevenueTotal,
		&p.ExpenditureTotal, &p.Remittance, &p.TxCount)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// Years lists the years present in the database.
func (s *Store) Years() ([]int, error) {
	rows, err := s.db.Query(`SELECT DISTINCT year FROM periods ORDER BY year DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int
	for rows.Next() {
		var y int
		if err := rows.Scan(&y); err != nil {
			return nil, err
		}
		out = append(out, y)
	}
	return out, rows.Err()
}

// ---------------------------------------------------------------- book lines

// BookLine describes one row of the official "Báo cáo quỹ công đoàn" (BCTC).
type BookLine struct {
	Code  string
	Label string
	Block string // I | II | III
	Kind  string // item | subtotal | balance
	Bold  bool
}

// BookLines is the fixed layout of the trade-union fund statement.
var BookLines = []BookLine{
	{"kinh_phi", "1. Thu kinh phí Công đoàn", "I", "item", false},
	{"doan_phi", "2. Thu Đoàn phí", "I", "item", false},
	{"lai_nh", "3. Lãi ngân hàng", "I", "item", false},
	{"thu_khac", "4. Thu khác", "I", "item", false},
	{"cong_thu", "Cộng thu NSCĐ", "I", "subtotal", true},
	{"ton_ky", "5. Số dư kỳ trước chuyển sang", "I", "item", false},
	{"tong_I", "Tổng cộng (I)", "I", "subtotal", true},
	{"phu_cap", "1. Phụ cấp cán bộ công đoàn", "II", "item", false},
	{"hanh_chinh", "2. Chi phí hành chính", "II", "item", false},
	{"phong_trao", "3. Hoạt động phong trào", "II", "item", false},
	{"tham_hoi", "4. Thăm hỏi cán bộ đoàn viên", "II", "item", false},
	{"chi_khac", "5. Chi khác", "II", "item", false},
	{"cong_chi", "Cộng chi NSCĐ", "II", "subtotal", true},
	{"nop_tren", "6. Kinh phí nộp cấp trên quản lý trực tiếp", "II", "item", false},
	{"tong_II", "Tổng cộng (II)", "II", "subtotal", true},
	{"ton_cuoi", "Số dư cuối kỳ (tiền mặt + TGNH)", "III", "balance", true},
}

// BookLineByLabel maps a ledger label to its book line code.
func BookLineByLabel(label string) (string, bool) {
	l := vn.Key(label)
	switch {
	case strings.Contains(l, "thukinhphicongdoan"):
		return "kinh_phi", true
	case strings.Contains(l, "thudoanphi"), strings.Contains(l, "doanphi"):
		return "doan_phi", true
	case strings.Contains(l, "lainganhang"):
		return "lai_nh", true
	case strings.Contains(l, "thukhac"):
		return "thu_khac", true
	case strings.Contains(l, "congthunscd"):
		return "cong_thu", true
	case strings.Contains(l, "sodukytruoc"):
		return "ton_ky", true
	case strings.Contains(l, "tongcong(i)"):
		return "tong_I", true
	case strings.Contains(l, "phucapcanbo"):
		return "phu_cap", true
	case strings.Contains(l, "chiphihanhchinh"):
		return "hanh_chinh", true
	case strings.Contains(l, "hoatdongphongtrao"):
		return "phong_trao", true
	case strings.Contains(l, "thamhoicanbo"):
		return "tham_hoi", true
	case strings.Contains(l, "chikhac"):
		return "chi_khac", true
	case strings.Contains(l, "congchinscd"):
		return "cong_chi", true
	case strings.Contains(l, "nopcaptren"), strings.Contains(l, "kinhphinopcap"):
		return "nop_tren", true
	case strings.Contains(l, "tongcong(ii)"):
		return "tong_II", true
	case strings.Contains(l, "soducuoiky"):
		return "ton_cuoi", true
	}
	return "", false
}

// BookLineLabel returns the canonical Vietnamese label for a code.
func BookLineLabel(code string) string {
	for _, l := range BookLines {
		if l.Code == code {
			return l.Label
		}
	}
	return code
}

// ---------------------------------------------------------------- transactions

// Tx is one receipts/expenditure line.
type Tx struct {
	ID           int64  `json:"id"`
	Period       string `json:"period"`
	Year         int    `json:"year"`
	Month        int    `json:"month"`
	BookSection  string `json:"book_section"`
	CategoryCode string `json:"category_code"`
	CategoryName string `json:"category_name"`
	Description  string `json:"description"`
	Department   string `json:"department"`
	Amount       int64  `json:"amount"`
	Note         string `json:"note"`
	DocDate      string `json:"doc_date"`
	DocNo        string `json:"doc_no"`
	SourceRow    int    `json:"source_row"`
	Source       string `json:"source"`
}

// TxFilter drives the activity table on the web UI.
type TxFilter struct {
	Year       int
	Period     string
	Section    string
	Category   string
	Department string
	Search     string
	MinAmount  int64
	MaxAmount  int64
	GiftOnly   bool
	Sort       string
	Limit      int
	Offset     int
}

func (f TxFilter) where() (string, []any) {
	var clauses []string
	var args []any
	if f.Year > 0 {
		clauses = append(clauses, "t.year = ?")
		args = append(args, f.Year)
	}
	if f.Period != "" {
		clauses = append(clauses, "t.period = ?")
		args = append(args, f.Period)
	}
	if f.Section != "" {
		clauses = append(clauses, "t.book_section = ?")
		args = append(args, f.Section)
	}
	if f.Category != "" {
		clauses = append(clauses, "t.category_code = ?")
		args = append(args, f.Category)
	}
	if f.Department != "" {
		clauses = append(clauses, "t.department = ?")
		args = append(args, f.Department)
	}
	if f.Search != "" {
		clauses = append(clauses, "(t.description LIKE ? OR t.note LIKE ? OR t.department LIKE ?)")
		like := "%" + f.Search + "%"
		args = append(args, like, like, like)
	}
	if f.MinAmount != 0 {
		clauses = append(clauses, "t.amount >= ?")
		args = append(args, f.MinAmount)
	}
	if f.MaxAmount != 0 {
		clauses = append(clauses, "t.amount <= ?")
		args = append(args, f.MaxAmount)
	}
	if f.GiftOnly {
		clauses = append(clauses, "c.gift = 1")
	}
	if len(clauses) == 0 {
		return "", nil
	}
	return " WHERE " + strings.Join(clauses, " AND "), args
}

func orderBy(sortKey string) string {
	switch sortKey {
	case "amount_asc":
		return " ORDER BY t.amount ASC, t.period DESC"
	case "amount_desc":
		return " ORDER BY t.amount DESC, t.period DESC"
	case "month_asc":
		return " ORDER BY t.period ASC, t.book_section, t.id"
	case "dept":
		return " ORDER BY t.department, t.period DESC, t.amount DESC"
	case "category":
		return " ORDER BY c.sort_order, t.period DESC, t.amount DESC"
	default:
		return " ORDER BY t.period DESC, t.book_section, t.id"
	}
}

const txSelect = `SELECT t.id, t.period, t.year, t.month, t.book_section, t.category_code,
	COALESCE(c.name_vi, t.category_code), t.description, COALESCE(t.department,''),
	t.amount, COALESCE(t.note,''), COALESCE(t.doc_date,''), COALESCE(t.doc_no,''),
	COALESCE(t.source_row,0), t.source
	FROM transactions t LEFT JOIN categories c ON c.code = t.category_code`

// Transactions returns filtered rows plus (count, sum) of the whole filtered set.
func (s *Store) Transactions(f TxFilter) ([]Tx, int, int64, error) {
	where, args := f.where()

	var count int
	var sum int64
	countQ := `SELECT COUNT(*), COALESCE(SUM(t.amount),0) FROM transactions t
		LEFT JOIN categories c ON c.code = t.category_code` + where
	if err := s.db.QueryRow(countQ, args...).Scan(&count, &sum); err != nil {
		return nil, 0, 0, err
	}

	limit := f.Limit
	if limit <= 0 {
		limit = 50
	}
	q := txSelect + where + orderBy(f.Sort) + " LIMIT ? OFFSET ?"
	args = append(args, limit, f.Offset)
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, 0, 0, err
	}
	defer rows.Close()
	var out []Tx
	for rows.Next() {
		var t Tx
		if err := rows.Scan(&t.ID, &t.Period, &t.Year, &t.Month, &t.BookSection, &t.CategoryCode,
			&t.CategoryName, &t.Description, &t.Department, &t.Amount, &t.Note,
			&t.DocDate, &t.DocNo, &t.SourceRow, &t.Source); err != nil {
			return nil, 0, 0, err
		}
		out = append(out, t)
	}
	return out, count, sum, rows.Err()
}

// TxByID loads one transaction.
func (s *Store) TxByID(id int64) (*Tx, error) {
	row := s.db.QueryRow(txSelect+" WHERE t.id = ?", id)
	var t Tx
	err := row.Scan(&t.ID, &t.Period, &t.Year, &t.Month, &t.BookSection, &t.CategoryCode,
		&t.CategoryName, &t.Description, &t.Department, &t.Amount, &t.Note,
		&t.DocDate, &t.DocNo, &t.SourceRow, &t.Source)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// CreateTx inserts a manual transaction (period must exist).
func (s *Store) CreateTx(t *Tx) (int64, error) {
	p, err := s.PeriodByCode(t.Period)
	if err != nil {
		return 0, err
	}
	if p == nil {
		return 0, fmt.Errorf("kỳ %s chưa tồn tại — hãy tạo kỳ trước", t.Period)
	}
	res, err := s.db.Exec(`INSERT INTO transactions
		(period_id, period, year, month, book_section, category_code, description, department,
		 amount, note, doc_date, doc_no, source_row, source, updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,0,'manual',?)`,
		p.ID, p.Period, p.Year, p.Month, t.BookSection, t.CategoryCode, t.Description,
		t.Department, t.Amount, t.Note, t.DocDate, t.DocNo, now())
	if err != nil {
		return 0, err
	}
	id, _ := res.LastInsertId()
	return id, s.RecalculatePeriod(p.Period)
}

// UpdateTx updates a transaction, keeping it flagged as manual.
func (s *Store) UpdateTx(t *Tx) error {
	_, err := s.db.Exec(`UPDATE transactions SET period=?, year=?, month=?, book_section=?,
		category_code=?, description=?, department=?, amount=?, note=?, doc_date=?, doc_no=?,
		source='manual', updated_at=?
		WHERE id = ?`,
		t.Period, t.Year, t.Month, t.BookSection, t.CategoryCode, t.Description,
		t.Department, t.Amount, t.Note, t.DocDate, t.DocNo, now(), t.ID)
	if err != nil {
		return err
	}
	return s.RecalculatePeriod(t.Period)
}

// DeleteTx removes a transaction.
func (s *Store) DeleteTx(id int64) error {
	var period string
	if err := s.db.QueryRow(`SELECT period FROM transactions WHERE id = ?`, id).Scan(&period); err != nil {
		if err == sql.ErrNoRows {
			return nil
		}
		return err
	}
	if _, err := s.db.Exec(`DELETE FROM transactions WHERE id = ?`, id); err != nil {
		return err
	}
	return s.RecalculatePeriod(period)
}

// EnsurePeriod creates the period row when missing.
func (s *Store) EnsurePeriod(year, month int) (*Period, error) {
	period := fmt.Sprintf("%04d-%02d", year, month)
	if _, err := s.db.Exec(`INSERT INTO periods (period, year, month, imported_at)
		VALUES (?,?,?,?) ON CONFLICT(period) DO NOTHING`, period, year, month, now()); err != nil {
		return nil, err
	}
	return s.PeriodByCode(period)
}

// refreshPeriod recomputes cached counters for one period.
func (s *Store) refreshPeriod(period string) error {
	_, err := s.db.Exec(`UPDATE periods SET
		tx_count = (SELECT COUNT(*) FROM transactions WHERE period = ?),
		expenditure_total = COALESCE((SELECT SUM(amount) FROM summary_lines
			WHERE period = ? AND line_code IN ('phu_cap','hanh_chinh','phong_trao','tham_hoi','chi_khac')),0),
		revenue_total = COALESCE((SELECT SUM(amount) FROM summary_lines
			WHERE period = ? AND line_code IN ('kinh_phi','doan_phi','lai_nh','thu_khac')),0),
		remittance = COALESCE((SELECT amount FROM summary_lines
			WHERE period = ? AND line_code = 'nop_tren'),0),
		closing_balance = COALESCE((SELECT amount FROM summary_lines
			WHERE period = ? AND line_code = 'ton_cuoi'),0),
		opening_balance = COALESCE((SELECT amount FROM summary_lines
			WHERE period = ? AND line_code = 'ton_ky'),0)
		WHERE period = ?`, period, period, period, period, period, period, period)
	return err
}

// ---------------------------------------------------------------- summary lines

// SummaryLine is one book line amount for one period.
type SummaryLine struct {
	Period    string `json:"period"`
	Year      int    `json:"year"`
	Month     int    `json:"month"`
	Block     string `json:"block"`
	LineCode  string `json:"line_code"`
	Label     string `json:"label"`
	Amount    int64  `json:"amount"`
	AmountYTD int64  `json:"amount_ytd"`
	Source    string `json:"source"`
}

// SummaryLines returns all book lines for a year (or all years when year = 0).
func (s *Store) SummaryLines(year int) ([]SummaryLine, error) {
	q := `SELECT period, year, month, block, line_code, label, amount, amount_ytd, source
		FROM summary_lines`
	args := []any{}
	if year > 0 {
		q += ` WHERE year = ?`
		args = append(args, year)
	}
	q += ` ORDER BY year, month`
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SummaryLine
	for rows.Next() {
		var l SummaryLine
		if err := rows.Scan(&l.Period, &l.Year, &l.Month, &l.Block, &l.LineCode,
			&l.Label, &l.Amount, &l.AmountYTD, &l.Source); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// UpsertSummaryLine writes a book line (used by the importer and the editor).
func (s *Store) UpsertSummaryLine(l SummaryLine) error {
	p, err := s.PeriodByCode(l.Period)
	if err != nil {
		return err
	}
	if p == nil {
		if p, err = s.EnsurePeriod(l.Year, l.Month); err != nil {
			return err
		}
	}
	_, err = s.db.Exec(`INSERT INTO summary_lines
		(period_id, period, year, month, block, line_code, label, amount, amount_ytd, sort_order, source)
		VALUES (?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT DO NOTHING`,
		p.ID, l.Period, l.Year, l.Month, l.Block, l.LineCode, l.Label, l.Amount, l.AmountYTD,
		sortOrderOf(l.LineCode), l.Source)
	if err != nil {
		return err
	}
	return s.refreshPeriod(l.Period)
}

// UpdateSummaryAmount edits one book line amount.
func (s *Store) UpdateSummaryAmount(period, code string, amount int64) error {
	res, err := s.db.Exec(`UPDATE summary_lines SET amount = ?, source = 'manual' WHERE period = ? AND line_code = ?`,
		amount, period, code)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		// derive the row from the fixed book layout
		var year, month int
		if err := s.db.QueryRow(`SELECT year, month FROM periods WHERE period = ?`, period).Scan(&year, &month); err != nil {
			return err
		}
		block := "I"
		for _, l := range BookLines {
			if l.Code == code {
				block = l.Block
			}
		}
		if err := s.UpsertSummaryLine(SummaryLine{
			Period: period, Year: year, Month: month, Block: block, LineCode: code,
			Label: BookLineLabel(code), Amount: amount, Source: "manual"}); err != nil {
			return err
		}
	}
	return s.refreshPeriod(period)
}

func sortOrderOf(code string) int {
	for i, l := range BookLines {
		if l.Code == code {
			return (i + 1) * 10
		}
	}
	return 999
}

// ---------------------------------------------------------------- balances & deposits

// BalanceItem is a closing-balance component (savings / current account / cash).
type BalanceItem struct {
	Period string `json:"period"`
	Label  string `json:"label"`
	Amount int64  `json:"amount"`
}

// BalanceItems returns the balance breakdown of a period.
func (s *Store) BalanceItems(period string) ([]BalanceItem, error) {
	rows, err := s.db.Query(`SELECT period, label, amount FROM balance_items
		WHERE period = ? ORDER BY id`, period)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []BalanceItem
	for rows.Next() {
		var b BalanceItem
		if err := rows.Scan(&b.Period, &b.Label, &b.Amount); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// Deposit is one term-deposit (sổ tiết kiệm) interest row.
type Deposit struct {
	ID        int64   `json:"id"`
	YearGroup int     `json:"year_group"`
	Bank      string  `json:"bank"`
	Principal int64   `json:"principal"`
	Rate      float64 `json:"rate"`
	FromDate  string  `json:"from_date"`
	ToDate    string  `json:"to_date"`
	Days      int     `json:"days"`
	Interest  float64 `json:"interest"`
	Note      string  `json:"note"`
	Period    string  `json:"period"`
}

// Deposits lists deposits, optionally filtered by year group.
func (s *Store) Deposits(year int) ([]Deposit, error) {
	q := `SELECT id, COALESCE(year_group,0), COALESCE(bank,''), COALESCE(principal,0),
		COALESCE(rate,0), COALESCE(from_date,''), COALESCE(to_date,''), COALESCE(days,0),
		COALESCE(interest,0), COALESCE(note,''), COALESCE((SELECT period FROM periods p
			WHERE p.id = deposits.period_id),'')
		FROM deposits`
	args := []any{}
	if year > 0 {
		q += ` WHERE year_group = ?`
		args = append(args, year)
	}
	q += ` ORDER BY year_group, from_date, id`
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Deposit
	for rows.Next() {
		var d Deposit
		if err := rows.Scan(&d.ID, &d.YearGroup, &d.Bank, &d.Principal, &d.Rate,
			&d.FromDate, &d.ToDate, &d.Days, &d.Interest, &d.Note, &d.Period); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// ---------------------------------------------------------------- import log

// ImportLog is one import attempt.
type ImportLog struct {
	ID         int64  `json:"id"`
	SourceFile string `json:"source_file"`
	Period     string `json:"period"`
	Status     string `json:"status"`
	Message    string `json:"message"`
	TxCount    int    `json:"tx_count"`
	ImportedAt string `json:"imported_at"`
}

// ImportLogs returns the most recent import attempts.
func (s *Store) ImportLogs(limit int) ([]ImportLog, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.Query(`SELECT id, COALESCE(source_file,''), COALESCE(period,''),
		COALESCE(status,''), COALESCE(message,''), tx_count, COALESCE(imported_at,'')
		FROM import_log ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ImportLog
	for rows.Next() {
		var l ImportLog
		if err := rows.Scan(&l.ID, &l.SourceFile, &l.Period, &l.Status, &l.Message,
			&l.TxCount, &l.ImportedAt); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// LogImport records an import attempt.
func (s *Store) LogImport(l ImportLog) error {
	_, err := s.db.Exec(`INSERT INTO import_log (source_file, period, status, message, tx_count, imported_at)
		VALUES (?,?,?,?,?,?)`, l.SourceFile, l.Period, l.Status, l.Message, l.TxCount, now())
	return err
}
