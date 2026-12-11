package store

import (
	"database/sql"
	"fmt"
	"time"
)

// Period origins: imported from an Excel file, or entered directly in the app.
const (
	OriginExcel = "excel"
	OriginApp   = "app"
)

// Period statuses.
const (
	StatusOpen   = "open"
	StatusLocked = "locked"
)

// ensureColumn adds a column to an existing table when it is missing (light
// migration for databases created by older versions).
func (s *Store) ensureColumn(table, column, decl string) error {
	rows, err := s.db.Query("PRAGMA table_info(" + table + ")")
	if err != nil {
		return err
	}
	defer rows.Close()
	found := false
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			return err
		}
		if name == column {
			found = true
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if found {
		return nil
	}
	_, err = s.db.Exec("ALTER TABLE " + table + " ADD COLUMN " + column + " " + decl)
	return err
}

// migratePeriodColumns upgrades databases created before the app-only workflow.
func (s *Store) migratePeriodColumns() error {
	for _, col := range []struct{ name, decl string }{
		{"origin", "TEXT NOT NULL DEFAULT 'excel'"},
		{"status", "TEXT NOT NULL DEFAULT 'open'"},
		{"locked_at", "TEXT"},
		{"locked_by", "TEXT"},
	} {
		if err := s.ensureColumn("periods", col.name, col.decl); err != nil {
			return fmt.Errorf("periods.%s: %w", col.name, err)
		}
	}
	for _, col := range []struct{ name, decl string }{
		{"doc_date", "TEXT"},
		{"doc_no", "TEXT"},
	} {
		if err := s.ensureColumn("transactions", col.name, col.decl); err != nil {
			return fmt.Errorf("transactions.%s: %w", col.name, err)
		}
	}
	return nil
}

// PeriodInfo is the workflow state of a period.
type PeriodInfo struct {
	Period   string
	Origin   string
	Status   string
	LockedAt string
	LockedBy string
}

// PeriodMeta returns origin/status of a period.
func (s *Store) PeriodMeta(period string) (PeriodInfo, error) {
	var p PeriodInfo
	err := s.db.QueryRow(`SELECT period, COALESCE(origin,'excel'), COALESCE(status,'open'),
		COALESCE(locked_at,''), COALESCE(locked_by,'') FROM periods WHERE period = ?`, period).
		Scan(&p.Period, &p.Origin, &p.Status, &p.LockedAt, &p.LockedBy)
	if err == sql.ErrNoRows {
		return p, fmt.Errorf("kỳ %s không tồn tại", period)
	}
	return p, err
}

// IsLocked reports whether the period refuses writes.
func (s *Store) IsLocked(period string) bool {
	var status string
	err := s.db.QueryRow(`SELECT COALESCE(status,'open') FROM periods WHERE period = ?`, period).Scan(&status)
	return err == nil && status == StatusLocked
}

// SetPeriodStatus locks or re-opens a period.
func (s *Store) SetPeriodStatus(period, status, by string) error {
	if status != StatusOpen && status != StatusLocked {
		return fmt.Errorf("trạng thái không hợp lệ: %s", status)
	}
	lockedAt, lockedBy := "", ""
	if status == StatusLocked {
		lockedAt = now()
		lockedBy = by
	}
	res, err := s.db.Exec(`UPDATE periods SET status = ?, locked_at = ?, locked_by = ?
		WHERE period = ?`, status, lockedAt, lockedBy, period)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("kỳ %s không tồn tại", period)
	}
	return nil
}

// NextPeriodCode returns "YYYY-MM" of the month after period.
func NextPeriodCode(period string) (string, time.Time, error) {
	t, err := time.Parse("2006-01", period)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("kỳ phải có dạng YYYY-MM")
	}
	next := t.AddDate(0, 1, 0)
	return next.Format("2006-01"), next, nil
}

// CreatePeriodFromPrevious creates an empty month whose opening balance is the
// closing balance of the previous month, with a complete 16-line book skeleton
// so the statement is consistent before the first entry.
func (s *Store) CreatePeriodFromPrevious(period string) (string, error) {
	code, next, err := NextPeriodCode(period)
	if err != nil {
		return "", err
	}
	if existing, _ := s.PeriodByCode(code); existing != nil {
		return "", fmt.Errorf("kỳ %s đã tồn tại", code)
	}
	var opening int64
	err = s.db.QueryRow(`SELECT COALESCE(amount,0) FROM summary_lines
		WHERE period = ? AND line_code = 'ton_cuoi'`, period).Scan(&opening)
	if err == sql.ErrNoRows {
		opening = 0
	} else if err != nil {
		return "", err
	}

	tx, err := s.db.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()

	res, err := tx.Exec(`INSERT INTO periods
		(period, year, month, imported_at, opening_balance, closing_balance, origin, status)
		VALUES (?,?,?,?,?,?,?,?)`,
		code, next.Year(), int(next.Month()), now(), opening, opening, OriginApp, StatusOpen)
	if err != nil {
		return "", err
	}
	pid, _ := res.LastInsertId()

	values := map[string]int64{"ton_ky": opening, "tong_I": opening, "ton_cuoi": opening}
	for i, bl := range BookLines {
		amount := values[bl.Code]
		if _, err := tx.Exec(`INSERT INTO summary_lines
			(period_id, period, year, month, block, line_code, label, amount, amount_ytd, sort_order, source)
			VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
			pid, code, next.Year(), int(next.Month()), bl.Block, bl.Code, bl.Label,
			amount, amount, (i+1)*10, "manual"); err != nil {
			return "", err
		}
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return code, s.refreshPeriod(code)
}

// SetBookLine writes one book line (used for revenue/allowance/remittance).
func (s *Store) SetBookLine(period, code string, amount int64) error {
	res, err := s.db.Exec(`UPDATE summary_lines SET amount = ?, source = 'manual'
		WHERE period = ? AND line_code = ?`, amount, period, code)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		var year, month int
		if err := s.db.QueryRow(`SELECT year, month FROM periods WHERE period = ?`, period).
			Scan(&year, &month); err != nil {
			return err
		}
		block := "I"
		order := 999
		for i, bl := range BookLines {
			if bl.Code == code {
				block, order = bl.Block, (i+1)*10
			}
		}
		if _, err := s.db.Exec(`INSERT INTO summary_lines
			(period_id, period, year, month, block, line_code, label, amount, amount_ytd, sort_order, source)
			SELECT id, ?, ?, ?, ?, ?, ?, ?, 0, ?, 'manual' FROM periods WHERE period = ?`,
			period, year, month, block, code, BookLineLabel(code), amount, order, period); err != nil {
			return err
		}
	}
	return nil
}

// SetRevenueLines writes the four revenue lines in one transaction.
func (s *Store) SetRevenueLines(period string, amounts map[string]int64) error {
	for _, code := range []string{"kinh_phi", "doan_phi", "lai_nh", "thu_khac"} {
		if amount, ok := amounts[code]; ok {
			if err := s.SetBookLine(period, code, amount); err != nil {
				return err
			}
		}
	}
	return s.RecalculatePeriod(period)
}

// RecalculatePeriod recomputes the derived book lines from the entries.
//
// Only for periods entered in the app (origin=app): imported Excel months keep
// the figures of their source file.
func (s *Store) RecalculatePeriod(period string) error {
	meta, err := s.PeriodMeta(period)
	if err != nil {
		return err
	}
	if meta.Origin != OriginApp {
		return s.refreshPeriod(period)
	}

	var revenue, expense, remittance, opening int64
	for _, code := range []string{"kinh_phi", "doan_phi", "lai_nh", "thu_khac"} {
		var v int64
		if err := s.db.QueryRow(`SELECT COALESCE(SUM(amount),0) FROM summary_lines
			WHERE period = ? AND line_code = ?`, period, code).Scan(&v); err != nil {
			return err
		}
		revenue += v
	}
	for _, code := range []string{"phu_cap"} { // non-detail expense lines
		var v int64
		if err := s.db.QueryRow(`SELECT COALESCE(SUM(amount),0) FROM summary_lines
			WHERE period = ? AND line_code = ?`, period, code).Scan(&v); err != nil {
			return err
		}
		expense += v
	}
	var v int64
	if err := s.db.QueryRow(`SELECT COALESCE(SUM(amount),0) FROM summary_lines
		WHERE period = ? AND line_code = 'nop_tren'`, period).Scan(&v); err != nil {
		return err
	}
	remittance = v
	if err := s.db.QueryRow(`SELECT COALESCE(SUM(amount),0) FROM summary_lines
		WHERE period = ? AND line_code = 'ton_ky'`, period).Scan(&opening); err != nil {
		return err
	}

	// detail sections are the source of truth for the four expense books
	sections := map[string]string{
		"Thăm hỏi": "tham_hoi", "HĐ phong trào": "phong_trao",
		"Hành chính": "hanh_chinh", "Chi khác": "chi_khac",
	}
	for section, code := range sections {
		var sum int64
		if err := s.db.QueryRow(`SELECT COALESCE(SUM(amount),0) FROM transactions
			WHERE period = ? AND book_section = ?`, period, section).Scan(&sum); err != nil {
			return err
		}
		if err := s.SetBookLine(period, code, sum); err != nil {
			return err
		}
		expense += sum
	}

	totalIn := revenue + opening
	totalOut := expense + remittance
	closing := totalIn - totalOut

	for code, amount := range map[string]int64{
		"cong_thu": revenue,
		"cong_chi": expense,
		"tong_I":   totalIn,
		"tong_II":  totalOut,
		"ton_cuoi": closing,
	} {
		if err := s.SetBookLine(period, code, amount); err != nil {
			return err
		}
	}
	return s.refreshPeriod(period)
}

// SetBalances replaces the closing-balance breakdown of a period.
func (s *Store) SetBalances(period string, items map[string]int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	pid, err := periodID(tx, period)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM balance_items WHERE period = ?`, period); err != nil {
		return err
	}
	for _, label := range []string{"Số dư TK tiết kiệm", "Số dư TK không kỳ hạn", "Số dư tại quỹ tiền mặt"} {
		amount, ok := items[label]
		if !ok {
			continue
		}
		if _, err := tx.Exec(`INSERT INTO balance_items (period_id, period, label, amount)
			VALUES (?,?,?,?)`, pid, period, label, amount); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func periodID(tx *sql.Tx, period string) (int64, error) {
	var id int64
	err := tx.QueryRow(`SELECT id FROM periods WHERE period = ?`, period).Scan(&id)
	return id, err
}
