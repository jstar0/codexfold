//go:build ignore

// Draw the product mark at multiple resolutions without external assets.
// The outline is the one in platform/darwin/fskit/Host/FoldMark.swift.
// Run from cmd/codexfold-tray: go run assets/generate.go
package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
)

func rounded(x, y, left, top, right, bottom, radius float64) bool {
	dx := math.Max(math.Max(left+radius-x, 0), x-(right-radius))
	dy := math.Max(math.Max(top+radius-y, 0), y-(bottom-radius))
	return x >= left && x <= right && y >= top && y <= bottom && dx*dx+dy*dy <= radius*radius
}

// mark places a point on the 18 x 11 strip: 0 outside, 1 on a lit part, 2 on a shaded pleat.
func mark(x, y float64) int {
	if x < 0 || x >= 18 {
		return 0
	}
	if x < 6 {
		if rounded(x, y, 0, 0, 8, 9, 1.6) {
			return 1
		}
		return 0
	}
	pleat := int(x-6) / 2
	drop := x - 6 - float64(pleat*2)
	shade := 2
	if pleat%2 == 1 {
		drop, shade = 2-drop, 1
	}
	if y < drop || y > drop+9 {
		return 0
	}
	return shade
}

func glyph(size int, warning bool) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	const samples = 4
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			var r, g, b, a float64
			for sy := 0; sy < samples; sy++ {
				for sx := 0; sx < samples; sx++ {
					px := (float64(x) + (float64(sx)+.5)/samples) * 64 / float64(size)
					py := (float64(y) + (float64(sy)+.5)/samples) * 64 / float64(size)
					c := color.NRGBA{}
					if rounded(px, py, 2, 2, 62, 62, 14) {
						c = color.NRGBA{43, 72, 220, 255}
					}
					switch mark((px-9.5)/2.5, (py-18.25)/2.5) {
					case 1:
						c = color.NRGBA{255, 255, 255, 255}
					case 2:
						c = color.NRGBA{160, 173, 240, 255}
					}
					if warning && math.Hypot(px-51, py-51) <= 10 {
						c = color.NRGBA{255, 255, 255, 255}
						if math.Hypot(px-51, py-51) <= 8 {
							c = color.NRGBA{208, 142, 39, 255}
						}
					}
					r += float64(c.R) * float64(c.A) / 255
					g += float64(c.G) * float64(c.A) / 255
					b += float64(c.B) * float64(c.A) / 255
					a += float64(c.A)
				}
			}
			if a > 0 {
				img.SetNRGBA(x, y, color.NRGBA{uint8(r * 255 / a), uint8(g * 255 / a), uint8(b * 255 / a), uint8(a / (samples * samples))})
			}
		}
	}
	return img
}

func writeIcon(name string, warning bool) {
	sizes := []int{16, 20, 24, 32, 40, 48, 64, 128, 256}
	var frames [][]byte
	for _, size := range sizes {
		var frame bytes.Buffer
		if err := png.Encode(&frame, glyph(size, warning)); err != nil {
			panic(err)
		}
		frames = append(frames, frame.Bytes())
	}
	var output bytes.Buffer
	write := func(value any) {
		if err := binary.Write(&output, binary.LittleEndian, value); err != nil {
			panic(err)
		}
	}
	write(uint16(0))
	write(uint16(1))
	write(uint16(len(sizes)))
	offset := 6 + 16*len(sizes)
	for i, size := range sizes {
		write([4]byte{byte(size % 256), byte(size % 256), 0, 0})
		write(uint16(1))
		write(uint16(32))
		write(uint32(len(frames[i])))
		write(uint32(offset))
		offset += len(frames[i])
	}
	for _, frame := range frames {
		output.Write(frame)
	}
	if err := os.WriteFile("assets/"+name+".ico", output.Bytes(), 0644); err != nil {
		panic(err)
	}
}

func main() { writeIcon("codexfold", false); writeIcon("codexfold-attention", true) }
