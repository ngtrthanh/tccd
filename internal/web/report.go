package web

import (
	"fmt"
	"sort"
	"time"

	"congdoan/internal/store"
)

// BuildReport assembles the consolidated JSON activity/finance report for a year.
// It is shared by the /api/report endpoint and the command-line exporter.
func BuildReport(st *store.Store, year int, withLedger bool) (map[string]any, error) {
	yt, err := st.YearSummary(year)
	if err != nil {
		return nil, err
	}
	months, err := st.MonthlyTotals(year)
	if err != nil {
		return nil, err
	}
	periods, err := st.Periods(year)
	if err != nil {
		return nil, err
	}
	cats, err := st.CategoryTotals(year, 0)
	if err != nil {
		return nil, err
	}
	sections, err := st.SectionTotals(year)
	if err != nil {
		return nil, err
	}
	depts, err := st.DepartmentTotals(year, true)
	if err != nil {
		return nil, err
	}
	top, err := st.TopActivities(year, 15, false)
	if err != nil {
		return nil, err
	}
	rec, err := st.Reconciliation(year)
	if err != nil {
		return nil, err
	}
	pivot, err := st.CategoryMonthPivot(year)
	if err != nil {
		return nil, err
	}
	deps, err := st.Deposits(year)
	if err != nil {
		return nil, err
	}
	bookRows, derivedMonths, err := st.BookStatement(year)
	if err != nil {
		return nil, err
	}

	rep := map[string]any{
		"report_meta": map[string]any{
			"title_vi":     fmt.Sprintf("BÁO CÁO HOẠT ĐỘNG CÔNG ĐOÀN NĂM %d", year),
			"title_en":     fmt.Sprintf("%d Trade Union Activity Report", year),
			"organization": "Công đoàn Công ty Xi măng Chinfon (CFC)",
			"year":         year,
			"currency":     "VND",
			"generated_at": time.Now().Format(time.RFC3339),
			"periods":      periodCodes(periods),
			"source_files": periodSourceFiles(periods),
			"method_note_vi": "Số liệu sổ quỹ lấy từ sheet 'Tổng hợp' của từng sổ tháng; " +
				"hoạt động chi tiết lấy từ các sheet 'Thăm hỏi', 'HĐ phong trào', 'Hành chính', 'Chi khác' " +
				"và được phân loại theo từ khóa nội dung.",
		},
		"executive_summary":    yt,
		"months":               months,
		"book_statement":       bookRows,
		"derived_months":       derivedMonths,
		"section_totals":       sections,
		"activity_programs":    cats,
		"department_totals":    depts,
		"top_activities":       top,
		"category_month_pivot": pivot,
		"savings":              deps,
		"reconciliation":       rec,
		"balances":             lastBalancesOf(st, months),
	}
	if withLedger {
		rows, _, _, err := st.Transactions(store.TxFilter{Year: year, Limit: 100000, Sort: "month_asc"})
		if err != nil {
			return nil, err
		}
		rep["activity_ledger"] = rows
	}
	return rep, nil
}

func lastBalancesOf(st *store.Store, months []store.MonthTotal) []store.BalanceItem {
	if len(months) == 0 {
		return nil
	}
	items, _ := st.BalanceItems(months[len(months)-1].Period)
	return items
}

func periodCodes(periods []store.Period) []string {
	out := make([]string, 0, len(periods))
	for _, p := range periods {
		out = append(out, p.Period)
	}
	sort.Strings(out)
	return out
}

func periodSourceFiles(periods []store.Period) []string {
	var out []string
	for _, p := range periods {
		if p.SourceFile != "" {
			out = append(out, p.SourceFile)
		}
	}
	sort.Strings(out)
	return out
}
