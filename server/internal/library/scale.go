package library

import (
	"image"
	"math"
)

// The scaler of small covers (ADR 0169): Catmull-Rom in whole numbers on one
// plane of bytes at a time. The planes of a JPEG are scaled as they are stored,
// so nothing is converted to RGB and back, which takes most of the time of
// draw.CatmullRom.

const (
	// weightBits are the fraction bits of a weight.
	weightBits = 14
	// rowBits are the fraction bits kept between the two passes. A value after
	// the first pass lies between -0.4 and 1.4 times 255, which fits an int16.
	rowBits = 6
)

// plane is one channel of a picture: the byte of the pixel (x, y) is at
// y*stride + x*step.
type plane struct {
	pix          []byte
	stride, step int
	w, h         int
}

// taps are the source samples of one target sample: the weights, whose sum is
// 1<<weightBits, belong to the samples from first on.
type taps struct {
	first   int
	weights []int32
}

// catmullRom is the kernel of draw.CatmullRom.
func catmullRom(t float64) float64 {
	switch t = math.Abs(t); {
	case t < 1:
		return (1.5*t-2.5)*t*t + 1
	case t < 2:
		return ((-0.5*t+2.5)*t-4)*t + 2
	}
	return 0
}

// tapsOf gives the taps of n target samples from src source samples, where a
// target sample is as long as scale source samples.
func tapsOf(n, src int, scale float64) []taps {
	wide := max(scale, 1)
	out := make([]taps, n)
	for i := range out {
		centre := (float64(i)+0.5)*scale - 0.5
		first := min(max(int(math.Ceil(centre-2*wide)), 0), src-1)
		last := max(min(int(math.Floor(centre+2*wide)), src-1), first)
		weights := make([]float64, last-first+1)
		sum := 0.0
		for k := range weights {
			weights[k] = catmullRom((float64(first+k) - centre) / wide)
			sum += weights[k]
		}
		t := taps{first: first, weights: make([]int32, len(weights))}
		rest, largest := int32(1<<weightBits), 0
		for k, w := range weights {
			t.weights[k] = int32(math.Round(w / sum * (1 << weightBits)))
			rest -= t.weights[k]
			if t.weights[k] > t.weights[largest] {
				largest = k
			}
		}
		t.weights[largest] += rest // so that a flat picture stays flat
		out[i] = t
	}
	return out
}

// scalePlane scales src to dst. scaleX and scaleY are the lengths of a target
// sample in source samples.
func scalePlane(dst, src plane, scaleX, scaleY float64) {
	columns, rows := tapsOf(dst.w, src.w, scaleX), tapsOf(dst.h, src.h, scaleY)
	between := make([]int16, dst.w*src.h)
	for y := range src.h {
		row, line := src.pix[y*src.stride:], between[y*dst.w:(y+1)*dst.w]
		if src.step == 1 {
			for x, t := range columns {
				from := row[t.first : t.first+len(t.weights)]
				sum := int32(1 << (weightBits - rowBits - 1))
				for k, w := range t.weights {
					sum += w * int32(from[k])
				}
				line[x] = int16(sum >> (weightBits - rowBits))
			}
			continue
		}
		for x, t := range columns {
			sum, at := int32(1<<(weightBits-rowBits-1)), t.first*src.step
			for _, w := range t.weights {
				sum += w * int32(row[at])
				at += src.step
			}
			line[x] = int16(sum >> (weightBits - rowBits))
		}
	}
	sums := make([]int32, dst.w)
	for y, t := range rows {
		for x := range sums {
			sums[x] = 1 << (weightBits + rowBits - 1)
		}
		for k, w := range t.weights {
			line := between[(t.first+k)*dst.w:][:len(sums)]
			for x, v := range line {
				sums[x] += w * int32(v)
			}
		}
		to := dst.pix[y*dst.stride:]
		for x, sum := range sums {
			to[x*dst.step] = uint8(min(max(sum>>(weightBits+rowBits), 0), 255))
		}
	}
}

// scaleGray, scaleYCbCr and scaleOpaque scale src to the size to.
func scaleGray(src *image.Gray, to image.Point) *image.Gray {
	dst := image.NewGray(image.Rectangle{Max: to})
	size := src.Rect.Size()
	scalePlane(plane{dst.Pix, dst.Stride, 1, to.X, to.Y}, plane{src.Pix, src.Stride, 1, size.X, size.Y},
		ratio(size.X, to.X), ratio(size.Y, to.Y))
	return dst
}

// scaleOpaque takes a picture without transparency only.
func scaleOpaque(src *image.RGBA, to image.Point) *image.RGBA {
	dst := image.NewRGBA(image.Rectangle{Max: to})
	size := src.Rect.Size()
	for c := range 3 {
		scalePlane(plane{dst.Pix[c:], dst.Stride, 4, to.X, to.Y}, plane{src.Pix[c:], src.Stride, 4, size.X, size.Y},
			ratio(size.X, to.X), ratio(size.Y, to.Y))
	}
	for i := 3; i < len(dst.Pix); i += 4 {
		dst.Pix[i] = 0xFF
	}
	return dst
}

// scaleYCbCr gives the subsampling that jpeg.Encode writes (4:2:0).
func scaleYCbCr(src *image.YCbCr, to image.Point) *image.YCbCr {
	dst := image.NewYCbCr(image.Rectangle{Max: to}, image.YCbCrSubsampleRatio420)
	size := src.Rect.Size()
	x, y := ratio(size.X, to.X), ratio(size.Y, to.Y)
	scalePlane(plane{dst.Y, dst.YStride, 1, to.X, to.Y}, plane{src.Y, src.YStride, 1, size.X, size.Y}, x, y)
	// A colour sample covers two target pixels and subX by subY source pixels.
	subX, subY := subsampling(src.SubsampleRatio)
	from := plane{nil, src.CStride, 1, (size.X + subX - 1) / subX, (size.Y + subY - 1) / subY}
	into := plane{nil, dst.CStride, 1, (to.X + 1) / 2, (to.Y + 1) / 2}
	for _, c := range [][2][]byte{{dst.Cb, src.Cb}, {dst.Cr, src.Cr}} {
		into.pix, from.pix = c[0], c[1]
		scalePlane(into, from, 2*x/float64(subX), 2*y/float64(subY))
	}
	return dst
}

func ratio(from, to int) float64 { return float64(from) / float64(to) }

// subsampling is how many pixels one colour sample covers in each direction.
func subsampling(r image.YCbCrSubsampleRatio) (x, y int) {
	switch r {
	case image.YCbCrSubsampleRatio422:
		return 2, 1
	case image.YCbCrSubsampleRatio420:
		return 2, 2
	case image.YCbCrSubsampleRatio440:
		return 1, 2
	case image.YCbCrSubsampleRatio411:
		return 4, 1
	case image.YCbCrSubsampleRatio410:
		return 4, 2
	}
	return 1, 1
}
