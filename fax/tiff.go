package fax

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"io"
	"math"
	"os"

	"golang.org/x/image/tiff"
)

// FromImage fits a square-pixel image to the line width, preserving its
// physical aspect ratio at fine resolution. Transparent pixels use white.
func FromImage(img image.Image) (Page, error) {
	b := img.Bounds()
	if b.Dx() <= 0 {
		return Page{}, ErrDocument
	}
	return raster(img, int(math.Round(float64(b.Dy())*Width/float64(b.Dx()))), true)
}

func raster(img image.Image, rows int, fine bool) (Page, error) {
	b := img.Bounds()
	if b.Empty() || rows < 1 || rows > maxRows {
		return Page{}, ErrDocument
	}
	p := Page{Pixels: make([]byte, rows*Stride), Fine: fine}
	for y := range rows {
		for x := range Width {
			c := img.At(b.Min.X+x*b.Dx()/Width, b.Min.Y+y*b.Dy()/rows)
			_, _, _, a := c.RGBA()
			if int(color.GrayModel.Convert(c).(color.Gray).Y)+255-int(a>>8) < 128 {
				p.Pixels[y*Stride+x/8] |= 0x80 >> (x % 8)
			}
		}
	}
	return p, nil
}

// ReadTIFF reads a classic TIFF document. Each IFD is presented to the
// single-image decoder with its original strip and value offsets intact.
func ReadTIFF(path string) ([]Page, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	const limit = 128 << 20
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if len(data) < 8 || len(data) > limit {
		return nil, ErrDocument
	}
	var order binary.ByteOrder = binary.LittleEndian
	if string(data[:2]) == "MM" {
		order = binary.BigEndian
	}
	seen := map[uint32]bool{}
	var pages []Page
	for off := order.Uint32(data[4:]); off != 0; {
		if off < 8 || off > uint32(len(data)-2) || seen[off] || len(pages) == maxPages {
			return nil, ErrDocument
		}
		seen[off] = true
		order.PutUint32(data[4:], off)
		n := int(order.Uint16(data[off:]))
		end := int(off) + 2 + n*12
		if end+4 > len(data) {
			return nil, ErrDocument
		}
		var xdpi, ydpi float64
		var tags [293]uint32
		for j := int(off) + 2; j < end; j += 12 {
			tag := order.Uint16(data[j:])
			if int(tag) < len(tags) && order.Uint32(data[j+4:]) == 1 {
				switch order.Uint16(data[j+2:]) {
				case 3:
					tags[tag] = uint32(order.Uint16(data[j+8:]))
				case 4:
					tags[tag] = order.Uint32(data[j+8:])
				}
			}
			if (tag == 282 || tag == 283) && order.Uint16(data[j+2:]) == 5 {
				k := order.Uint32(data[j+8:])
				if k > uint32(len(data)-8) {
					return nil, ErrDocument
				}
				dpi := float64(order.Uint32(data[k:])) / float64(order.Uint32(data[k+4:]))
				if tag == 282 {
					xdpi = dpi
				} else {
					ydpi = dpi
				}
			}
		}
		cfg, err := tiff.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			return nil, err
		}
		if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 32768 || cfg.Height > 32000000/cfg.Width {
			return nil, ErrDocument
		}
		fine := !(xdpi > 0 && ydpi > 0 && ydpi/xdpi < .75)
		// TIFF-F often uses byte-aligned T.4 EOLs with 2-D coding.
		// Decode single-strip fax pages with the wire decoder, since
		// x/image/tiff only supports unaligned 1-D Group 3 strips.
		var p Page
		if tags[259] == 3 && cfg.Width == Width && tags[273] > 0 && tags[279] > 0 {
			start, size := tags[273], tags[279]
			if cfg.Height > maxRows || uint64(start)+uint64(size) > uint64(len(data)) || tags[292]&2 != 0 {
				return nil, ErrDocument
			}
			r := imageRx{mr: tags[292]&1 != 0, page: Page{Fine: fine, Pixels: make([]byte, 0, cfg.Height*Stride)}}
			for _, v := range data[start : start+size] {
				for i := range 8 {
					shift := 7 - i
					if tags[266] == 2 {
						shift = i
					}
					r.bit(v >> shift & 1)
				}
				if r.bad || r.page.Height() == cfg.Height {
					break
				}
			}
			if r.page.Height() < cfg.Height {
				for i := range eol {
					r.bit(eol[i] - '0')
				}
			}
			if r.bad || r.page.Height() != cfg.Height {
				return nil, ErrDocument
			}
			p = r.page
		} else {
			img, err := tiff.Decode(bytes.NewReader(data))
			if err != nil {
				return nil, err
			}
			p, err = raster(img, int(math.Round(float64(cfg.Height)*Width/float64(cfg.Width))), fine)
			if err != nil {
				return nil, err
			}
		}
		// Both CCITT decoding paths treat the initial zero run as white.
		// TIFF BlackIsZero instead assigns black to that run. Ordinary
		// uncompressed TIFF is already polarity-correct in x/image.
		if (tags[259] == 3 || tags[259] == 4) && tags[262] == 1 {
			for i := range p.Pixels {
				p.Pixels[i] ^= 0xff
			}
		}
		pages = append(pages, p)
		off = order.Uint32(data[end:])
	}
	if len(pages) == 0 {
		return nil, ErrDocument
	}
	return pages, nil
}

// WriteTIFF writes one-bit WhiteIsZero pages without lossy conversion.
// An existing destination is never overwritten.
func WriteTIFF(path string, pages []Page) error {
	if len(pages) == 0 || len(pages) > maxPages {
		return ErrDocument
	}
	for _, p := range pages {
		if !p.valid() {
			return ErrDocument
		}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	err = writeTIFF(f, pages)
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		os.Remove(path)
	}
	return err
}

func writeTIFF(w io.Writer, pages []Page) error {
	if _, err := w.Write([]byte{'I', 'I', 42, 0, 8, 0, 0, 0}); err != nil {
		return err
	}
	const tags = 12
	const size = 2 + 12*tags + 4 + 16
	order := binary.LittleEndian
	off := 8
	for i, p := range pages {
		var b [size]byte
		order.PutUint16(b[:], tags)
		j := 2
		tag := func(id, kind uint16, value int) {
			order.PutUint16(b[j:], id)
			order.PutUint16(b[j+2:], kind)
			order.PutUint32(b[j+4:], 1)
			order.PutUint32(b[j+8:], uint32(value))
			j += 12
		}
		tag(256, 4, Width)
		tag(257, 4, p.Height())
		tag(258, 3, 1)
		tag(259, 3, 1)
		tag(262, 3, 0)
		tag(273, 4, off+size)
		tag(277, 3, 1)
		tag(278, 4, p.Height())
		tag(279, 4, len(p.Pixels))
		tag(282, 5, off+size-16)
		tag(283, 5, off+size-8)
		tag(296, 3, 2)
		off += size + len(p.Pixels)
		if i+1 < len(pages) {
			order.PutUint32(b[j:], uint32(off))
		}
		ydpi := 98
		if p.Fine {
			ydpi = 196
		}
		for k, v := range []int{204, 1, ydpi, 1} {
			order.PutUint32(b[j+4+4*k:], uint32(v))
		}
		if _, err := w.Write(b[:]); err != nil {
			return err
		}
		if _, err := w.Write(p.Pixels); err != nil {
			return err
		}
	}
	return nil
}
