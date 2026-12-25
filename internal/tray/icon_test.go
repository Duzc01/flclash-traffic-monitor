package tray

import (
	"bytes"
	"image/png"
	"testing"
)

func TestIconsValid(t *testing.T) {
	pngBytes := TemplatePNG()
	img, err := png.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		t.Fatalf("decode TemplatePNG: %v", err)
	}
	if img.Bounds().Dx() != 36 || img.Bounds().Dy() != 36 {
		t.Fatalf("expected 36x36 template icon, got %v", img.Bounds())
	}

	ico := WindowsICO()
	if len(ico) <= 22 {
		t.Fatalf("WindowsICO too short: %d", len(ico))
	}
	// Embedded PNG payload begins at offset 22.
	wImg, err := png.Decode(bytes.NewReader(ico[22:]))
	if err != nil {
		t.Fatalf("decode WindowsICO PNG payload: %v", err)
	}
	if wImg.Bounds().Dx() != 32 || wImg.Bounds().Dy() != 32 {
		t.Fatalf("expected 32x32 windows icon, got %v", wImg.Bounds())
	}
}
