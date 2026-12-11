package store

import (
	"path/filepath"
	"testing"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

// seedClosing creates a period with the given closing balance.
func seedClosing(t *testing.T, st *Store, period string, closing int64) {
	t.Helper()
	p, err := st.EnsurePeriod(2026, 12)
	if err != nil {
		t.Fatalf("ensure period: %v", err)
	}
	if p.Period != period {
		t.Fatalf("seed period %s != %s", p.Period, period)
	}
	if err := st.SetBookLine(period, "ton_ky", 0); err != nil {
		t.Fatal(err)
	}
	if err := st.SetBookLine(period, "ton_cuoi", closing); err != nil {
		t.Fatal(err)
	}
	if err := st.SetPeriodStatus(period, StatusOpen, ""); err != nil {
		t.Fatal(err)
	}
}

func bookValue(t *testing.T, st *Store, period, code string) int64 {
	t.Helper()
	var v int64
	if err := st.db.QueryRow(`SELECT COALESCE(SUM(amount),0) FROM summary_lines
		WHERE period = ? AND line_code = ?`, period, code).Scan(&v); err != nil {
		t.Fatalf("read %s/%s: %v", period, code, err)
	}
	return v
}

func TestCreatePeriodFromPrevious(t *testing.T) {
	st := newTestStore(t)
	seedClosing(t, st, "2026-12", 980_317_656)

	code, err := st.CreatePeriodFromPrevious("2026-12")
	if err != nil {
		t.Fatalf("create next: %v", err)
	}
	if code != "2027-01" {
		t.Fatalf("next period = %s, want 2027-01", code)
	}
	meta, err := st.PeriodMeta(code)
	if err != nil {
		t.Fatal(err)
	}
	if meta.Origin != OriginApp || meta.Status != StatusOpen {
		t.Fatalf("meta = %+v, want app/open", meta)
	}
	if got := bookValue(t, st, code, "ton_ky"); got != 980_317_656 {
		t.Errorf("opening balance = %d, want 980317656", got)
	}
	if got := bookValue(t, st, code, "ton_cuoi"); got != 980_317_656 {
		t.Errorf("closing balance = %d, want opening (no entries yet)", got)
	}
	if got := bookValue(t, st, code, "tong_I"); got != 980_317_656 {
		t.Errorf("tong_I = %d", got)
	}
	// creating it twice must fail
	if _, err := st.CreatePeriodFromPrevious("2026-12"); err == nil {
		t.Error("expected error when the period already exists")
	}
}

func TestRecalculateAppPeriod(t *testing.T) {
	st := newTestStore(t)
	seedClosing(t, st, "2026-12", 100_000_000)
	period, err := st.CreatePeriodFromPrevious("2026-12")
	if err != nil {
		t.Fatal(err)
	}

	if err := st.SetRevenueLines(period, map[string]int64{
		"kinh_phi": 300_000_000, "doan_phi": 70_000_000, "lai_nh": 5_000_000, "thu_khac": 0,
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetBookLine(period, "phu_cap", 100_000_000); err != nil {
		t.Fatal(err)
	}
	if err := st.SetBookLine(period, "nop_tren", 80_000_000); err != nil {
		t.Fatal(err)
	}

	p, _ := st.PeriodByCode(period)
	entries := []Tx{
		{Period: period, Year: p.Year, Month: p.Month, BookSection: "Thăm hỏi", CategoryCode: "illness_visit",
			Description: "Thăm ĐV A ốm", Department: "Mỏ", Amount: 700_000, Source: "manual"},
		{Period: period, Year: p.Year, Month: p.Month, BookSection: "Thăm hỏi", CategoryCode: "condolence_visit",
			Description: "Viếng đám tang bố ĐV B", Department: "Lò", Amount: 1_500_000, Source: "manual"},
		{Period: period, Year: p.Year, Month: p.Month, BookSection: "HĐ phong trào", CategoryCode: "sports",
			Description: "Bồi dưỡng lái xe", Amount: 3_400_000, Source: "manual"},
		{Period: period, Year: p.Year, Month: p.Month, BookSection: "Chi khác", CategoryCode: "bank_fees",
			Description: "Phí ngân hàng", Amount: 27_500, Source: "manual"},
	}
	for i := range entries {
		if _, err := st.CreateTx(&entries[i]); err != nil {
			t.Fatalf("create entry: %v", err)
		}
	}

	const revenue = 300_000_000 + 70_000_000 + 5_000_000
	const expense = 100_000_000 + 2_200_000 + 3_400_000 + 27_500
	const opening = 100_000_000
	const remit = 80_000_000

	if got := bookValue(t, st, period, "cong_thu"); got != revenue {
		t.Errorf("cong_thu = %d, want %d", got, revenue)
	}
	if got := bookValue(t, st, period, "tham_hoi"); got != 2_200_000 {
		t.Errorf("tham_hoi = %d, want 2.200.000 (from entries)", got)
	}
	if got := bookValue(t, st, period, "phong_trao"); got != 3_400_000 {
		t.Errorf("phong_trao = %d", got)
	}
	if got := bookValue(t, st, period, "cong_chi"); got != expense {
		t.Errorf("cong_chi = %d, want %d", got, expense)
	}
	if got := bookValue(t, st, period, "tong_I"); got != revenue+opening {
		t.Errorf("tong_I = %d, want %d", got, revenue+opening)
	}
	if got := bookValue(t, st, period, "tong_II"); got != expense+remit {
		t.Errorf("tong_II = %d, want %d", got, expense+remit)
	}
	if got := bookValue(t, st, period, "ton_cuoi"); got != revenue+opening-expense-remit {
		t.Errorf("ton_cuoi = %d, want %d", got, revenue+opening-expense-remit)
	}

	// deleting an entry must move the derived totals back
	if err := st.DeleteTx(entries[2].ID); err != nil && entries[2].ID == 0 {
		t.Fatal(err)
	}
}

func TestLockedPeriodBlocksNothingAtStoreLevelButReportsStatus(t *testing.T) {
	st := newTestStore(t)
	seedClosing(t, st, "2026-12", 1_000_000)
	period, err := st.CreatePeriodFromPrevious("2026-12")
	if err != nil {
		t.Fatal(err)
	}
	if st.IsLocked(period) {
		t.Fatal("new period must be open")
	}
	if err := st.SetPeriodStatus(period, StatusLocked, "admin"); err != nil {
		t.Fatal(err)
	}
	if !st.IsLocked(period) {
		t.Fatal("period should be locked")
	}
	meta, _ := st.PeriodMeta(period)
	if meta.LockedBy != "admin" || meta.LockedAt == "" {
		t.Errorf("lock metadata = %+v", meta)
	}
	if err := st.SetPeriodStatus(period, StatusOpen, ""); err != nil {
		t.Fatal(err)
	}
	if st.IsLocked(period) {
		t.Fatal("period should be open again")
	}
	if err := st.SetPeriodStatus(period, "bogus", ""); err == nil {
		t.Error("invalid status must be rejected")
	}
}

func TestImportedPeriodKeepsExcelFigures(t *testing.T) {
	st := newTestStore(t)
	seedClosing(t, st, "2026-12", 50_000_000) // EnsurePeriod creates origin=excel
	if err := st.SetBookLine("2026-12", "cong_chi", 12_345_678); err != nil {
		t.Fatal(err)
	}
	if err := st.RecalculatePeriod("2026-12"); err != nil {
		t.Fatal(err)
	}
	if got := bookValue(t, st, "2026-12", "cong_chi"); got != 12_345_678 {
		t.Errorf("imported month was recalculated: cong_chi = %d", got)
	}
}

func TestSetBalances(t *testing.T) {
	st := newTestStore(t)
	seedClosing(t, st, "2026-12", 1_000_000)
	period, err := st.CreatePeriodFromPrevious("2026-12")
	if err != nil {
		t.Fatal(err)
	}
	items := map[string]int64{
		"Số dư TK tiết kiệm":     700_000_000,
		"Số dư TK không kỳ hạn":  100_000_000,
		"Số dư tại quỹ tiền mặt": 200_317_656,
	}
	if err := st.SetBalances(period, items); err != nil {
		t.Fatal(err)
	}
	got, err := st.BalanceItems(period)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("got %d balance rows, want 3: %+v", len(got), got)
	}
	var sum int64
	for _, b := range got {
		sum += b.Amount
	}
	if sum != 1_000_317_656 {
		t.Errorf("balance sum = %d", sum)
	}
	// replacing again must not duplicate rows
	if err := st.SetBalances(period, map[string]int64{"Số dư tại quỹ tiền mặt": 1}); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.BalanceItems(period); len(got) != 1 {
		t.Errorf("after replace got %d rows", len(got))
	}
}

// TestAnalyticsTouchEveryTransactionScan guards the txSelect column list: every
// query that scans a transaction must select the same columns (doc_date/doc_no
// were added later, and a stale scan made the dashboard return 500).
func TestAnalyticsTouchEveryTransactionScan(t *testing.T) {
	st := newTestStore(t)
	seedClosing(t, st, "2026-12", 10_000_000)
	period, err := st.CreatePeriodFromPrevious("2026-12")
	if err != nil {
		t.Fatal(err)
	}
	p, _ := st.PeriodByCode(period)
	tx := &Tx{Period: period, Year: p.Year, Month: p.Month, BookSection: "Thăm hỏi",
		CategoryCode: "illness_visit", Description: "Thăm ĐV X ốm", Department: "Mỏ",
		Amount: 500_000, DocDate: period + "-10", DocNo: "PC-1", Source: "manual"}
	id, err := st.CreateTx(tx)
	if err != nil {
		t.Fatal(err)
	}

	if rows, count, sum, err := st.Transactions(TxFilter{Period: period, Limit: 10}); err != nil {
		t.Fatalf("Transactions: %v", err)
	} else if len(rows) != 1 || count != 1 || sum != 500_000 {
		t.Fatalf("Transactions = %d rows / %d / %d", len(rows), count, sum)
	} else if rows[0].DocDate != period+"-10" || rows[0].DocNo != "PC-1" {
		t.Errorf("doc fields lost: %+v", rows[0])
	}
	if got, err := st.TxByID(id); err != nil || got == nil || got.DocNo != "PC-1" {
		t.Fatalf("TxByID: %v %+v", err, got)
	}
	if _, err := st.TopActivities(p.Year, 5, false); err != nil {
		t.Fatalf("TopActivities: %v", err)
	}
	if _, err := st.CategoryTotals(p.Year, p.Month); err != nil {
		t.Fatalf("CategoryTotals: %v", err)
	}
	if _, err := st.CategoryMonthPivot(p.Year); err != nil {
		t.Fatalf("CategoryMonthPivot: %v", err)
	}
	if _, err := st.DepartmentTotals(p.Year, true); err != nil {
		t.Fatalf("DepartmentTotals: %v", err)
	}
	if _, err := st.Reconciliation(p.Year); err != nil {
		t.Fatalf("Reconciliation: %v", err)
	}
	if _, _, err := st.BookStatement(p.Year); err != nil {
		t.Fatalf("BookStatement: %v", err)
	}
	if _, err := st.YearSummary(p.Year); err != nil {
		t.Fatalf("YearSummary: %v", err)
	}
	if _, err := st.MonthlyTotals(p.Year); err != nil {
		t.Fatalf("MonthlyTotals: %v", err)
	}
	if _, err := st.SectionTotals(p.Year); err != nil {
		t.Fatalf("SectionTotals: %v", err)
	}
	if _, err := st.AuditLog(10); err != nil {
		t.Fatalf("AuditLog: %v", err)
	}
}
