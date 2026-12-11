package web

import (
	"fmt"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"congdoan/internal/store"
)

// ---------------------------------------------------------------- quit

func (s *Server) handleQuitPage(w http.ResponseWriter, r *http.Request) {
	p := s.basePage(r, "quit", "Tắt ứng dụng")
	s.render(w, "quit.html", &quitView{page: p, Stopped: false})
}

func (s *Server) handleQuit(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	isAPI := strings.HasPrefix(r.URL.Path, "/api/")
	if s.quit == nil {
		if isAPI {
			s.writeJSON(w, 409, map[string]string{"error": "không có tiến trình để dừng"})
			return
		}
		s.renderError(w, r, http.StatusConflict, "Không có tiến trình nào để dừng.")
		return
	}
	if isAPI {
		s.writeJSON(w, 200, map[string]string{"status": "stopping"})
	} else {
		p := s.basePage(r, "quit", "Tắt ứng dụng")
		s.render(w, "quit.html", &quitView{page: p, Stopped: true})
	}
	log.Printf("nhận yêu cầu tắt ứng dụng từ %s", r.RemoteAddr)
	sess := s.session(r)
	s.store.Audit(store.AuditEntry{Actor: auditActor(sess), Role: auditRole(sess),
		Action: "app.quit", IP: clientIP(r), Status: "ok"})
	s.quit()
}

// ---------------------------------------------------------------- helpers

func templateFuncs() template.FuncMap {
	return template.FuncMap{
		"vnd":   vnd,
		"vndS":  vndSigned,
		"short": shortVND,
		"pct":   pct,
		"num":   func(f float64) string { return strconv.FormatFloat(f, 'f', 2, 64) },
		"rate":  func(f float64) string { return strconv.FormatFloat(f*100, 'f', 2, 64) + "%" },
		"add":   func(a, b int64) int64 { return a + b },
		"addi":  func(a, b int) int { return a + b },
		"sub":   func(a, b int64) int64 { return a - b },
		"mul":   func(a int64, b float64) int64 { return int64(float64(a) * b) },
		"abs64": func(a int64) int64 {
			if a < 0 {
				return -a
			}
			return a
		},
		"div": func(a, b int64) float64 {
			if b == 0 {
				return 0
			}
			return float64(a) / float64(b)
		},
		"month":  monthLabelShort,
		"period": periodLabel,
		"pctOf":  pctOf,
		"initial": func(s string) string {
			r := []rune(strings.TrimSpace(s))
			if len(r) == 0 {
				return "?"
			}
			return strings.ToUpper(string(r[0]))
		},
		"urlWith":   urlWith,
		"itoa":      func(i int) string { return strconv.Itoa(i) },
		"hasPrefix": strings.HasPrefix,
		"seq":       seq,
		"lower":     strings.ToLower,
		"contains":  strings.Contains,
		"headerTotal": func(m map[string]int64) int64 {
			var s int64
			for _, v := range m {
				s += v
			}
			return s
		},
	}
}

func vnd(v int64) string {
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
		return "−" + out
	}
	return out
}

func vndSigned(v int64) string {
	if v > 0 {
		return "+" + vnd(v)
	}
	if v < 0 {
		return "−" + vnd(-v)
	}
	return "0"
}

// pct returns a 0..100 integer for bar widths.
func pctOf(v, max int64) int {
	if max == 0 {
		return 0
	}
	p := int(float64(v) / float64(max) * 100)
	if p > 100 {
		p = 100
	}
	if p < 0 && v != 0 {
		p = 1
	}
	return p
}

func pct(a, b int64) float64 {
	if b == 0 {
		return 0
	}
	return float64(a) / float64(b) * 100
}

func periodLabel(period string) string {
	t, err := time.Parse("2006-01", period)
	if err != nil {
		return period
	}
	return fmt.Sprintf("T%02d/%d", int(t.Month()), t.Year())
}

func monthLabelShort(period string) string {
	t, err := time.Parse("2006-01", period)
	if err != nil {
		return period
	}
	return fmt.Sprintf("T%d", int(t.Month()))
}

func urlWith(q url.Values, kv ...any) string {
	n := url.Values{}
	for k, v := range q {
		for _, item := range v {
			n.Add(k, item)
		}
	}
	for i := 0; i+1 < len(kv); i += 2 {
		key := fmt.Sprint(kv[i])
		val := fmt.Sprint(kv[i+1])
		if val == "" {
			n.Del(key)
			continue
		}
		n.Set(key, val)
	}
	if enc := n.Encode(); enc != "" {
		return "?" + enc
	}
	return ""
}

func seq(from, to int) []int {
	var out []int
	for i := from; i <= to; i++ {
		out = append(out, i)
	}
	return out
}

// ---------------------------------------------------------------- page base

type page struct {
	Title   string
	Year    int
	Years   []int
	Nav     string
	Path    string
	Query   url.Values
	Msg     string
	Err     string
	DataDir string
	DBPath  string
	Version string
	Port    int
	Desktop bool

	User       *Session
	Anon       bool
	CanWrite   bool
	IsAdmin    bool
	NoAuth     bool
	RequireMFA bool
}

// ---------------------------------------------------------------- dashboard

type dashboardView struct {
	page
	YT         *store.YearTotals
	Months     []store.MonthTotal
	Chart      template.HTML
	Labels     []string
	Cats       []store.CategoryTotal
	MaxCat     int64
	Sections   []store.SectionTotal
	SectionMax int64
	Depts      []store.DeptTotal
	MaxDept    int64
	Top        []store.Tx
	Reconcile  []store.ReconcileRow
	BadRecon   int
	Balances   []store.BalanceItem
	CareTypes  []store.CategoryTotal
	MaxCare    int64
	Periods    []store.Period
}

func (s *Server) buildDashboard(year int, p page) (*dashboardView, error) {
	yt, err := s.store.YearSummary(year)
	if err != nil {
		return nil, err
	}
	months, err := s.store.MonthlyTotals(year)
	if err != nil {
		return nil, err
	}
	cats, err := s.store.CategoryTotals(year, 0)
	if err != nil {
		return nil, err
	}
	sections, err := s.store.SectionTotals(year)
	if err != nil {
		return nil, err
	}
	depts, err := s.store.DepartmentTotals(year, true)
	if err != nil {
		return nil, err
	}
	top, err := s.store.TopActivities(year, 12, false)
	if err != nil {
		return nil, err
	}
	rec, err := s.store.Reconciliation(year)
	if err != nil {
		return nil, err
	}
	periods, err := s.store.Periods(year)
	if err != nil {
		return nil, err
	}

	v := &dashboardView{page: p, YT: yt, Months: months, Cats: cats,
		Sections: sections, Depts: depts, Top: top, Reconcile: rec, Periods: periods}
	v.Balances = s.lastBalances(months)
	for _, m := range months {
		v.Labels = append(v.Labels, monthLabelShort(m.Period))
	}
	var rev, exp []int64
	for _, m := range months {
		rev = append(rev, m.Revenue)
		exp = append(exp, m.BookExpenditure)
	}
	v.Chart = GroupedBarChart(v.Labels, []ChartSeries{
		{Name: "Thu", Color: "#2f855a", Values: rev},
		{Name: "Chi", Color: "#c05621", Values: exp},
	}, 280)

	for _, c := range cats {
		if c.Amount > v.MaxCat {
			v.MaxCat = c.Amount
		}
		if c.Gift {
			v.CareTypes = append(v.CareTypes, c)
			if c.Amount > v.MaxCare {
				v.MaxCare = c.Amount
			}
		}
	}
	sort.Slice(v.CareTypes, func(i, j int) bool { return v.CareTypes[i].Amount > v.CareTypes[j].Amount })
	for _, sec := range sections {
		if sec.Amount > v.SectionMax {
			v.SectionMax = sec.Amount
		}
	}
	for _, d := range depts {
		if d.Amount > v.MaxDept {
			v.MaxDept = d.Amount
		}
	}
	for _, r := range rec {
		if r.Diff != 0 {
			v.BadRecon++
		}
	}
	return v, nil
}

func (s *Server) lastBalances(months []store.MonthTotal) []store.BalanceItem {
	if len(months) == 0 {
		return nil
	}
	items, _ := s.store.BalanceItems(months[len(months)-1].Period)
	return items
}

// ---------------------------------------------------------------- BCTC (summary)

type bctcRow = store.BookStatementRow

type bctcBlock struct {
	Code  string
	Title string
	Rows  []bctcRow
}

type bctcView struct {
	page
	Months     []store.MonthTotal
	Lines      []store.SummaryLine
	Rows       []bctcRow
	Blocks     []bctcBlock
	YT         *store.YearTotals
	Reconcile  []store.ReconcileRow
	BadRecon   int
	Balances   []store.BalanceItem
	Derived    []string
	DetailSums map[string]int64
	BookLines  []store.BookLine
	Periods    []store.Period
}

func (s *Server) buildBCTC(year int, p page) (*bctcView, error) {
	months, err := s.store.MonthlyTotals(year)
	if err != nil {
		return nil, err
	}
	rows, derived, err := s.store.BookStatement(year)
	if err != nil {
		return nil, err
	}
	yt, err := s.store.YearSummary(year)
	if err != nil {
		return nil, err
	}
	rec, err := s.store.Reconciliation(year)
	if err != nil {
		return nil, err
	}

	v := &bctcView{page: p, Months: months, Rows: rows, YT: yt, Reconcile: rec,
		DetailSums: map[string]int64{}, BookLines: store.BookLines, Derived: derived}
	if v.Periods, err = s.store.Periods(year); err != nil {
		return nil, err
	}
	for _, r := range rec {
		if r.Diff != 0 {
			v.BadRecon++
		}
	}
	for _, m := range months {
		v.DetailSums[m.Period] = m.DetailExpenditure
	}
	v.Balances = s.lastBalances(months)

	blocks := []bctcBlock{
		{Code: "I", Title: "I. PHẦN THU"},
		{Code: "II", Title: "II. PHẦN CHI"},
		{Code: "III", Title: "III. SỐ DƯ"},
	}
	for _, r := range v.Rows {
		for i := range blocks {
			if blocks[i].Code == r.Block {
				blocks[i].Rows = append(blocks[i].Rows, r)
			}
		}
	}
	v.Blocks = blocks
	return v, nil
}

// ---------------------------------------------------------------- monthly report

type monthSection struct {
	Name   string
	Items  []store.Tx
	Detail int64
	Book   int64
	Diff   int64
}

type monthlyView struct {
	page
	P          *store.Period
	Prev, Next string
	Sections   []monthSection
	Lines      []store.SummaryLine
	Balances   []store.BalanceItem
	Deposits   []store.Deposit
	GiftCases  int
	GiftAmount int64
	Depts      int
	Opening    int64
	Closing    int64
	Revenue    int64
	Expense    int64
	Remittance int64
	TotalOut   int64

	// workflow (app-only bookkeeping)
	Meta       store.PeriodInfo
	IsLocked   bool
	IsApp      bool
	NextCode   string
	Rev        map[string]int64
	Other      map[string]int64
	BalancesIn []balanceInput
	BalanceSum int64
	BalanceOK  bool
	Categories []store.Category
}

type balanceInput struct {
	Field  string
	Label  string
	Amount int64
}

func (s *Server) buildMonthly(period string, p page) (*monthlyView, error) {
	per, err := s.store.PeriodByCode(period)
	if err != nil {
		return nil, err
	}
	if per == nil {
		return nil, fmt.Errorf("kỳ %s không tồn tại", period)
	}
	lines, err := s.store.SummaryLines(per.Year)
	if err != nil {
		return nil, err
	}
	var perLines []store.SummaryLine
	for _, l := range lines {
		if l.Period == period {
			perLines = append(perLines, l)
		}
	}
	bookBy := map[string]int64{}
	for _, l := range perLines {
		bookBy[l.LineCode] = l.Amount
	}

	v := &monthlyView{page: p, P: per, Lines: perLines}

	meta, err := s.store.PeriodMeta(period)
	if err != nil {
		return nil, err
	}
	v.Meta = meta
	v.IsLocked = meta.Status == store.StatusLocked
	v.IsApp = meta.Origin == store.OriginApp
	if nextCode, _, err := store.NextPeriodCode(period); err == nil {
		if existing, _ := s.store.PeriodByCode(nextCode); existing == nil {
			v.NextCode = nextCode
		}
	}
	if cats, err := s.store.Categories(); err == nil {
		v.Categories = cats
	}
	v.Rev = map[string]int64{
		"kinh_phi": bookBy["kinh_phi"], "doan_phi": bookBy["doan_phi"],
		"lai_nh": bookBy["lai_nh"], "thu_khac": bookBy["thu_khac"],
	}
	v.Other = map[string]int64{"phu_cap": bookBy["phu_cap"], "nop_tren": bookBy["nop_tren"]}
	v.Opening = bookBy["ton_ky"]
	v.Closing = bookBy["ton_cuoi"]
	v.Revenue = bookBy["kinh_phi"] + bookBy["doan_phi"] + bookBy["lai_nh"] + bookBy["thu_khac"]
	v.Expense = bookBy["phu_cap"] + bookBy["hanh_chinh"] + bookBy["phong_trao"] + bookBy["tham_hoi"] + bookBy["chi_khac"]
	v.Remittance = bookBy["nop_tren"]
	v.TotalOut = v.Expense + v.Remittance

	bookForSection := map[string]int64{
		"Thăm hỏi":      bookBy["tham_hoi"],
		"HĐ phong trào": bookBy["phong_trao"],
		"Hành chính":    bookBy["hanh_chinh"],
		"Chi khác":      bookBy["chi_khac"],
	}
	for _, section := range []string{"Thăm hỏi", "HĐ phong trào", "Hành chính", "Chi khác"} {
		items, _, _, err := s.store.Transactions(store.TxFilter{
			Period: period, Section: section, Limit: 1000, Sort: "amount_desc"})
		if err != nil {
			return nil, err
		}
		var detail int64
		for _, it := range items {
			detail += it.Amount
		}
		v.Sections = append(v.Sections, monthSection{Name: section, Items: items, Detail: detail,
			Book: bookForSection[section], Diff: detail - bookForSection[section]})
	}

	cats, err := s.store.CategoryTotals(per.Year, per.Month)
	if err != nil {
		return nil, err
	}
	for _, c := range cats {
		if c.Gift {
			v.GiftCases += c.ItemCount
			v.GiftAmount += c.Amount
		}
	}
	if v.Balances, err = s.store.BalanceItems(period); err != nil {
		return nil, err
	}
	byLabel := map[string]int64{}
	for _, b := range v.Balances {
		byLabel[b.Label] = b.Amount
		v.BalanceSum += b.Amount
	}
	for _, in := range []balanceInput{
		{"savings", "Số dư TK tiết kiệm", byLabel["Số dư TK tiết kiệm"]},
		{"current", "Số dư TK không kỳ hạn", byLabel["Số dư TK không kỳ hạn"]},
		{"cash", "Số dư tại quỹ tiền mặt", byLabel["Số dư tại quỹ tiền mặt"]},
	} {
		v.BalancesIn = append(v.BalancesIn, in)
	}
	v.BalanceOK = len(v.Balances) > 0 && v.BalanceSum == v.Closing
	if v.Deposits, err = s.store.Deposits(0); err != nil {
		return nil, err
	}
	var dep []store.Deposit
	for _, d := range v.Deposits {
		if d.Period == period {
			dep = append(dep, d)
		}
	}
	v.Deposits = dep

	// previous / next month navigation
	all, err := s.store.Periods(0)
	if err != nil {
		return nil, err
	}
	order := make([]string, 0, len(all))
	for i := len(all) - 1; i >= 0; i-- {
		order = append(order, all[i].Period)
	}
	for i, code := range order {
		if code == period {
			if i > 0 {
				v.Prev = order[i-1]
			}
			if i+1 < len(order) {
				v.Next = order[i+1]
			}
			break
		}
	}
	if v.Depts, err = s.countDepts(period); err != nil {
		return nil, err
	}
	return v, nil
}

func (s *Server) countDepts(period string) (int, error) {
	var n int
	err := s.store.DB().QueryRow(`SELECT COUNT(DISTINCT COALESCE(NULLIF(TRIM(department),''),'-'))
		FROM transactions WHERE period = ?`, period).Scan(&n)
	return n, err
}

// ---------------------------------------------------------------- activities

type activitiesView struct {
	page
	Filter      store.TxFilter
	Rows        []store.Tx
	Total       int
	Sum         int64
	Page        int
	Pages       int
	Categories  []store.Category
	Sections    []string
	Departments []string
	MaxAmount   int64
	Sort        string
	Periods     []store.Period
}

func (s *Server) buildActivities(f store.TxFilter, pageNo int, p page) (*activitiesView, error) {
	if f.Limit <= 0 {
		f.Limit = 50
	}
	f.Offset = (pageNo - 1) * f.Limit
	rows, total, sum, err := s.store.Transactions(f)
	if err != nil {
		return nil, err
	}
	cats, err := s.store.Categories()
	if err != nil {
		return nil, err
	}
	depts, err := s.store.Departments(f.Year)
	if err != nil {
		return nil, err
	}
	periods, err := s.store.Periods(f.Year)
	if err != nil {
		return nil, err
	}
	v := &activitiesView{page: p, Filter: f, Rows: rows, Total: total, Sum: sum,
		Page: pageNo, Categories: cats, Departments: depts,
		Sections: []string{"Thăm hỏi", "HĐ phong trào", "Hành chính", "Chi khác"},
		Sort:     f.Sort, Periods: periods}
	v.Pages = (total + f.Limit - 1) / f.Limit
	if v.Pages == 0 {
		v.Pages = 1
	}
	for _, r := range rows {
		if r.Amount > v.MaxAmount {
			v.MaxAmount = r.Amount
		}
	}
	return v, nil
}

// ---------------------------------------------------------------- activity forms

// activityDetailView shows one line item with its edit form.
type activityDetailView struct {
	page
	Tx         *store.Tx
	Categories []store.Category
	Periods    []store.Period
	Sections   []string
}

// activityFormView creates a new line item.
type activityFormView struct {
	page
	IsNew      bool
	Tx         store.Tx
	Categories []store.Category
	Periods    []store.Period
}

// ---------------------------------------------------------------- savings

type savingsBlock struct {
	Year      int
	Rows      []store.Deposit
	Interest  float64
	Principal int64
}

type savingsView struct {
	page
	FilterYear     int
	Blocks         []savingsBlock
	TotalInterest  float64
	TotalPrincipal int64
	Rows           int
}

func (s *Server) buildSavings(year int, p page) (*savingsView, error) {
	deps, err := s.store.Deposits(year)
	if err != nil {
		return nil, err
	}
	v := &savingsView{page: p, FilterYear: year}
	byYear := map[int]*savingsBlock{}
	var order []int
	for _, d := range deps {
		b := byYear[d.YearGroup]
		if b == nil {
			b = &savingsBlock{Year: d.YearGroup}
			byYear[d.YearGroup] = b
			order = append(order, d.YearGroup)
		}
		b.Rows = append(b.Rows, d)
		b.Interest += d.Interest
		b.Principal += d.Principal
		v.TotalInterest += d.Interest
		if d.Principal > v.TotalPrincipal {
			v.TotalPrincipal = d.Principal
		}
		v.Rows++
	}
	sort.Sort(sort.Reverse(sort.IntSlice(order)))
	for _, y := range order {
		v.Blocks = append(v.Blocks, *byYear[y])
	}
	return v, nil
}

// quitView renders the shutdown confirmation / farewell page.
type quitView struct {
	page
	Stopped bool
}

// ---------------------------------------------------------------- import page

type importView struct {
	page
	Results    []importResultRow
	Logs       []store.ImportLog
	Periods    []store.Period
	Scanned    bool
	ScannedAt  string
	Found      int
	Imported   int
	Skipped    int
	Failed     int
	LedgersDir string
}

type importResultRow struct {
	File       string
	Period     string
	Status     string
	Message    string
	TxCount    int
	Lines      int
	Deposits   int
	Warnings   []string
	ManualLost int
	Diffs      map[string]int64
	DiffTotal  int64
}
