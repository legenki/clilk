package browser

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
)

func makeTestPNG(t *testing.T, w, h int, bg color.RGBA, fillRect *image.Rectangle, fill color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, bg)
		}
	}
	if fillRect != nil {
		for y := fillRect.Min.Y; y < fillRect.Max.Y; y++ {
			for x := fillRect.Min.X; x < fillRect.Max.X; x++ {
				img.SetRGBA(x, y, fill)
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestDiffPNGIdenticalAndChangedBBox(t *testing.T) {
	black := color.RGBA{0, 0, 0, 255}
	red := color.RGBA{255, 0, 0, 255}

	a := makeTestPNG(t, 100, 100, black, nil, black)
	res, _, err := DiffPNG(a, a, DiffOptions{Threshold: 8})
	if err != nil {
		t.Fatalf("DiffPNG identical failed: %v", err)
	}
	if !res.Identical || res.ChangedPixels != 0 || res.BoundingBox != nil {
		t.Fatalf("expected identical result, got %+v", res)
	}

	rect := image.Rect(20, 30, 30, 40) // 10x10 = 100 pixels = 1.0%
	b := makeTestPNG(t, 100, 100, black, &rect, red)
	res, diffPNG, err := DiffPNG(a, b, DiffOptions{Threshold: 8, GenerateImage: true})
	if err != nil {
		t.Fatalf("DiffPNG changed failed: %v", err)
	}
	if res.Identical || res.ChangedPixels != 100 || res.ChangedPercent != 1.0 {
		t.Fatalf("unexpected diff stats: %+v", res)
	}
	if res.BoundingBox == nil || res.BoundingBox.X != 20 || res.BoundingBox.Y != 30 || res.BoundingBox.Width != 10 || res.BoundingBox.Height != 10 {
		t.Fatalf("unexpected bbox: %+v", res.BoundingBox)
	}
	if len(diffPNG) < 8 || string(diffPNG[1:4]) != "PNG" {
		t.Fatalf("expected valid diff PNG output, len=%d", len(diffPNG))
	}
}

func TestDiffPNGThresholdAndDimensionMismatch(t *testing.T) {
	c1 := color.RGBA{100, 100, 100, 255}
	c2 := color.RGBA{104, 100, 100, 255} // delta = 4
	p1 := makeTestPNG(t, 20, 20, c1, nil, c1)
	p2 := makeTestPNG(t, 20, 20, c2, nil, c2)

	r8, _, err := DiffPNG(p1, p2, DiffOptions{Threshold: 8})
	if err != nil || !r8.Identical {
		t.Fatalf("delta 4 should be ignored at threshold 8: %+v err=%v", r8, err)
	}
	r2, _, err := DiffPNG(p1, p2, DiffOptions{Threshold: 2})
	if err != nil || r2.Identical || r2.ChangedPixels != 400 {
		t.Fatalf("delta 4 should trigger at threshold 2: %+v err=%v", r2, err)
	}

	// Dimension mismatch: 20x20 vs 30x20 -> 200 extra pixels
	pWide := makeTestPNG(t, 30, 20, c1, nil, c1)
	rm, _, err := DiffPNG(p1, pWide, DiffOptions{Threshold: 8})
	if err != nil || !rm.DimensionMismatch || rm.Identical || rm.ChangedPixels != 200 {
		t.Fatalf("unexpected dimension mismatch result: %+v err=%v", rm, err)
	}
}
