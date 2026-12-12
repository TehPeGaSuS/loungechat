package web

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
)

func pngWith(a uint8) *bytes.Reader {
	img := image.NewNRGBA(image.Rect(0, 0, 300, 200))
	for y := 0; y < 200; y++ {
		for x := 0; x < 300; x++ {
			img.Set(x, y, color.NRGBA{200, 30, 30, a})
		}
	}
	var b bytes.Buffer
	png.Encode(&b, img)
	return bytes.NewReader(b.Bytes())
}

func TestDecodeAvatarKeepsTransparency(t *testing.T) {
	img, alpha, err := decodeAvatar(pngWith(0))
	if err != nil || !alpha {
		t.Fatalf("transparent PNG: alpha=%v err=%v", alpha, err)
	}
	if _, _, _, a := img.At(10, 10).RGBA(); a != 0 {
		t.Fatalf("corner alpha = %d, want 0 (no white fill)", a)
	}
	if img.Bounds().Dx() != avatarSize || img.Bounds().Dy() != avatarSize {
		t.Fatalf("size %v", img.Bounds())
	}
	if _, alpha, err := decodeAvatar(pngWith(255)); err != nil || alpha {
		t.Fatalf("opaque PNG: alpha=%v err=%v (should stay JPEG)", alpha, err)
	}
	if !avatarNameRe.MatchString("abcdefghijklmnopqrst.png") || !avatarNameRe.MatchString("abcdefghijklmnopqrst.jpg") || avatarNameRe.MatchString("abcdefghijklmnopqrst.gif") {
		t.Fatal("avatar names")
	}
}
