package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

// TestIcon makes the files from a picture that is half red, half empty.
func TestIcon(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, large, large))
	red := color.NRGBA{R: 255, A: 255}
	for y := range large {
		for x := range large / 2 {
			img.SetNRGBA(x, y, red)
		}
	}
	b, err := encode(img)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	source := filepath.Join(dir, "x_1536px.png")
	if err := os.WriteFile(source, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{source}); err != nil {
		t.Fatal(err)
	}
	icon, err := os.ReadFile(filepath.Join(dir, "x.ico"))
	if err != nil {
		t.Fatal(err)
	}
	if n := binary.LittleEndian.Uint16(icon[4:]); n != 7 {
		t.Fatalf("%d sizes", n)
	}
	for i := range 7 {
		e := icon[6+16*i:]
		size, n, at := int(e[0]), binary.LittleEndian.Uint32(e[8:]), binary.LittleEndian.Uint32(e[12:])
		data := icon[at : at+n]
		if size == 0 {
			p, err := png.Decode(bytes.NewReader(data))
			if err != nil || p.Bounds().Dx() != 256 {
				t.Errorf("256 pixels: %v", err)
			}
			continue
		}
		if len(data) != 40+4*size*size+(size+31)/32*4*size {
			t.Errorf("%d pixels: %d bytes", size, len(data))
		}
		first, last := data[40:44], data[40+4*(size-1):40+4*size]
		if !bytes.Equal(first, []byte{0, 0, 255, 255}) || last[3] != 0 {
			t.Errorf("%d pixels: first %v, last %v", size, first, last)
		}
	}
	for _, args := range [][]string{nil, {"x.png"}, {filepath.Join(dir, "no_1536px.png")}, {filepath.Join(dir, "x.ico_1536px.png")}} {
		if run(args) == nil {
			t.Errorf("%v: no error", args)
		}
	}
}
