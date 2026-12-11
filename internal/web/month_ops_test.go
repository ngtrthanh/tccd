package web

import "testing"

func TestParseBulk(t *testing.T) {
	text := `Thăm ĐV A ốm | Mỏ | 700.000
Viếng đám tang bố ĐV B	Lò	1.500.000	2027-01-12	PC-07
# dòng ghi chú
Mua hoa 8/3 ; Hành chính ; 1.050.000
Chỉ có nội dung và tiền | 500.000`

	lines, errs := parseBulk(text, "2027-01")
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	if len(lines) != 4 {
		t.Fatalf("got %d lines, want 4: %+v", len(lines), lines)
	}
	if lines[0].Description != "Thăm ĐV A ốm" || lines[0].Department != "Mỏ" || lines[0].Amount != 700_000 {
		t.Errorf("line 0 = %+v", lines[0])
	}
	if lines[1].DocDate != "2027-01-12" || lines[1].DocNo != "PC-07" {
		t.Errorf("line 1 doc fields = %+v", lines[1])
	}
	if lines[2].Department != "Hành chính" || lines[2].Amount != 1_050_000 {
		t.Errorf("line 2 = %+v", lines[2])
	}
	if lines[3].Department != "" || lines[3].Amount != 500_000 {
		t.Errorf("line 3 (2 columns) = %+v", lines[3])
	}
}

func TestParseBulkErrors(t *testing.T) {
	cases := map[string]string{
		"thiếu cột":          "chỉ có nội dung",
		"số tiền sai":        "Nội dung | Mỏ | abc",
		"số tiền bằng 0":     "Nội dung | Mỏ | 0",
		"ngày sai định dạng": "Nội dung | Mỏ | 1000 | 12/01/2027",
		"ngày khác kỳ":       "Nội dung | Mỏ | 1000 | 2026-12-31",
	}
	for name, text := range cases {
		lines, errs := parseBulk(text, "2027-01")
		if len(errs) == 0 {
			t.Errorf("%s: expected an error, got lines=%+v", name, lines)
		}
		if len(lines) != 0 {
			t.Errorf("%s: no line should be accepted, got %+v", name, lines)
		}
	}
}

func TestValidDate(t *testing.T) {
	cases := []struct {
		date, period string
		want         bool
	}{
		{"2027-01-15", "2027-01", true},
		{"2027-01-1", "2027-01", false},
		{"2027-01-32", "2027-01", true}, // shape only; out-of-range days are tolerated
		{"2026-12-31", "2027-01", false},
		{"", "2027-01", false},
	}
	for _, c := range cases {
		if got := validDate(c.date, c.period); got != c.want {
			t.Errorf("validDate(%q, %q) = %v, want %v", c.date, c.period, got, c.want)
		}
	}
}

func TestPeriodYearMonth(t *testing.T) {
	y, m := periodYearMonth("2027-01")
	if y != 2027 || m != 1 {
		t.Errorf("periodYearMonth(2027-01) = %d-%d", y, m)
	}
}
