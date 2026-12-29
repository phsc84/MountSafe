// Command icon makes the pictures of the program icon from its largest one:
//
//	go run ./tools/icon assets/icon/MountSafe_light_1536px.png
//
// writes MountSafe_light.ico with seven sizes, and the PNG files of 768 and
// 384 pixels. docs/GUIDE-development.md says how the largest one is made.
package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"strings"
)

// large is the width of the source.
const large = 1536

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "icon:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	suffix := fmt.Sprintf("_%dpx.png", large)
	if len(args) != 1 || !strings.HasSuffix(args[0], suffix) {
		return fmt.Errorf("usage: icon <name>%s", suffix)
	}
	f, err := os.Open(args[0])
	if err != nil {
		return err
	}
	defer f.Close() //nolint:errcheck
	img, err := png.Decode(f)
	if err != nil {
		return err
	}
	if s := img.Bounds().Size(); s.X != large || s.Y != large {
		return fmt.Errorf("%s has %v pixels", args[0], s)
	}
	name := strings.TrimSuffix(args[0], suffix)
	for _, size := range []int{768, 384} {
		b, err := encode(shrink(img, size))
		if err != nil {
			return err
		}
		if err := os.WriteFile(fmt.Sprintf("%s_%dpx.png", name, size), b, 0o644); err != nil {
			return err
		}
	}
	b, err := ico(img, []int{16, 20, 24, 32, 48, 64, 256})
	if err != nil {
		return err
	}
	return os.WriteFile(name+".ico", b, 0o644)
}

// shrink returns img in size pixels; each is the mean of those it covers.
func shrink(img image.Image, size int) *image.NRGBA {
	out := image.NewNRGBA(image.Rect(0, 0, size, size))
	o := img.Bounds().Min
	for y := range size {
		for x := range size {
			var r, g, b, a, d uint64
			for sy := y * large / size; sy < (y+1)*large/size; sy++ {
				for sx := x * large / size; sx < (x+1)*large/size; sx++ {
					cr, cg, cb, ca := img.At(o.X+sx, o.Y+sy).RGBA() // premultiplied
					r, g, b, a = r+uint64(cr), g+uint64(cg), b+uint64(cb), a+uint64(ca)
					d++
				}
			}
			out.Set(x, y, color.RGBA64{uint16(r / d), uint16(g / d), uint16(b / d), uint16(a / d)})
		}
	}
	return out
}

func encode(img image.Image) ([]byte, error) {
	var b bytes.Buffer
	err := png.Encode(&b, img)
	return b.Bytes(), err
}

// ico writes the sizes of img as an icon file: 256 pixels as PNG, the others
// as bitmaps, which older readers need.
func ico(img image.Image, sizes []int) ([]byte, error) {
	head := binary.LittleEndian.AppendUint16(nil, 0)
	head = binary.LittleEndian.AppendUint16(head, 1)
	head = binary.LittleEndian.AppendUint16(head, uint16(len(sizes)))
	var data []byte
	for _, size := range sizes {
		small := shrink(img, size)
		b := bitmap(small)
		if size == 256 {
			var err error
			if b, err = encode(small); err != nil {
				return nil, err
			}
		}
		head = append(head, byte(size), byte(size), 0, 0, 1, 0, 32, 0) // 256 is written as 0
		head = binary.LittleEndian.AppendUint32(head, uint32(len(b)))
		head = binary.LittleEndian.AppendUint32(head, uint32(6+16*len(sizes)+len(data)))
		data = append(data, b...)
	}
	return append(head, data...), nil
}

// bitmap is img as icon files hold it: a header, the pixels from the lowest
// row up as BGRA, and an empty mask, since the pixels are transparent
// themselves.
func bitmap(img *image.NRGBA) []byte {
	size := img.Bounds().Dx()
	b := binary.LittleEndian.AppendUint32(nil, 40)
	b = binary.LittleEndian.AppendUint32(b, uint32(size))
	b = binary.LittleEndian.AppendUint32(b, uint32(2*size)) // with the mask
	b = append(b, 1, 0, 32, 0)
	b = append(b, make([]byte, 24)...)
	for y := size - 1; y >= 0; y-- {
		for x := range size {
			c := img.NRGBAAt(x, y)
			b = append(b, c.B, c.G, c.R, c.A)
		}
	}
	return append(b, make([]byte, (size+31)/32*4*size)...)
}
