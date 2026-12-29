package photo

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"testing"
)

func TestOrientationAndSize(t *testing.T) {
	// Left half red, right half blue, tagged "rotate 90° clockwise to view".
	src := image.NewRGBA(image.Rect(0, 0, 2000, 1000))
	for y := range 1000 {
		for x := range 2000 {
			c := color.RGBA{255, 0, 0, 255}
			if x >= 1000 {
				c = color.RGBA{0, 0, 255, 255}
			}
			src.SetRGBA(x, y, c)
		}
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, src, nil); err != nil {
		t.Fatal(err)
	}
	exif := append([]byte("\xff\xe1\x00\x22Exif\x00\x00MM\x00\x2a\x00\x00\x00\x08\x00\x01"), []byte("\x01\x12\x00\x03\x00\x00\x00\x01\x00\x06\x00\x00\x00\x00\x00\x00")...)
	data := append(append([]byte("\xff\xd8"), exif...), b.Bytes()[2:]...)
	p, err := Process(data)
	if err != nil {
		t.Fatal(err)
	}
	full, err := jpeg.Decode(bytes.NewReader(p.Full))
	if err != nil {
		t.Fatal(err)
	}
	if s := full.Bounds().Size(); s != image.Pt(800, 1600) {
		t.Fatalf("size %v", s)
	}
	if r, _, bl, _ := full.At(400, 100).RGBA(); r < bl {
		t.Error("the left side should now be the top")
	}
	thumb, _ := jpeg.Decode(bytes.NewReader(p.Thumb))
	if s := thumb.Bounds().Size(); s != image.Pt(240, 480) {
		t.Errorf("thumb size %v", s)
	}
}

func TestBadInput(t *testing.T) {
	for _, in := range []string{"", "not a picture", "\xff\xd8\xff\xe1\x00\x10Exif\x00\x00MM"} {
		if _, err := Process([]byte(in)); err == nil {
			t.Errorf("%q was accepted", in)
		}
	}
}
