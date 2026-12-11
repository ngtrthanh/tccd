package store

import (
	"sort"
)

// MonthTotal is the consolidated picture of one month.
type MonthTotal struct {
	Period            string `json:"period"`
	Year              int    `json:"year"`
	Month             int    `json:"month"`
	KinhPhi           int64  `json:"kinh_phi"`
	DoanPhi           int64  `json:"doan_phi"`
	LaiNH             int64  `json:"lai_nh"`
	ThuKhac           int64  `json:"thu_khac"`
	Revenue           int64  `json:"revenue"`
	PhuCap            int64  `json:"phu_cap"`
	HanhChinh         int64  `json:"hanh_chinh"`
	PhongTrao         int64  `json:"phong_trao"`
	ThamHoi           int64  `json:"tham_hoi"`
	ChiKhac           int64  `json:"chi_khac"`
	BookExpenditure   int64  `json:"book_expenditure"`
	DetailExpenditure int64  `json:"detail_expenditure"`
	Opening           int64  `json:"opening"`
	Closing           int64  `json:"closing"`
	Remittance        int64  `json:"remittance"`
	TxCount           int    `json:"tx_count"`
	HasBook           bool   `json:"has_book"`
}

// MonthlyTotals builds the 12-month picture for a year. Book figures come from
// the ledger summary lines; detail figures from imported line items.
func (s *Store) MonthlyTotals(year int) ([]MonthTotal, error) {
	periods, err := s.Periods(year)
	if err != nil {
		return nil, err
	}
	lines, err := s.SummaryLines(year)
	if err != nil {
		return nil, err
	}
	type detail struct {
		amount int64
		count  int
	}
	detailByPeriod := map[string]map[string]detail{}
	rows, err := s.db.Query(`SELECT period, book_section, SUM(amount), COUNT(*)
		FROM transactions WHERE year = ? GROUP BY period, book_section`, year)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var period, section string
		var amount int64
		var count int
		if err := rows.Scan(&period, &section, &amount, &count); err != nil {
			rows.Close()
			return nil, err
		}
		if detailByPeriod[period] == nil {
			detailByPeriod[period] = map[string]detail{}
		}
		detailByPeriod[period][section] = detail{amount, count}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	lineIndex := map[string]map[string]SummaryLine{}
	for _, l := range lines {
		if lineIndex[l.Period] == nil {
			lineIndex[l.Period] = map[string]SummaryLine{}
		}
		lineIndex[l.Period][l.LineCode] = l
	}

	sort.Slice(periods, func(i, j int) bool { return periods[i].Month < periods[j].Month })
	out := make([]MonthTotal, 0, len(periods))
	for _, p := range periods {
		idx := lineIndex[p.Period]
		mt := MonthTotal{Period: p.Period, Year: p.Year, Month: p.Month,
			Opening: p.OpeningBalance, Closing: p.ClosingBalance, Remittance: p.Remittance}
		get := func(code string) int64 {
			if l, ok := idx[code]; ok {
				return l.Amount
			}
			return 0
		}
		mt.KinhPhi, mt.DoanPhi = get("kinh_phi"), get("doan_phi")
		mt.LaiNH, mt.ThuKhac = get("lai_nh"), get("thu_khac")
		mt.PhuCap, mt.HanhChinh = get("phu_cap"), get("hanh_chinh")
		mt.PhongTrao, mt.ThamHoi, mt.ChiKhac = get("phong_trao"), get("tham_hoi"), get("chi_khac")
		mt.HasBook = len(idx) > 0
		if mt.HasBook {
			mt.Revenue = mt.KinhPhi + mt.DoanPhi + mt.LaiNH + mt.ThuKhac
			mt.BookExpenditure = mt.PhuCap + mt.HanhChinh + mt.PhongTrao + mt.ThamHoi + mt.ChiKhac
		}
		for _, d := range detailByPeriod[p.Period] {
			mt.DetailExpenditure += d.amount
			mt.TxCount += d.count
		}
		if mt.Opening == 0 && mt.Closing == 0 && !mt.HasBook {
			mt.Opening, mt.Closing = p.OpeningBalance, p.ClosingBalance
		}
		if mt.TxCount == 0 {
			mt.TxCount = p.TxCount
		}
		out = append(out, mt)
	}
	return out, nil
}

// YearTotals aggregates the whole year.
type YearTotals struct {
	Year        int    `json:"year"`
	Revenue     int64  `json:"revenue"`
	KinhPhi     int64  `json:"kinh_phi"`
	DoanPhi     int64  `json:"doan_phi"`
	LaiNH       int64  `json:"lai_nh"`
	ThuKhac     int64  `json:"thu_khac"`
	Expenditure int64  `json:"expenditure"`
	PhuCap      int64  `json:"phu_cap"`
	HanhChinh   int64  `json:"hanh_chinh"`
	PhongTrao   int64  `json:"phong_trao"`
	ThamHoi     int64  `json:"tham_hoi"`
	ChiKhac     int64  `json:"chi_khac"`
	DetailTotal int64  `json:"detail_total"`
	Remittance  int64  `json:"remittance"`
	TotalOut    int64  `json:"total_out"`
	Opening     int64  `json:"opening"`
	Closing     int64  `json:"closing"`
	Months      int    `json:"months"`
	TxCount     int    `json:"tx_count"`
	CareAmount  int64  `json:"care_amount"`
	CareCases   int    `json:"care_cases"`
	Departments int    `json:"departments"`
	LastMonth   string `json:"last_month"`
	FirstMonth  string `json:"first_month"`
}

// YearSummary aggregates months + care statistics.
func (s *Store) YearSummary(year int) (*YearTotals, error) {
	months, err := s.MonthlyTotals(year)
	if err != nil {
		return nil, err
	}
	yt := &YearTotals{Year: year}
	for _, m := range months {
		yt.Revenue += m.Revenue
		yt.KinhPhi += m.KinhPhi
		yt.DoanPhi += m.DoanPhi
		yt.LaiNH += m.LaiNH
		yt.ThuKhac += m.ThuKhac
		yt.Expenditure += m.BookExpenditure
		yt.PhuCap += m.PhuCap
		yt.HanhChinh += m.HanhChinh
		yt.PhongTrao += m.PhongTrao
		yt.ThamHoi += m.ThamHoi
		yt.ChiKhac += m.ChiKhac
		yt.DetailTotal += m.DetailExpenditure
		yt.Remittance += m.Remittance
		yt.TxCount += m.TxCount
		if yt.FirstMonth == "" {
			yt.FirstMonth = m.Period
			yt.Opening = m.Opening
		}
		yt.LastMonth = m.Period
		yt.Closing = m.Closing
	}
	yt.Months = len(months)
	yt.TotalOut = yt.Expenditure + yt.Remittance

	var cases int
	if err := s.db.QueryRow(`SELECT COUNT(*), COALESCE(SUM(t.amount),0), COUNT(DISTINCT t.department)
		FROM transactions t JOIN categories c ON c.code = t.category_code
		WHERE t.year = ? AND c.gift = 1`, year).Scan(&cases, &yt.CareAmount, &yt.Departments); err != nil {
		return nil, err
	}
	yt.CareCases = cases
	return yt, nil
}

// BookStatementRow is one line of the official fund statement, with monthly
// values and a year-to-date figure that makes sense for its kind (flow vs stock).
type BookStatementRow struct {
	Code    string           `json:"line_code"`
	Label   string           `json:"label"`
	Block   string           `json:"block"`
	Kind    string           `json:"kind"`
	Bold    bool             `json:"bold"`
	Values  map[string]int64 `json:"values"`
	YTD     int64            `json:"ytd"`
	Derived map[string]bool  `json:"derived,omitempty"`
}

// BookStatement builds the fund statement for a year. Months that have imported
// line items but no ledger summary are derived from the detail sections.
func (s *Store) BookStatement(year int) ([]BookStatementRow, []string, error) {
	months, err := s.MonthlyTotals(year)
	if err != nil {
		return nil, nil, err
	}
	lines, err := s.SummaryLines(year)
	if err != nil {
		return nil, nil, err
	}
	idx := map[string]map[string]int64{}
	for _, l := range lines {
		if idx[l.LineCode] == nil {
			idx[l.LineCode] = map[string]int64{}
		}
		idx[l.LineCode][l.Period] = l.Amount
	}
	derivedSet := map[string]bool{}
	for _, m := range months {
		if m.HasBook || m.TxCount == 0 {
			continue
		}
		derivedSet[m.Period] = true
		put := func(code string, v int64) {
			if idx[code] == nil {
				idx[code] = map[string]int64{}
			}
			idx[code][m.Period] = v
		}
		put("tham_hoi", m.ThamHoi)
		put("phong_trao", m.PhongTrao)
		put("hanh_chinh", m.HanhChinh)
		put("chi_khac", m.ChiKhac)
		put("cong_chi", m.BookExpenditure)
		put("tong_II", m.BookExpenditure)
		put("ton_ky", m.Opening)
		put("tong_I", m.Revenue+m.Opening)
		put("ton_cuoi", m.Closing)
	}
	var derived []string
	for p := range derivedSet {
		derived = append(derived, p)
	}
	sort.Strings(derived)

	// flow totals used for the year-to-date column
	flows := map[string]int64{}
	for _, code := range []string{"cong_thu", "cong_chi", "nop_tren"} {
		for _, m := range months {
			flows[code] += idx[code][m.Period]
		}
	}
	firstNonZero := func(code string) int64 {
		for _, m := range months {
			if v := idx[code][m.Period]; v != 0 {
				return v
			}
		}
		return 0
	}
	lastNonZero := func(code string) int64 {
		var out int64
		for _, m := range months {
			if v := idx[code][m.Period]; v != 0 {
				out = v
			}
		}
		return out
	}

	out := make([]BookStatementRow, 0, len(BookLines))
	for _, bl := range BookLines {
		row := BookStatementRow{Code: bl.Code, Label: bl.Label, Block: bl.Block,
			Kind: bl.Kind, Bold: bl.Bold, Values: map[string]int64{}, Derived: map[string]bool{}}
		for _, m := range months {
			v := idx[bl.Code][m.Period]
			row.Values[m.Period] = v
			row.YTD += v
			if derivedSet[m.Period] && v != 0 {
				row.Derived[m.Period] = true
			}
		}
		// rows rebuilt from the detail sheets (old .xls with formula totals)
		for _, l := range lines {
			if l.LineCode == bl.Code && l.Source == "derived" {
				row.Derived[l.Period] = true
			}
		}
		switch bl.Code {
		case "ton_ky": // opening balance: stock, not a flow
			row.YTD = firstNonZero("ton_ky")
		case "ton_cuoi": // closing balance: stock
			row.YTD = lastNonZero("ton_cuoi")
		case "tong_I":
			row.YTD = flows["cong_thu"] + firstNonZero("ton_ky")
		case "tong_II":
			row.YTD = flows["cong_chi"] + flows["nop_tren"]
		}
		out = append(out, row)
	}
	return out, derived, nil
}

// CategoryTotal aggregates one activity group.
type CategoryTotal struct {
	Code      string `json:"code"`
	NameVI    string `json:"name_vi"`
	Section   string `json:"section"`
	Gift      bool   `json:"gift"`
	Amount    int64  `json:"amount"`
	ItemCount int    `json:"item_count"`
	Months    []string
}

// CategoryTotals aggregates activity groups for a year.
func (s *Store) CategoryTotals(year, month int) ([]CategoryTotal, error) {
	q := `SELECT t.category_code, c.name_vi, c.book_section, c.gift,
			SUM(t.amount), COUNT(*), GROUP_CONCAT(DISTINCT t.period)
		FROM transactions t LEFT JOIN categories c ON c.code = t.category_code
		WHERE t.year = ?`
	args := []any{year}
	if month > 0 {
		q += ` AND t.month = ?`
		args = append(args, month)
	}
	q += ` GROUP BY t.category_code ORDER BY SUM(t.amount) DESC`
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CategoryTotal
	for rows.Next() {
		var c CategoryTotal
		var gift int
		var months string
		if err := rows.Scan(&c.Code, &c.NameVI, &c.Section, &gift, &c.Amount,
			&c.ItemCount, &months); err != nil {
			return nil, err
		}
		c.Gift = gift == 1
		c.Months = splitCSV(months)
		out = append(out, c)
	}
	return out, rows.Err()
}

// SectionTotal aggregates a ledger section.
type SectionTotal struct {
	Section   string `json:"section"`
	Amount    int64  `json:"amount"`
	ItemCount int    `json:"item_count"`
}

// SectionTotals aggregates detail by ledger section.
func (s *Store) SectionTotals(year int) ([]SectionTotal, error) {
	rows, err := s.db.Query(`SELECT book_section, SUM(amount), COUNT(*)
		FROM transactions WHERE year = ? GROUP BY book_section`, year)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SectionTotal
	for rows.Next() {
		var st SectionTotal
		if err := rows.Scan(&st.Section, &st.Amount, &st.ItemCount); err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Amount > out[j].Amount })
	return out, rows.Err()
}

// DeptTotal aggregates member-care spending per unit (tổ công đoàn).
type DeptTotal struct {
	Department string `json:"department"`
	Amount     int64  `json:"amount"`
	ItemCount  int    `json:"item_count"`
}

// DepartmentTotals aggregates spending per department.
func (s *Store) DepartmentTotals(year int, giftOnly bool) ([]DeptTotal, error) {
	q := `SELECT COALESCE(NULLIF(TRIM(t.department),''),'(không xác định)'), SUM(t.amount), COUNT(*)
		FROM transactions t LEFT JOIN categories c ON c.code = t.category_code
		WHERE t.year = ?`
	if giftOnly {
		q += ` AND c.gift = 1`
	}
	q += ` GROUP BY 1 ORDER BY SUM(t.amount) DESC`
	rows, err := s.db.Query(q, year)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DeptTotal
	for rows.Next() {
		var d DeptTotal
		if err := rows.Scan(&d.Department, &d.Amount, &d.ItemCount); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// TopActivities returns the largest amounts of the year.
func (s *Store) TopActivities(year, limit int, giftOnly bool) ([]Tx, error) {
	where := " WHERE t.year = ?"
	if giftOnly {
		where += " AND c.gift = 1"
	}
	rows, err := s.db.Query(txSelect+where+" ORDER BY t.amount DESC LIMIT ?", year, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Tx
	for rows.Next() {
		var t Tx
		if err := rows.Scan(&t.ID, &t.Period, &t.Year, &t.Month, &t.BookSection, &t.CategoryCode,
			&t.CategoryName, &t.Description, &t.Department, &t.Amount, &t.Note,
			&t.DocDate, &t.DocNo, &t.SourceRow, &t.Source); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// PivotCell is one value of the category/month matrix.
type PivotCell struct {
	Category string           `json:"category"`
	NameVI   string           `json:"name_vi"`
	Section  string           `json:"section"`
	Values   map[string]int64 `json:"values"`
	Total    int64            `json:"total"`
}

// CategoryMonthPivot builds the category x month matrix for a year.
func (s *Store) CategoryMonthPivot(year int) ([]PivotCell, error) {
	rows, err := s.db.Query(`SELECT t.category_code, c.name_vi, c.book_section, t.period, SUM(t.amount)
		FROM transactions t LEFT JOIN categories c ON c.code = t.category_code
		WHERE t.year = ? GROUP BY t.category_code, t.period`, year)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	index := map[string]*PivotCell{}
	var order []string
	for rows.Next() {
		var code, name, section, period string
		var amount int64
		if err := rows.Scan(&code, &name, &section, &period, &amount); err != nil {
			return nil, err
		}
		cell := index[code]
		if cell == nil {
			cell = &PivotCell{Category: code, NameVI: name, Section: section, Values: map[string]int64{}}
			index[code] = cell
			order = append(order, code)
		}
		cell.Values[period] += amount
		cell.Total += amount
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]PivotCell, 0, len(order))
	for _, code := range order {
		out = append(out, *index[code])
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Total > out[j].Total })
	return out, nil
}

// Departments lists the Tổ CĐ values for filter dropdowns.
func (s *Store) Departments(year int) ([]string, error) {
	q := `SELECT DISTINCT TRIM(department) FROM transactions WHERE department IS NOT NULL
		AND TRIM(department) <> ''`
	args := []any{}
	if year > 0 {
		q += ` AND year = ?`
		args = append(args, year)
	}
	q += ` ORDER BY 1 COLLATE NOCASE`
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// Reconcile compares the sum of imported line items against the book totals.
type ReconcileRow struct {
	Period  string `json:"period"`
	Section string `json:"section"`
	Detail  int64  `json:"detail"`
	Book    int64  `json:"book"`
	Diff    int64  `json:"diff"`
}

// Reconciliation checks every month/section pair.
func (s *Store) Reconciliation(year int) ([]ReconcileRow, error) {
	months, err := s.MonthlyTotals(year)
	if err != nil {
		return nil, err
	}
	type key struct{ period, section string }
	detail := map[key]int64{}
	rows, err := s.db.Query(`SELECT period, book_section, SUM(amount) FROM transactions
		WHERE year = ? GROUP BY period, book_section`, year)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var period, section string
		var amount int64
		if err := rows.Scan(&period, &section, &amount); err != nil {
			rows.Close()
			return nil, err
		}
		detail[key{period, section}] = amount
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	var out []ReconcileRow
	pairs := []struct {
		section, code string
	}{
		{"Thăm hỏi", "tham_hoi"},
		{"HĐ phong trào", "phong_trao"},
		{"Hành chính", "hanh_chinh"},
		{"Chi khác", "chi_khac"},
	}
	for _, m := range months {
		book := map[string]int64{
			"Thăm hỏi": m.ThamHoi, "HĐ phong trào": m.PhongTrao,
			"Hành chính": m.HanhChinh, "Chi khác": m.ChiKhac,
		}
		for _, p := range pairs {
			d := detail[key{m.Period, p.section}]
			out = append(out, ReconcileRow{Period: m.Period, Section: p.section,
				Detail: d, Book: book[p.section], Diff: d - book[p.section]})
		}
	}
	return out, nil
}

func splitCSV(s string) []string {
	if s == "" {
		return nil
	}
	var out []string
	start := 0
	for i := 0; i <= len(s); i++ {
		if i == len(s) || s[i] == ',' {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	sort.Strings(out)
	return out
}
