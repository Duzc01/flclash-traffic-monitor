package tray

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"math"
)

// TemplatePNG returns a crisp 36x36 (@2x = 18pt) monochrome template icon for the macOS menu bar.
// It depicts a clean dual up/down traffic arrow motif.
func TemplatePNG() []byte {
	const size = 36
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	black := color.NRGBA{0, 0, 0, 255}

	drawThickLine := func(x0, y0, x1, y1, r float64) {
		steps := int(math.Hypot(x1-x0, y1-y0)*2) + 1
		for i := 0; i <= steps; i++ {
			t := float64(i) / float64(steps)
			cx := x0 + (x1-x0)*t
			cy := y0 + (y1-y0)*t
			for y := int(cy - r - 1); y <= int(cy+r+1); y++ {
				for x := int(cx - r - 1); x <= int(cx+r+1); x++ {
					if x < 0 || x >= size || y < 0 || y >= size {
						continue
					}
					d := math.Hypot(float64(x)-cx, float64(y)-cy)
					if d <= r {
						img.SetNRGBA(x, y, black)
					} else if d < r+1.0 {
						a := uint8((1.0 - (d - r)) * 255)
						cur := img.NRGBAAt(x, y)
						if a > cur.A {
							img.SetNRGBA(x, y, color.NRGBA{0, 0, 0, a})
						}
					}
				}
			}
		}
	}

	// Left downward arrow (download)
	drawThickLine(12, 7, 12, 27, 1.8)
	drawThickLine(12, 27, 6.5, 21.5, 1.8)
	drawThickLine(12, 27, 17.5, 21.5, 1.8)

	// Right upward arrow (upload)
	drawThickLine(24, 29, 24, 9, 1.8)
	drawThickLine(24, 9, 18.5, 14.5, 1.8)
	drawThickLine(24, 9, 29.5, 14.5, 1.8)

	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

// WindowsICO returns a crisp 32x32 RGBA ICO binary for the Windows system tray.
func WindowsICO() []byte {
	const size = 32
	img := image.NewNRGBA(image.Rect(0, 0, size, size))

	// Rounded blue-indigo badge background
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			fx, fy := float64(x)+0.5, float64(y)+0.5
			if insideRoundedRect(fx, fy, 1.5, 1.5, 29, 29, 7.5) {
				t := (fx + fy) / (2 * float64(size))
				r := uint8(37 + t*(99-37))
				g := uint8(99 + t*(102-99))
				b := uint8(235 + t*(241-235))
				img.SetNRGBA(x, y, color.NRGBA{r, g, b, 255})
			}
		}
	}

	white := color.NRGBA{255, 255, 255, 255}
	drawLine := func(x0, y0, x1, y1, rad float64) {
		steps := int(math.Hypot(x1-x0, y1-y0)*2) + 1
		for i := 0; i <= steps; i++ {
			t := float64(i) / float64(steps)
			cx := x0 + (x1-x0)*t
			cy := y0 + (y1-y0)*t
			for y := int(cy - rad - 1); y <= int(cy+rad+1); y++ {
				for x := int(cx - rad - 1); x <= int(cx+rad+1); x++ {
					if x < 0 || x >= size || y < 0 || y >= size {
						continue
					}
					if math.Hypot(float64(x)-cx, float64(y)-cy) <= rad {
						img.SetNRGBA(x, y, white)
					}
				}
			}
		}
	}

	// Down arrow (left)
	drawLine(11, 8, 11, 23, 1.35)
	drawLine(11, 23, 7, 19, 1.35)
	drawLine(11, 23, 15, 19, 1.35)
	// Up arrow (right)
	drawLine(21, 24, 21, 9, 1.35)
	drawLine(21, 9, 17, 13, 1.35)
	drawLine(21, 9, 25, 13, 1.35)

	var pngBuf bytes.Buffer
	_ = png.Encode(&pngBuf, img)
	pngBytes := pngBuf.Bytes()

	// Wrap PNG inside a standard single-image ICO container (supported since Windows Vista).
	var ico bytes.Buffer
	_ = binary.Write(&ico, binary.LittleEndian, uint16(0)) // reserved
	_ = binary.Write(&ico, binary.LittleEndian, uint16(1)) // type = ICO
	_ = binary.Write(&ico, binary.LittleEndian, uint16(1)) // count = 1

	ico.WriteByte(size)                                      // width
	ico.WriteByte(size)                                      // height
	ico.WriteByte(0)                                         // palette
	ico.WriteByte(0)                                         // reserved
	_ = binary.Write(&ico, binary.LittleEndian, uint16(1))   // planes
	_ = binary.Write(&ico, binary.LittleEndian, uint16(32))  // bpp
	_ = binary.Write(&ico, binary.LittleEndian, uint32(len(pngBytes)))
	_ = binary.Write(&ico, binary.LittleEndian, uint32(6+16)) // image offset
	ico.Write(pngBytes)
	return ico.Bytes()
}

func insideRoundedRect(x, y, rx, ry, rw, rh, rad float64) bool {
	if x < rx || x > rx+rw || y < ry || y > ry+rh {
		return false
	}
	cx := math.Max(rx+rad, math.Min(x, rx+rw-rad))
	cy := math.Max(ry+rad, math.Min(y, ry+rh-rad))
	return math.Hypot(x-cx, y-cy) <= rad
}
