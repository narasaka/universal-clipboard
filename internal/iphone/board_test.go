package iphone

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"math/rand"
	"testing"
)

func TestNormalizeImageFitsLimit(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 1200, 900))
	rng := rand.New(rand.NewSource(1))
	for y := 0; y < 900; y++ {
		for x := 0; x < 1200; x++ {
			img.Set(x, y, color.RGBA{uint8(rng.Intn(256)), uint8(rng.Intn(256)), uint8(rng.Intn(256)), 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	mime, data := normalizeImage("image/jpeg", buf.Bytes(), 200_000)
	if mime != "image/png" || len(data) > 200_000 {
		t.Fatalf("mime %q bytes %d", mime, len(data))
	}
}
