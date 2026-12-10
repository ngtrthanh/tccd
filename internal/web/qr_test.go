package web

import (
	"fmt"
	"testing"
)

func TestQR(t *testing.T) {
	uri := "otpauth://totp/CFC%20CongDoan:admin?secret=ABCDEFGHIJKLMNOPQRSTUVWXYZ234567&issuer=CFC+CongDoan&algorithm=SHA1&digits=6&period=30"
	out := qrDataURI(uri)
	fmt.Println("len:", len(out), "prefix:", out[:40])
	if out == "" {
		t.Fatal("empty QR")
	}
}
