package desktop

import (
	"math"
	"strconv"
	"strings"
)

// sizeText writes a size the way the macOS App does: 1 GB is 1,000 MB on every
// system, KB without decimals, MB with one, GB and TB with two.
func sizeText(bytes int64) string {
	bytes = max(bytes, 0)
	units := []struct {
		name     string
		size     int64
		decimals int
	}{{"KB", 1e3, 0}, {"MB", 1e6, 1}, {"GB", 1e9, 2}, {"TB", 1e12, 2}}
	for index, unit := range units {
		scale := int64(math.Pow10(unit.decimals))
		step := unit.size / scale
		steps := bytes / step
		if bytes%step*2 >= step {
			steps++
		}
		if steps >= 1000*scale && index < len(units)-1 {
			continue
		}
		text := groupDigits(steps / scale)
		if rest := steps % scale; rest != 0 {
			digits := strconv.FormatInt(rest+scale, 10)[1:]
			text += "." + strings.TrimRight(digits, "0")
		}
		return text + " " + unit.name
	}
	return ""
}

func rateText(bytesPerSecond float64) string { return sizeText(int64(bytesPerSecond)) + "/s" }

func groupDigits(value int64) string {
	text := strconv.FormatInt(value, 10)
	for at := len(text) - 3; at > 0; at -= 3 {
		text = text[:at] + "," + text[at:]
	}
	return text
}
