package xlsx

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestSupportedExt(t *testing.T) {
	cases := map[string]bool{
		"2026-Nov.xlsx": true, "a.XLSX": true, "1701.xls": true, "x.XLS": true,
		"ledger.xlsm": true, "notes.csv": false, "report.pdf": false, "noext": false,
	}
	for name, want := range cases {
		if got := SupportedExt(name); got != want {
			t.Errorf("SupportedExt(%q) = %v, want %v", name, got, want)
		}
	}
	if !IsXLSPath("a.xls") || IsXLSPath("a.xlsx") {
		t.Error("IsXLSPath misclassifies extensions")
	}
	if pathExt(filepath.Join("dir.v2", "a.xls")) != ".xls" {
		t.Error("pathExt must look at the last dot of the base name")
	}
}

func TestNormalizeLegacyText(t *testing.T) {
	// 1701.xls stores "Tháng 01-2017" as compressed Windows-1252 bytes.
	legacy := "Th\xe1ng 01-2017"
	if got := normalizeLegacyText(legacy); got != "Tháng 01-2017" {
		t.Errorf("normalizeLegacyText() = %q, want %q", got, "Tháng 01-2017")
	}
	// Latin-1 range letters used by the old ledgers.
	if got := normalizeLegacyText("L\xe3i ng\xe2n h\xe0ng"); got != "Lãi ngân hàng" {
		t.Errorf("normalizeLegacyText() = %q", got)
	}
	// Already valid UTF-8 must be left untouched.
	utf8Text := "Chi phí hành chính"
	if got := normalizeLegacyText(utf8Text); got != utf8Text {
		t.Errorf("valid UTF-8 was modified: %q", got)
	}
}

func TestLegacySheetName(t *testing.T) {
	// "Hành chính" in the old files comes back with 8-bit bytes.
	name := normalizeLegacyText("H\xe0nh ch\xednh")
	if !strings.EqualFold(name, "Hành chính") {
		t.Errorf("sheet name decoded as %q", name)
	}
}
