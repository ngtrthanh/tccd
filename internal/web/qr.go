package web

import (
	"bytes"
	"encoding/base64"

	qrcode "github.com/skip2/go-qrcode"
)

// qrDataURI renders a QR code as an inline PNG data URI so the MFA enrolment
// page works fully offline (no external image service).
func qrDataURI(text string) string {
	png, err := qrcode.Encode(text, qrcode.Medium, 220)
	if err != nil {
		return ""
	}
	var buf bytes.Buffer
	buf.WriteString("data:image/png;base64,")
	buf.WriteString(base64.StdEncoding.EncodeToString(png))
	return buf.String()
}
