package web

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"congdoan/internal/auth"
	"congdoan/internal/importer"
	"congdoan/internal/store"
)

// ---------------------------------------------------------------- helpers

// openPeriod loads the period from the URL and refuses writes to locked months.
func (s *Server) openPeriod(w http.ResponseWriter, r *http.Request) (string, bool) {
	period := r.PathValue("period")
	per, err := s.store.PeriodByCode(period)
	if err != nil || per == nil {
		s.renderError(w, r, http.StatusNotFound, "kỳ "+period+" không tồn tại")
		return "", false
	}
	if s.store.IsLocked(period) {
		msg := "Kỳ " + periodLabel(period) + " đã khoá sổ — mở khoá trước khi sửa (chỉ quản trị)."
		if wantsJSON(r) {
			writeJSONStatus(w, http.StatusConflict, map[string]any{"error": msg, "action": "period_locked"})
		} else {
			s.redirect(w, r, "/monthly/"+period, "err", msg)
		}
		return "", false
	}
	return period, true
}

func (s *Server) auditData(r *http.Request, action, target, detail string) {
	sess := s.session(r)
	s.store.Audit(store.AuditEntry{Actor: auditActor(sess), Role: auditRole(sess),
		Action: action, Target: target, Detail: detail, IP: clientIP(r), Status: "ok"})
}

func (s *Server) backToMonth(w http.ResponseWriter, r *http.Request, period, msg, errMsg string) {
	key, value := "msg", msg
	if errMsg != "" {
		key, value = "err", errMsg
	}
	s.redirect(w, r, "/monthly/"+period, key, value)
}

// ---------------------------------------------------------------- revenue / other lines

// handleMonthRevenue saves the four revenue lines and recomputes the book.
func (s *Server) handleMonthRevenue(w http.ResponseWriter, r *http.Request) {
	if !s.requireWrite(w, r) {
		return
	}
	period, ok := s.openPeriod(w, r)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		s.renderError(w, r, http.StatusBadRequest, err.Error())
		return
	}
	amounts := map[string]int64{}
	for _, code := range []string{"kinh_phi", "doan_phi", "lai_nh", "thu_khac"} {
		v, err := parseMoney(r.FormValue(code))
		if err != nil {
			s.backToMonth(w, r, period, "", "Số tiền không hợp lệ ở dòng "+store.BookLineLabel(code))
			return
		}
		amounts[code] = v
	}
	if err := s.store.SetRevenueLines(period, amounts); err != nil {
		s.backToMonth(w, r, period, "", err.Error())
		return
	}
	s.auditData(r, "month.revenue", period, fmt.Sprintf("kinh phí=%d, đoàn phí=%d, lãi=%d, khác=%d",
		amounts["kinh_phi"], amounts["doan_phi"], amounts["lai_nh"], amounts["thu_khac"]))
	s.backToMonth(w, r, period, "Đã lưu số thu và tính lại sổ quỹ", "")
}

// handleMonthOther saves the expense lines that have no detail entries
// (officer allowance) and the remittance to the upper level.
func (s *Server) handleMonthOther(w http.ResponseWriter, r *http.Request) {
	if !s.requireWrite(w, r) {
		return
	}
	period, ok := s.openPeriod(w, r)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		s.renderError(w, r, http.StatusBadRequest, err.Error())
		return
	}
	for _, code := range []string{"phu_cap", "nop_tren"} {
		if !r.Form.Has(code) {
			continue
		}
		v, err := parseMoney(r.FormValue(code))
		if err != nil {
			s.backToMonth(w, r, period, "", "Số tiền không hợp lệ ở dòng "+store.BookLineLabel(code))
			return
		}
		if err := s.store.SetBookLine(period, code, v); err != nil {
			s.backToMonth(w, r, period, "", err.Error())
			return
		}
	}
	if err := s.store.RecalculatePeriod(period); err != nil {
		s.backToMonth(w, r, period, "", err.Error())
		return
	}
	s.auditData(r, "month.other_lines", period, "phụ cấp / nộp cấp trên")
	s.backToMonth(w, r, period, "Đã lưu phụ cấp và nộp cấp trên", "")
}

// ---------------------------------------------------------------- quick add & bulk

// handleMonthAdd creates one entry from the inline form of a section.
func (s *Server) handleMonthAdd(w http.ResponseWriter, r *http.Request) {
	if !s.requireWrite(w, r) {
		return
	}
	period, ok := s.openPeriod(w, r)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		s.renderError(w, r, http.StatusBadRequest, err.Error())
		return
	}
	tx, err := txFromForm(r, period)
	if err != nil {
		s.backToMonth(w, r, period, "", err.Error())
		return
	}
	if _, err := s.store.CreateTx(tx); err != nil {
		s.backToMonth(w, r, period, "", err.Error())
		return
	}
	s.auditData(r, "tx.create", period, fmt.Sprintf("%s: %d", tx.Description, tx.Amount))
	s.backToMonth(w, r, period, fmt.Sprintf("Đã thêm: %s — %s đ", tx.Description, vnd(tx.Amount)), "")
}

// bulkLine is one parsed line of the bulk-paste box.
type bulkLine struct {
	Description string
	Department  string
	Amount      int64
	DocDate     string
	DocNo       string
}

// parseBulk splits pasted text into entries:
//
//	nội dung | bộ phận | số tiền [| ngày CT | số CT]
//
// Tab, "|" or ";" are accepted as separators (so pasting from Excel works).
func parseBulk(text, period string) ([]bulkLine, []string) {
	var out []bulkLine
	var errs []string
	for i, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(strings.TrimRight(raw, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.FieldsFunc(line, func(r rune) bool {
			return r == '|' || r == '\t' || r == ';'
		})
		for j := range fields {
			fields[j] = strings.TrimSpace(fields[j])
		}
		if len(fields) < 3 {
			if len(fields) == 2 { // "nội dung | số tiền"
				fields = []string{fields[0], "", fields[1]}
			} else {
				errs = append(errs, fmt.Sprintf("dòng %d: cần 'nội dung | bộ phận | số tiền'", i+1))
				continue
			}
		}
		amount, err := parseMoney(fields[2])
		if err != nil || amount == 0 {
			errs = append(errs, fmt.Sprintf("dòng %d: số tiền không hợp lệ (%q)", i+1, fields[2]))
			continue
		}
		bl := bulkLine{Description: fields[0], Department: fields[1], Amount: amount}
		if len(fields) > 3 && fields[3] != "" {
			if !validDate(fields[3], period) {
				errs = append(errs, fmt.Sprintf("dòng %d: ngày chứng từ phải là YYYY-MM-DD trong kỳ", i+1))
				continue
			}
			bl.DocDate = fields[3]
		}
		if len(fields) > 4 {
			bl.DocNo = fields[4]
		}
		out = append(out, bl)
	}
	return out, errs
}

func validDate(s, period string) bool {
	if len(s) < 7 || s[:7] != period {
		return false
	}
	_, err := strconv.Atoi(strings.ReplaceAll(s[5:], "-", ""))
	return err == nil && len(s) == 10 && s[4] == '-'
}

// handleMonthBulk creates many entries at once (one per pasted line).
func (s *Server) handleMonthBulk(w http.ResponseWriter, r *http.Request) {
	if !s.requireWrite(w, r) {
		return
	}
	period, ok := s.openPeriod(w, r)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		s.renderError(w, r, http.StatusBadRequest, err.Error())
		return
	}
	section := r.FormValue("book_section")
	if section == "" {
		section = "HĐ phong trào"
	}
	lines, errs := parseBulk(r.FormValue("bulk"), period)
	if len(errs) > 0 {
		s.backToMonth(w, r, period, "", "Không nhập: "+strings.Join(errs, "; "))
		return
	}
	if len(lines) == 0 {
		s.backToMonth(w, r, period, "", "Không có dòng nào để nhập")
		return
	}
	created := 0
	for _, l := range lines {
		tx := &store.Tx{
			Period: period, BookSection: section,
			CategoryCode: importer.ClassifyBySection(section, l.Description),
			Description:  l.Description, Department: l.Department, Amount: l.Amount,
			DocDate: l.DocDate, DocNo: l.DocNo, Source: "manual",
		}
		year, month := periodYearMonth(period)
		tx.Year, tx.Month = year, month
		if _, err := s.store.CreateTx(tx); err != nil {
			s.backToMonth(w, r, period, "", fmt.Sprintf("dừng ở dòng %d: %v", created+1, err))
			return
		}
		created++
	}
	s.auditData(r, "tx.bulk_create", period, fmt.Sprintf("%d dòng vào %s", created, section))
	if err := s.store.RecalculatePeriod(period); err != nil {
		s.backToMonth(w, r, period, "", err.Error())
		return
	}
	s.backToMonth(w, r, period, fmt.Sprintf("Đã nhập %d dòng vào sổ %s", created, section), "")
}

func periodYearMonth(period string) (int, int) {
	y, _ := strconv.Atoi(period[:4])
	m, _ := strconv.Atoi(period[5:7])
	return y, m
}

// ---------------------------------------------------------------- balances

// handleMonthBalances saves the closing-balance breakdown.
func (s *Server) handleMonthBalances(w http.ResponseWriter, r *http.Request) {
	if !s.requireWrite(w, r) {
		return
	}
	period, ok := s.openPeriod(w, r)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		s.renderError(w, r, http.StatusBadRequest, err.Error())
		return
	}
	items := map[string]int64{}
	for _, label := range []string{"Số dư TK tiết kiệm", "Số dư TK không kỳ hạn", "Số dư tại quỹ tiền mặt"} {
		field := map[string]string{
			"Số dư TK tiết kiệm":     "savings",
			"Số dư TK không kỳ hạn":  "current",
			"Số dư tại quỹ tiền mặt": "cash",
		}[label]
		v, err := parseMoney(r.FormValue(field))
		if err != nil {
			s.backToMonth(w, r, period, "", "Số dư không hợp lệ: "+label)
			return
		}
		items[label] = v
	}
	if err := s.store.SetBalances(period, items); err != nil {
		s.backToMonth(w, r, period, "", err.Error())
		return
	}
	s.auditData(r, "month.balances", period, fmt.Sprintf("tiết kiệm=%d, không kỳ hạn=%d, tiền mặt=%d",
		items["Số dư TK tiết kiệm"], items["Số dư TK không kỳ hạn"], items["Số dư tại quỹ tiền mặt"]))
	s.backToMonth(w, r, period, "Đã lưu cơ cấu số dư", "")
}

// ---------------------------------------------------------------- lifecycle

// handleMonthNext creates next month with the opening balance carried forward.
func (s *Server) handleMonthNext(w http.ResponseWriter, r *http.Request) {
	if !s.requireWrite(w, r) {
		return
	}
	period := r.PathValue("period")
	if _, err := s.store.PeriodByCode(period); err != nil {
		s.renderError(w, r, http.StatusNotFound, "kỳ "+period+" không tồn tại")
		return
	}
	code, err := s.store.CreatePeriodFromPrevious(period)
	if err != nil {
		s.backToMonth(w, r, period, "", err.Error())
		return
	}
	s.auditData(r, "period.create", code, "tạo kỳ mới, kế thừa số dư từ "+period)
	s.redirect(w, r, "/monthly/"+code, "msg", "Đã tạo kỳ "+periodLabel(code)+" với số dư đầu kỳ chuyển sang")
}

// handleMonthLock closes the books of a month (admin only).
func (s *Server) handleMonthLock(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	period := r.PathValue("period")
	if err := s.store.RecalculatePeriod(period); err != nil {
		s.backToMonth(w, r, period, "", err.Error())
		return
	}
	if err := s.store.SetPeriodStatus(period, store.StatusLocked, auditActor(s.session(r))); err != nil {
		s.backToMonth(w, r, period, "", err.Error())
		return
	}
	s.auditData(r, "period.lock", period, "khoá sổ tháng")
	s.backToMonth(w, r, period, "Đã khoá sổ "+periodLabel(period)+" — mọi thay đổi bị chặn", "")
}

// handleMonthUnlock re-opens a locked month (admin only, audited).
func (s *Server) handleMonthUnlock(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	period := r.PathValue("period")
	_ = r.ParseForm()
	reason := strings.TrimSpace(r.FormValue("reason"))
	if err := s.store.SetPeriodStatus(period, store.StatusOpen, ""); err != nil {
		s.backToMonth(w, r, period, "", err.Error())
		return
	}
	detail := "mở khoá sổ tháng"
	if reason != "" {
		detail += ": " + reason
	}
	s.auditData(r, "period.unlock", period, detail)
	s.backToMonth(w, r, period, "Đã mở khoá sổ "+periodLabel(period), "")
}

// ---------------------------------------------------------------- form -> entry

// txFromForm builds a transaction from the quick-add form.
func txFromForm(r *http.Request, period string) (*store.Tx, error) {
	amount, err := parseMoney(r.FormValue("amount"))
	if err != nil {
		return nil, fmt.Errorf("số tiền không hợp lệ")
	}
	if amount == 0 {
		return nil, fmt.Errorf("số tiền phải khác 0")
	}
	desc := strings.TrimSpace(r.FormValue("description"))
	if desc == "" {
		return nil, fmt.Errorf("chưa nhập nội dung")
	}
	section := r.FormValue("book_section")
	switch section {
	case "Thăm hỏi", "HĐ phong trào", "Hành chính", "Chi khác":
	default:
		return nil, fmt.Errorf("sổ không hợp lệ")
	}
	docDate := strings.TrimSpace(r.FormValue("doc_date"))
	if docDate != "" && !validDate(docDate, period) {
		return nil, fmt.Errorf("ngày chứng từ phải có dạng YYYY-MM-DD và nằm trong kỳ")
	}
	year, month := periodYearMonth(period)
	cat := r.FormValue("category")
	if cat == "" {
		cat = importer.ClassifyBySection(section, desc)
	}
	return &store.Tx{
		Period: period, Year: year, Month: month, BookSection: section,
		CategoryCode: cat, Description: desc,
		Department: strings.TrimSpace(r.FormValue("department")),
		Amount:     amount, Note: strings.TrimSpace(r.FormValue("note")),
		DocDate: docDate, DocNo: strings.TrimSpace(r.FormValue("doc_no")),
		Source: "manual",
	}, nil
}

var _ = auth.CanWrite
