package desktop

import (
	"os"
	"testing"
)

func TestPrepareThumbnails(t *testing.T) {
	if os.Getenv("BUILD_PHOTOS") != "1" {
		t.Skip("only run to rebuild bundled thumbnails")
	}
	must(os.MkdirAll(desktopTestPath("internal/resources/assets/thumbs"), 0755))
	save := func(n string, w, h, r int) {
		im := decodePhoto(n, w, h, r)
		must(os.WriteFile(desktopTestPath("internal/resources/"+thumbPath(n, w, h, r)), im.Pix, 0644))
	}
	for i := 0; i < 16; i++ {
		for _, s := range []int{16, 24, 26, 32, 40, 48, 52} {
			save(av(i), s, s, s/2)
		}
	}
	for i := 0; i < 8; i++ {
		save(pic(i), 74, 74, 4)
	}
	save(pic(0), 240, 316, cardR)
	for _, n := range []string{"like.png", "heart.png"} {
		for _, s := range []int{16, 18, 22} {
			save(n, s, s, 0)
		}
	}
	save("pdf.png", 42, 42, 0)
}
