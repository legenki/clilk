package browser

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"path/filepath"
	"time"

	"github.com/legenki/clilk/internal/state"
)

const DefaultDiffThreshold = 8

type DiffOptions struct {
	Threshold     int
	GenerateImage bool
}

type BoundingBox struct {
	X      int `json:"x"`
	Y      int `json:"y"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

type DiffResult struct {
	Identical         bool         `json:"identical"`
	DimensionMismatch bool         `json:"dimension_mismatch,omitempty"`
	BeforeWidth       int          `json:"before_width"`
	BeforeHeight      int          `json:"before_height"`
	AfterWidth        int          `json:"after_width"`
	AfterHeight       int          `json:"after_height"`
	TotalPixels       int          `json:"total_pixels"`
	ChangedPixels     int          `json:"changed_pixels"`
	ChangedPercent    float64      `json:"changed_percent"`
	Threshold         int          `json:"threshold"`
	BoundingBox       *BoundingBox `json:"bounding_box,omitempty"`
	DiffImagePath     string       `json:"diff_image_path,omitempty"`
	BeforePath        string       `json:"before_path,omitempty"`
	AfterPath         string       `json:"after_path,omitempty"`
	DurationMs        float64      `json:"duration_ms"`
}

func BaselinePath(projectRoot string) string {
	return filepath.Join(projectRoot, state.StateDirName, "baseline.png")
}

// DiffPNG compares two PNG images pixel-by-pixel with per-channel tolerance (0-255).
// When opts.GenerateImage is true, it also encodes a highlighted visual diff PNG.
func DiffPNG(beforeBytes, afterBytes []byte, opts DiffOptions) (*DiffResult, []byte, error) {
	t0 := time.Now()

	img1, err := png.Decode(bytes.NewReader(beforeBytes))
	if err != nil {
		return nil, nil, fmt.Errorf("decode before PNG: %w", err)
	}
	img2, err := png.Decode(bytes.NewReader(afterBytes))
	if err != nil {
		return nil, nil, fmt.Errorf("decode after PNG: %w", err)
	}

	threshold := opts.Threshold
	if threshold < 0 {
		threshold = 0
	}
	if threshold > 255 {
		threshold = 255
	}

	b1 := img1.Bounds()
	b2 := img2.Bounds()
	w1, h1 := b1.Dx(), b1.Dy()
	w2, h2 := b2.Dx(), b2.Dy()

	maxW := w1
	if w2 > maxW {
		maxW = w2
	}
	maxH := h1
	if h2 > maxH {
		maxH = h2
	}

	var diffImg *image.RGBA
	if opts.GenerateImage && maxW > 0 && maxH > 0 {
		diffImg = image.NewRGBA(image.Rect(0, 0, maxW, maxH))
	}

	rgba1, isRGBA1 := img1.(*image.RGBA)
	rgba2, isRGBA2 := img2.(*image.RGBA)
	nrgba1, isNRGBA1 := img1.(*image.NRGBA)
	nrgba2, isNRGBA2 := img2.(*image.NRGBA)

	getPixel1 := func(x, y int) (r, g, b, a uint8, ok bool) {
		if x >= w1 || y >= h1 {
			return 0, 0, 0, 0, false
		}
		if isRGBA1 {
			off := rgba1.PixOffset(b1.Min.X+x, b1.Min.Y+y)
			return rgba1.Pix[off], rgba1.Pix[off+1], rgba1.Pix[off+2], rgba1.Pix[off+3], true
		}
		if isNRGBA1 {
			off := nrgba1.PixOffset(b1.Min.X+x, b1.Min.Y+y)
			return nrgba1.Pix[off], nrgba1.Pix[off+1], nrgba1.Pix[off+2], nrgba1.Pix[off+3], true
		}
		rr, gg, bb, aa := img1.At(b1.Min.X+x, b1.Min.Y+y).RGBA()
		return uint8(rr >> 8), uint8(gg >> 8), uint8(bb >> 8), uint8(aa >> 8), true
	}

	getPixel2 := func(x, y int) (r, g, b, a uint8, ok bool) {
		if x >= w2 || y >= h2 {
			return 0, 0, 0, 0, false
		}
		if isRGBA2 {
			off := rgba2.PixOffset(b2.Min.X+x, b2.Min.Y+y)
			return rgba2.Pix[off], rgba2.Pix[off+1], rgba2.Pix[off+2], rgba2.Pix[off+3], true
		}
		if isNRGBA2 {
			off := nrgba2.PixOffset(b2.Min.X+x, b2.Min.Y+y)
			return nrgba2.Pix[off], nrgba2.Pix[off+1], nrgba2.Pix[off+2], nrgba2.Pix[off+3], true
		}
		rr, gg, bb, aa := img2.At(b2.Min.X+x, b2.Min.Y+y).RGBA()
		return uint8(rr >> 8), uint8(gg >> 8), uint8(bb >> 8), uint8(aa >> 8), true
	}

	changed := 0
	minX, minY := maxW, maxH
	maxX, maxY := -1, -1

	for y := 0; y < maxH; y++ {
		for x := 0; x < maxW; x++ {
			r1, g1, bl1, a1, ok1 := getPixel1(x, y)
			r2, g2, bl2, a2, ok2 := getPixel2(x, y)

			isDiff := false
			if !ok1 || !ok2 {
				isDiff = true
			} else {
				d := maxDiff4(r1, r2, g1, g2, bl1, bl2, a1, a2)
				if d > threshold {
					isDiff = true
				}
			}

			if isDiff {
				changed++
				if x < minX {
					minX = x
				}
				if y < minY {
					minY = y
				}
				if x > maxX {
					maxX = x
				}
				if y > maxY {
					maxY = y
				}
				if diffImg != nil {
					diffImg.SetRGBA(x, y, color.RGBA{R: 255, G: 45, B: 85, A: 255})
				}
			} else if diffImg != nil {
				// Dimmed grayscale (35% luminance) so changed regions pop visually
				lum := uint8((uint32(r2)*299 + uint32(g2)*587 + uint32(bl2)*114) / 1000)
				dim := uint8(uint32(lum) * 35 / 100)
				diffImg.SetRGBA(x, y, color.RGBA{R: dim, G: dim, B: dim, A: 255})
			}
		}
	}

	total := maxW * maxH
	pct := 0.0
	if total > 0 {
		pct = math.Round((float64(changed)/float64(total)*100.0)*1000.0) / 1000.0
	}

	var bbox *BoundingBox
	if changed > 0 && maxX >= minX && maxY >= minY {
		bbox = &BoundingBox{
			X:      minX,
			Y:      minY,
			Width:  maxX - minX + 1,
			Height: maxY - minY + 1,
		}
	}

	var outPNG []byte
	if diffImg != nil {
		var buf bytes.Buffer
		if err := png.Encode(&buf, diffImg); err != nil {
			return nil, nil, fmt.Errorf("encode diff PNG: %w", err)
		}
		outPNG = buf.Bytes()
	}

	elapsedMs := math.Round(float64(time.Since(t0).Microseconds())/10.0) / 100.0
	return &DiffResult{
		Identical:         changed == 0 && w1 == w2 && h1 == h2,
		DimensionMismatch: w1 != w2 || h1 != h2,
		BeforeWidth:       w1,
		BeforeHeight:      h1,
		AfterWidth:        w2,
		AfterHeight:       h2,
		TotalPixels:       total,
		ChangedPixels:     changed,
		ChangedPercent:    pct,
		Threshold:         threshold,
		BoundingBox:       bbox,
		DurationMs:        elapsedMs,
	}, outPNG, nil
}

func absDiff(a, b uint8) int {
	if a >= b {
		return int(a - b)
	}
	return int(b - a)
}

func maxDiff4(r1, r2, g1, g2, b1, b2, a1, a2 uint8) int {
	m := absDiff(r1, r2)
	if d := absDiff(g1, g2); d > m {
		m = d
	}
	if d := absDiff(b1, b2); d > m {
		m = d
	}
	if d := absDiff(a1, a2); d > m {
		m = d
	}
	return m
}
