package desktop

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"math"
)

// The mark is the folded strip in the macOS App's 18 x 11 outline
// (FoldMark.swift): flat on the left, pleated on the right.

var (
	white  = color.NRGBA{255, 255, 255, 255}
	ink    = color.NRGBA{30, 30, 32, 255}
	blue   = color.NRGBA{0x2B, 0x48, 0xDC, 255}
	orange = color.NRGBA{0xF0, 0x8C, 0x00, 255}
	red    = color.NRGBA{0xE0, 0x3E, 0x3E, 255}
)

// stripAt is how solid the strip is at a point of the outline.
func stripAt(x, y float64) float64 {
	const corner = 1.6
	if x >= 0 && x < 6 {
		if y < 0 || y > 9 {
			return 0
		}
		if dx, dy := corner-x, max(corner-y, y-(9-corner)); dx > 0 && dy > 0 && dx*dx+dy*dy > corner*corner {
			return 0
		}
		return 1
	}
	if x < 0 || x >= 18 {
		return 0
	}
	panel, along := int(x-6)/2, math.Mod(x-6, 2)
	top, solid := along, 0.5
	if panel%2 == 1 {
		top, solid = 2-along, 1
	}
	if y < top || y > top+9 {
		return 0
	}
	return solid
}

// draw paints size x size pixels, asking for the color at points 0..1.
func draw(size int, at func(x, y float64) color.NRGBA) *image.NRGBA {
	const fine = 6
	picture := image.NewNRGBA(image.Rect(0, 0, size, size))
	for row := range size {
		for column := range size {
			var r, g, b, a float64
			for i := range fine * fine {
				one := at((float64(column)+(float64(i%fine)+0.5)/fine)/float64(size), (float64(row)+(float64(i/fine)+0.5)/fine)/float64(size))
				alpha := float64(one.A)
				r, g, b, a = r+float64(one.R)*alpha, g+float64(one.G)*alpha, b+float64(one.B)*alpha, a+alpha
			}
			if a > 0 {
				picture.SetNRGBA(column, row, color.NRGBA{uint8(r/a + 0.5), uint8(g/a + 0.5), uint8(b/a + 0.5), uint8(a/(fine*fine) + 0.5)})
			}
		}
	}
	return picture
}

// trayMark is the strip in one color, like the icons around it. Trouble adds a
// badge, because color alone is not enough; waiting makes it faint.
func trayMark(size int, tint color.NRGBA, health Health) *image.NRGBA {
	badge := color.NRGBA{}
	switch health {
	case Recovering:
		badge = orange
	case Failed:
		badge = red
	case Unknown:
		tint.A /= 2
	}
	return draw(size, func(x, y float64) color.NRGBA {
		x, y = x*18, y*18
		if badge.A != 0 {
			dx, dy := x-13, y-13
			if distance := math.Hypot(dx, dy); distance < 5 {
				if badgeGlyph(health, dx, dy) {
					return white
				}
				return badge
			} else if distance < 6 {
				return color.NRGBA{}
			}
			y += 2
		}
		one := tint
		one.A = uint8(float64(tint.A) * stripAt(x, y-3.5))
		return one
	})
}

func badgeGlyph(health Health, x, y float64) bool {
	if health == Failed {
		return math.Abs(math.Abs(x)-math.Abs(y)) < 1 && math.Abs(x) < 2.5
	}
	return math.Abs(x) < 0.8 && (y > -3.2 && y < 0.8 || y > 1.7 && y < 3.2)
}

// appIcon is the white strip on blue, as in AppIcon.icon.
func appIcon(size int) *image.NRGBA {
	return draw(size, func(x, y float64) color.NRGBA {
		const edge, corner = 0.03, 0.22
		dx, dy := max(edge+corner-x, x-(1-edge-corner), 0), max(edge+corner-y, y-(1-edge-corner), 0)
		if math.Hypot(dx, dy) > corner {
			return color.NRGBA{}
		}
		solid := stripAt((x-0.5)/0.67*18+9, (y-0.5)/0.67*18+5.5)
		if solid == 0 {
			return blue
		}
		mix := func(under, over uint8) uint8 {
			share := 0.55
			if solid == 1 {
				share = 1
			}
			return uint8(float64(under)*(1-share) + float64(over)*share)
		}
		return color.NRGBA{mix(blue.R, 255), mix(blue.G, 255), mix(blue.B, 255), 255}
	})
}

func pngOf(picture image.Image) []byte {
	var data bytes.Buffer
	_ = png.Encode(&data, picture)
	return data.Bytes()
}

// iconFile is the app icon as a Windows .ico.
// IconFile is the icon as an .ico file.
func IconFile() []byte { return iconFile() }

func iconFile() []byte {
	sizes := []int{16, 20, 24, 32, 40, 48, 64, 256}
	var header, pictures bytes.Buffer
	_ = binary.Write(&header, binary.LittleEndian, []uint16{0, 1, uint16(len(sizes))})
	offset := 6 + 16*len(sizes)
	for _, size := range sizes {
		data := pngOf(appIcon(size))
		header.Write([]byte{byte(size), byte(size), 0, 0, 1, 0, 32, 0})
		_ = binary.Write(&header, binary.LittleEndian, []uint32{uint32(len(data)), uint32(offset + pictures.Len())})
		pictures.Write(data)
	}
	return append(header.Bytes(), pictures.Bytes()...)
}

// iconSVG is the same icon for the app list on Linux.
const iconSVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 512 512"><rect x="16" y="16" width="480" height="480" rx="112" fill="#2b48dc"/><g transform="translate(84.50 151.20) scale(19.05)"><path fill="#fff" d="M6 0H1.60A1.60 1.60 0 0 0 0 1.60v5.80A1.60 1.60 0 0 0 1.60 9H6l2 2 2-2 2 2 2-2 2 2 2-2V0l-2 2-2-2-2 2-2-2-2 2z"/><path fill="#a0adf0" d="M6 0l2 2v9l-2-2zM10 0l2 2v9l-2-2zM14 0l2 2v9l-2-2z"/></g></svg>
`
