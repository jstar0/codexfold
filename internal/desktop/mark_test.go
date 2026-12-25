package desktop

import (
	"image/color"
	"os"
	"path/filepath"
	"testing"
)

func TestMarkShowsTroubleWithoutColor(t *testing.T) {
	plain := trayMark(44, white, Healthy)
	for _, health := range []Health{Recovering, Failed} {
		marked, holes := trayMark(44, white, health), 0
		for index := 3; index < len(marked.Pix); index += 4 {
			if (marked.Pix[index] == 0) != (plain.Pix[index] == 0) {
				holes++
			}
		}
		if holes < 200 {
			t.Errorf("%v: the badge changes only %d pixels", health, holes)
		}
	}
	if got := plain.NRGBAAt(4, 22); got != white {
		t.Errorf("the flat part is %v", got)
	}
	if got := plain.NRGBAAt(4, 2); got != (color.NRGBA{}) {
		t.Errorf("above the strip is %v", got)
	}
}

// Look at the drawings with CODEXFOLD_ICONS=<folder> go test -run DrawIcons.
func TestDrawIcons(t *testing.T) {
	folder := os.Getenv("CODEXFOLD_ICONS")
	if folder == "" {
		t.Skip("only for looking at the icons")
	}
	for name, data := range map[string][]byte{
		"app-256.png": pngOf(appIcon(256)), "app-32.png": pngOf(appIcon(32)), "app.svg": []byte(iconSVG), "app.ico": iconFile(),
		"ok.png": pngOf(trayMark(176, ink, Healthy)), "recovering.png": pngOf(trayMark(176, ink, Recovering)),
		"failed.png": pngOf(trayMark(176, ink, Failed)), "ok-22.png": pngOf(trayMark(22, ink, Healthy)), "failed-22.png": pngOf(trayMark(22, ink, Failed)),
	} {
		if err := os.WriteFile(filepath.Join(folder, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}
