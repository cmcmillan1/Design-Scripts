package main

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"math"
)

// Thumb.jpg is the preview the Concepts gallery shows before a drawing is
// opened. The app saves a screen-sized JPEG; the app replaces it on its next
// save, so a simple anti-aliased line render is enough.

const thumbW, thumbH = 2048, 1536

type thumbStroke struct {
	pts    []wPoint
	closed bool
	color  string
	alpha  float64
	width  float64 // pt
}

func renderThumb(strokes []thumbStroke, pageW, pageH float32) ([]byte, error) {
	img := image.NewRGBA(image.Rect(0, 0, thumbW, thumbH))
	for i := range img.Pix {
		img.Pix[i] = 0xff
	}
	// fit the page (or, if empty, the strokes) with a margin, world origin centred
	halfW, halfH := float64(pageW)/2, float64(pageH)/2
	if halfW <= 0 || halfH <= 0 {
		for _, s := range strokes {
			for _, p := range s.pts {
				halfW = math.Max(halfW, math.Abs(float64(p.x)))
				halfH = math.Max(halfH, math.Abs(float64(p.y)))
			}
		}
	}
	scale := 1.0
	if halfW > 0 && halfH > 0 {
		scale = math.Min(thumbW*0.45/halfW, thumbH*0.45/halfH)
	}
	cx, cy := float64(thumbW)/2, float64(thumbH)/2
	px := func(p wPoint) (float64, float64) { return cx + float64(p.x)*scale, cy - float64(p.y)*scale }

	for _, s := range strokes {
		r, g, b := hexRGB(s.color)
		col := [3]float64{r * 255, g * 255, b * 255}
		rad := math.Max(0.5, s.width*scale/2)
		n := len(s.pts)
		segs := n - 1
		if s.closed {
			segs = n
		}
		for i := 0; i < segs; i++ {
			x0, y0 := px(s.pts[i])
			x1, y1 := px(s.pts[(i+1)%n])
			drawSegment(img, x0, y0, x1, y1, rad, col, s.alpha)
		}
	}
	var buf bytes.Buffer
	err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85})
	return buf.Bytes(), err
}

// drawSegment paints a round-capped line with a 1 px anti-aliased edge.
func drawSegment(img *image.RGBA, x0, y0, x1, y1, rad float64, col [3]float64, alpha float64) {
	minX := int(math.Floor(math.Min(x0, x1) - rad - 1))
	maxX := int(math.Ceil(math.Max(x0, x1) + rad + 1))
	minY := int(math.Floor(math.Min(y0, y1) - rad - 1))
	maxY := int(math.Ceil(math.Max(y0, y1) + rad + 1))
	minX, minY = max(minX, 0), max(minY, 0)
	maxX, maxY = min(maxX, thumbW-1), min(maxY, thumbH-1)
	dx, dy := x1-x0, y1-y0
	l2 := dx*dx + dy*dy
	for y := minY; y <= maxY; y++ {
		for x := minX; x <= maxX; x++ {
			fx, fy := float64(x)+0.5, float64(y)+0.5
			t := 0.0
			if l2 > 0 {
				t = math.Max(0, math.Min(1, ((fx-x0)*dx+(fy-y0)*dy)/l2))
			}
			d := math.Hypot(fx-(x0+t*dx), fy-(y0+t*dy))
			cov := math.Max(0, math.Min(1, rad+0.5-d))
			if cov == 0 {
				continue
			}
			a := cov * alpha
			c := img.RGBAAt(x, y)
			img.SetRGBA(x, y, color.RGBA{
				uint8(float64(c.R)*(1-a) + col[0]*a + 0.5),
				uint8(float64(c.G)*(1-a) + col[1]*a + 0.5),
				uint8(float64(c.B)*(1-a) + col[2]*a + 0.5),
				0xff,
			})
		}
	}
}
