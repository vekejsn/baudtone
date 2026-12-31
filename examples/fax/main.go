// Command fax generates a two-page test TIFF for the fax quickstart.
package main

import (
	"fmt"
	"image"
	"image/draw"
	"log"
	"os"

	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"

	"baudtone/fax"
)

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: go run ./examples/fax output.tiff")
	}
	var pages []fax.Page
	for n := 1; n <= 2; n++ {
		// FromImage expands this 432-pixel-wide drawing to 1728 pixels.
		img := image.NewGray(image.Rect(0, 0, 432, 64))
		draw.Draw(img, img.Bounds(), image.White, image.Point{}, draw.Src)
		text := font.Drawer{
			Dst: img, Src: image.Black, Face: basicfont.Face7x13,
			Dot: fixed.P(16, 24),
		}
		text.DrawString(fmt.Sprintf("BaudTone fax test | page %d of 2", n))
		for i := 0; i < n; i++ {
			x := 16 + 96*i
			draw.Draw(img, image.Rect(x, 36, x+80, 48), image.Black, image.Point{}, draw.Src)
		}
		p, err := fax.FromImage(img)
		if err != nil {
			log.Fatal(err)
		}
		pages = append(pages, p)
	}
	if err := fax.WriteTIFF(os.Args[1], pages); err != nil {
		log.Fatal(err)
	}
}
