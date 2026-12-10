package importer

import (
	"testing"

	"congdoan/internal/store"
)

func TestReconstructTotalsFromDetail(t *testing.T) {
	// Mimics an old .xls month: the summary sheet only carries the literal
	// lines (kinh phí, phụ cấp, số dư đầu kỳ); every total is a formula.
	p := &Parsed{
		Period: "2017-01", Year: 2017, Month: 1,
		Lines: []store.SummaryLine{
			{Period: "2017-01", LineCode: "kinh_phi", Amount: 254_678_000, Source: "import"},
			{Period: "2017-01", LineCode: "doan_phi", Amount: 91_636_000, Source: "import"},
			{Period: "2017-01", LineCode: "lai_nh", Amount: 16_503, Source: "import"},
			{Period: "2017-01", LineCode: "phu_cap", Amount: 84_339_000, Source: "import"},
			{Period: "2017-01", LineCode: "nop_tren", Amount: 70_000_000, Source: "import"},
			{Period: "2017-01", LineCode: "ton_ky", Amount: 484_401_415, Source: "import"},
		},
		Tx: []store.Tx{
			{Period: "2017-01", BookSection: "Thăm hỏi", Amount: 34_100_000},
			{Period: "2017-01", BookSection: "Thăm hỏi", Amount: 10_000_000},
			{Period: "2017-01", BookSection: "HĐ phong trào", Amount: 300_000_000},
			{Period: "2017-01", BookSection: "Hành chính", Amount: 3_358_000},
			{Period: "2017-01", BookSection: "Chi khác", Amount: 20_004_000},
		},
	}
	reconstructTotals(p)

	get := func(code string) store.SummaryLine {
		for _, l := range p.Lines {
			if l.LineCode == code {
				return l
			}
		}
		t.Fatalf("missing line %s", code)
		return store.SummaryLine{}
	}

	if got := get("tham_hoi"); got.Amount != 44_100_000 || got.Source != "derived" {
		t.Errorf("tham_hoi = %d (%s), want 44.100.000 derived", got.Amount, got.Source)
	}
	if got := get("phong_trao"); got.Amount != 300_000_000 || got.Source != "derived" {
		t.Errorf("phong_trao = %d (%s)", got.Amount, got.Source)
	}
	if got := get("hanh_chinh"); got.Amount != 3_358_000 {
		t.Errorf("hanh_chinh = %d", got.Amount)
	}
	if got := get("chi_khac"); got.Amount != 20_004_000 {
		t.Errorf("chi_khac = %d", got.Amount)
	}

	const revenue = 254_678_000 + 91_636_000 + 16_503
	const expense = 84_339_000 + 3_358_000 + 300_000_000 + 44_100_000 + 20_004_000
	if got := get("cong_thu"); got.Amount != revenue || got.Source != "derived" {
		t.Errorf("cong_thu = %d, want %d", got.Amount, revenue)
	}
	if got := get("cong_chi"); got.Amount != expense {
		t.Errorf("cong_chi = %d, want %d", got.Amount, expense)
	}
	closing := int64(revenue + 484_401_415 - expense - 70_000_000)
	if got := get("ton_cuoi"); got.Amount != closing {
		t.Errorf("ton_cuoi = %d, want %d", got.Amount, closing)
	}
}

func TestReconstructKeepsRealTotals(t *testing.T) {
	// A modern .xlsx already has the totals: nothing may be overwritten.
	p := &Parsed{
		Period: "2026-01", Year: 2026, Month: 1,
		Lines: []store.SummaryLine{
			{Period: "2026-01", LineCode: "kinh_phi", Amount: 100, Source: "import"},
			{Period: "2026-01", LineCode: "cong_thu", Amount: 100, Source: "import"},
			{Period: "2026-01", LineCode: "tong_I", Amount: 200, Source: "import"},
		},
		Tx: []store.Tx{{Period: "2026-01", BookSection: "Chi khác", Amount: 50}},
	}
	reconstructTotals(p)
	for _, l := range p.Lines {
		if l.LineCode == "cong_thu" && (l.Amount != 100 || l.Source != "import") {
			t.Errorf("cong_thu was overwritten: %+v", l)
		}
	}

}

func TestPeriodFromFilenameVariants(t *testing.T) {
	cases := map[string]string{
		"2026-Nov.xlsx":           "2026-11",
		"2026-05.xlsx":            "2026-05",
		"05-2026.xlsx":            "2026-05",
		"QUYET TOAN 06-2022.xlsx": "2022-06",
		"2026_Mar_v2.xlsx":        "2026-03",
	}
	for name, want := range cases {
		got, _, _, ok := PeriodFromFilename(name)
		if !ok || got != want {
			t.Errorf("PeriodFromFilename(%q) = %q (ok=%v), want %q", name, got, ok, want)
		}
	}
	for _, name := range []string{"1701.xls", "report.xlsx"} {
		if p, _, _, ok := PeriodFromFilename(name); ok {
			t.Errorf("PeriodFromFilename(%q) unexpectedly returned %q", name, p)
		}
	}
}
