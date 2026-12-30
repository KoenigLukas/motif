package library

import (
	"image"
	"image/color"
	"math"
	"sync"
	"testing"

	"golang.org/x/image/draw"
)

// waves is a smooth coloured picture, in which a scaler that shifts or mixes up
// a plane shows.
func waves(w, h int) *image.RGBA {
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	wave := func(at, length float64) uint8 { return uint8(128 + 100*math.Sin(at/length)) }
	for y := range h {
		for x := range w {
			m.SetRGBA(x, y, color.RGBA{wave(float64(x), 60), wave(float64(y), 45), wave(float64(x+y), 80), 255})
		}
	}
	return m
}

func inYCbCr(src image.Image, ratio image.YCbCrSubsampleRatio) *image.YCbCr {
	b := src.Bounds()
	m := image.NewYCbCr(b, ratio)
	for y := range b.Dy() {
		for x := range b.Dx() {
			c := color.YCbCrModel.Convert(src.At(x, y)).(color.YCbCr)
			m.Y[m.YOffset(x, y)], m.Cb[m.COffset(x, y)], m.Cr[m.COffset(x, y)] = c.Y, c.Cb, c.Cr
		}
	}
	return m
}

// Verifies: FR-AUDIO-021 (the scaler of small covers draws what the reference
// draws, for every kind of picture a decoder returns)
func TestScaleToLooksLikeTheReference(t *testing.T) {
	picture := waves(351, 452)
	grey := image.NewGray(picture.Rect)
	draw.Draw(grey, grey.Rect, picture, image.Point{}, draw.Src)
	sources := map[string]image.Image{"RGBA": picture, "grey": grey}
	for _, ratio := range []image.YCbCrSubsampleRatio{image.YCbCrSubsampleRatio444, image.YCbCrSubsampleRatio422,
		image.YCbCrSubsampleRatio420, image.YCbCrSubsampleRatio440, image.YCbCrSubsampleRatio411, image.YCbCrSubsampleRatio410} {
		sources[ratio.String()] = inYCbCr(picture, ratio)
	}
	for name, src := range sources {
		for _, to := range []image.Point{{X: 256, Y: 330}, {X: 116, Y: 150}} {
			got := scaleTo(src, to)
			if got.Bounds() != (image.Rectangle{Max: to}) {
				t.Fatalf("%s: bounds %v, want %v", name, got.Bounds(), to)
			}
			want := image.NewRGBA(image.Rectangle{Max: to})
			draw.CatmullRom.Scale(want, want.Rect, src, src.Bounds(), draw.Src, nil)
			sum, worst := 0.0, 0.0
			for y := range to.Y {
				for x := range to.X {
					r, g, b, a := got.At(x, y).RGBA()
					w := want.RGBAAt(x, y)
					if a != 0xFFFF {
						t.Fatalf("%s: the pixel %d, %d is not opaque", name, x, y)
					}
					for _, d := range []float64{float64(r>>8) - float64(w.R), float64(g>>8) - float64(w.G), float64(b>>8) - float64(w.B)} {
						sum, worst = sum+math.Abs(d), max(worst, math.Abs(d))
					}
				}
			}
			if mean := sum / float64(3*to.X*to.Y); mean > 1.5 || worst > 12 {
				t.Errorf("%s to %v: differs by %.2f on average and %.0f at most", name, to, mean, worst)
			}
		}
	}
}

// Verifies: FR-AUDIO-021 (an area of one colour keeps it, up to the edges)
func TestScaleKeepsFlatColour(t *testing.T) {
	for _, v := range []uint8{0, 1, 127, 254, 255} {
		src := image.NewGray(image.Rect(0, 0, 1023, 777))
		for i := range src.Pix {
			src.Pix[i] = v
		}
		for i, got := range scaleGray(src, image.Pt(674, 512)).Pix {
			if got != v {
				t.Fatalf("pixel %d of a picture of %d is %d", i, v, got)
			}
		}
	}
}

// Verifies: NFR-SEC-001, FR-AUDIO-021 (pictures shrunk at once share the bound
// on memory and give all of it back)
func TestShrinkCoverSeveralAtOnce(t *testing.T) {
	photo := encodeJPEG(t, noise(image.NewRGBA(image.Rect(0, 0, 1000, 800)), solid))
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() {
			if small, ok := ShrinkCover(nil, photo); !ok || len(small) >= len(photo) {
				t.Errorf("shrunk = %v, %d bytes of %d", ok, len(small), len(photo))
			}
		})
	}
	wg.Wait()
	ShrinkCover(nil, append([]byte("no picture"), photo...))
	if !shrinking.TryAcquire(maxShrinkWork) {
		t.Fatal("memory is still held")
	}
	shrinking.Release(maxShrinkWork)
}
