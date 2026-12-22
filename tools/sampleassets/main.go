// Command sampleassets creates original geometric fixtures for offline demos.
// Run from the repository root with go run ./tools/sampleassets.
package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
)

func check(e error) {
	if e != nil {
		panic(e)
	}
}
func main() {
	check(os.MkdirAll("assets", 0755))
	for i := 0; i < 26; i++ {
		w, h := 128, 128
		name := fmt.Sprintf("assets/a%d.jpg", i)
		if i >= 16 {
			w, h = 640, 400
			name = fmt.Sprintf("assets/p%d.jpg", i-16)
		}
		img := image.NewRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				u, v := x*128/w, y*128/h
				c := color.RGBA{uint8(35 + i*29%140 + u/4), uint8(80 + i*41%100 + v/3), uint8(125 + i*11%85 + u/4), 255}
				if i < 16 && ((u-64)*(u-64)+(v-47)*(v-47) < 400 || (u-64)*(u-64)+(v-120)*(v-120) < 1800) {
					c = color.RGBA{232, 242, 251, 255}
				}
				if i >= 16 {
					if (u-34)*(u-34)+(v-35)*(v-35) < 200 {
						c = color.RGBA{253, 234, 180, 255}
					}
					if v > 100-(u+i*7)%90/2 {
						c = color.RGBA{46, 101, 128, 255}
					}
					if v > 85+(u+i*9)%75/3 {
						c = color.RGBA{21, 57, 89, 255}
					}
				}
				img.SetRGBA(x, y, c)
			}
		}
		f, err := os.Create(name)
		check(err)
		check(jpeg.Encode(f, img, nil))
		check(f.Close())
	}
	for _, name := range []string{"app", "heart", "like", "pdf", "zip"} {
		icon := image.NewNRGBA(image.Rect(0, 0, 64, 64))
		for y := 0; y < 64; y++ {
			for x := 0; x < 64; x++ {
				dx, dy := x-32, y-32
				if dx*dx+dy*dy > 950 {
					continue
				}
				c := color.NRGBA{0, 110, 128, 255}
				if name == "heart" {
					c = color.NRGBA{206, 51, 86, 255}
				}
				if (x >= 14 && x <= 49 && y >= 18 && y <= 40 && !(y >= 27 && y <= 30 && x >= 21 && x <= 42)) || (x >= 21 && x < 33 && y > 40 && y < 72-x) {
					c = color.NRGBA{255, 255, 255, 255}
				}
				icon.SetNRGBA(x, y, c)
			}
		}
		var b bytes.Buffer
		check(png.Encode(&b, icon))
		check(os.WriteFile("assets/"+name+".png", b.Bytes(), 0644))
		if name == "app" {
			h := []byte{0, 0, 1, 0, 1, 0, 64, 64, 0, 0, 1, 0, 32, 0, 0, 0, 0, 0, 22, 0, 0, 0}
			binary.LittleEndian.PutUint32(h[14:18], uint32(b.Len()))
			check(os.WriteFile("tools/app.ico", append(h, b.Bytes()...), 0644))
		}
	}
}
