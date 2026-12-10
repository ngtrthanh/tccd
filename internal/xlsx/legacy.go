package xlsx

import (
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/unicode/norm"
)

// normalizeLegacyText fixes text coming from .xls workbooks.
//
// BIFF8 stores strings either as UTF-16 or as compressed 8-bit text in the
// workbook code page. The reader we use decodes the UTF-16 form correctly but
// returns the 8-bit form as raw bytes, so a cell can contain invalid UTF-8
// (for example "Th\xe1ng" instead of "Tháng"). Such strings are decoded as
// Windows-1252 — the code page used by these ledgers for 8-bit text — and then
// normalised to NFC so combining tone marks become single characters.
func normalizeLegacyText(s string) string {
	if s == "" || utf8.ValidString(s) {
		return s
	}
	out, err := charmap.Windows1252.NewDecoder().String(s)
	if err != nil {
		return s
	}
	out = norm.NFC.String(out)
	return strings.ToValidUTF8(out, "")
}

// hasLegacyBytes reports whether s contains bytes that are not valid UTF-8.
func hasLegacyBytes(s string) bool { return !utf8.ValidString(s) }
