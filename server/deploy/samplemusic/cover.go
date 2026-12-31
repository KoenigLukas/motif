package main

import (
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"math/rand/v2"
	"os"
)

const coverSize = 720

// palettes are four colours each: ground, far, near, accent.
var palettes = [][4][3]float64{
	{{244, 226, 207}, {232, 149, 111}, {122, 62, 72}, {250, 246, 235}},
	{{24, 32, 58}, {84, 70, 140}, {230, 108, 130}, {252, 206, 160}},
	{{205, 222, 214}, {112, 158, 146}, {36, 74, 82}, {240, 138, 93}},
	{{238, 238, 230}, {168, 178, 190}, {58, 68, 88}, {218, 84, 72}},
	{{30, 26, 32}, {120, 44, 60}, {226, 90, 60}, {248, 200, 120}},
	{{214, 228, 240}, {126, 164, 204}, {44, 72, 120}, {250, 214, 150}},
	{{250, 236, 240}, {232, 160, 184}, {120, 70, 120}, {90, 170, 170}},
	{{18, 42, 40}, {40, 96, 84}, {150, 190, 130}, {244, 226, 170}},
	{{236, 224, 200}, {196, 160, 104}, {92, 78, 60}, {70, 120, 130}},
	{{40, 36, 74}, {70, 110, 190}, {120, 210, 220}, {250, 250, 250}},
}

func writeCover(path string, seed uint64) error {
	rng := rand.New(rand.NewPCG(seed*31+7, 11)) // #nosec G404 -- a drawing.
	p := palettes[int(seed*7+3)%len(palettes)]  // #nosec G115 -- small.
	img := image.NewRGBA(image.Rect(0, 0, coverSize, coverSize))
	kind := int(seed) % 7 // #nosec G115 -- small.
	cx, cy := .3+.4*rng.Float64(), .3+.35*rng.Float64()
	rad, turn := .14+.14*rng.Float64(), rng.Float64()*math.Pi
	f1, f2, ph := 1.5+2*rng.Float64(), 3+3*rng.Float64(), rng.Float64()*6
	for y := range coverSize {
		for x := range coverSize {
			u, v := float64(x)/coverSize, float64(y)/coverSize
			c := mix(p[0], p[1], smooth(0, 1.3, v)*.55)
			d := math.Hypot(u-cx, v-cy)
			switch kind {
			case 0: // a sun behind hills
				c = mix(c, p[3], edge(rad, d))
				for h := range 4 {
					k := float64(h)
					top := .52 + .12*k + .05*math.Sin(u*f1*3+ph+k*2) + .03*math.Sin(u*f2*3+k*5)
					c = mix(c, mix(p[1], p[2], k/3), edge(0, top-v))
				}
			case 1: // rings
				ring := math.Sin(d*46 + ph)
				c = mix(c, p[2], smooth(-.1, .1, ring)*smooth(.62, .4, d))
				c = mix(c, p[3], edge(rad*.6, d))
			case 2: // slanted bands
				s := u*math.Cos(turn) + v*math.Sin(turn)
				i := math.Floor(s*7 + ph)
				c = mix(p[int(math.Abs(i))%3], p[(int(math.Abs(i))+1)%3], .3+.4*v)
				c = mix(c, p[3], edge(rad, d))
			case 3: // soft clouds of colour
				w := .5 + .5*math.Sin(u*f1*2+ph+math.Sin(v*f2+ph)*1.4)
				z := .5 + .5*math.Cos(v*f1*2.4-ph+math.Sin(u*f2)*1.2)
				c = mix(mix(p[0], p[1], w), p[2], z*z*.9)
				c = mix(c, p[3], math.Pow(w*z, 5))
			case 4: // half circles in a grid
				gx, gy := math.Floor(u*4), math.Floor(v*4)
				lu, lv := u*4-gx, v*4-gy
				q := int(gx*3+gy*5+float64(seed)) % 4
				centre := [4][2]float64{{0, 0}, {1, 0}, {0, 1}, {1, 1}}[q]
				c = mix(p[(q+1)%2], p[2], edge(1, math.Hypot(lu-centre[0], lv-centre[1])))
				if q == 3 {
					c = mix(c, p[3], edge(.55, math.Hypot(lu-centre[0], lv-centre[1])))
				}
			case 5: // a moon over water
				c = mix(p[2], p[1], v)
				c = mix(c, p[3], edge(rad, math.Hypot(u-.5, v-.34)))
				if v > .6 {
					wave := math.Sin(v*180+math.Sin(u*20)*1.5) * smooth(.36, .0, math.Abs(u-.5)-(v-.6)*.25)
					c = mix(mix(p[2], p[0], .1), p[3], smooth(.1, .5, wave)*.8)
				}
			default: // folded paper
				t := math.Atan2(v-cy, u-cx) + turn
				i := math.Floor(t / (math.Pi / 5))
				c = mix(p[int(math.Abs(i))%4], p[0], .15+.5*d)
			}
			// A little grain, as print has it.
			g := (rng.Float64() - .5) * 9
			img.SetRGBA(x, y, color.RGBA{clamp(c[0] + g), clamp(c[1] + g), clamp(c[2] + g), 255})
		}
	}
	f, err := os.Create(path) // #nosec G304 -- a folder this program made.
	if err != nil {
		return err
	}
	return errors.Join(jpeg.Encode(f, img, &jpeg.Options{Quality: 82}), f.Close(), os.Chmod(path, 0o644)) // #nosec G302 -- the server reads it.
}

func edge(r, d float64) float64 { return smooth(r, r-.004, d) }

func smooth(a, b, x float64) float64 {
	t := min(1, max(0, (x-a)/(b-a)))
	return t * t * (3 - 2*t)
}

func mix(a, b [3]float64, t float64) [3]float64 {
	for i := range a {
		a[i] += (b[i] - a[i]) * t
	}
	return a
}

func clamp(v float64) uint8 { return uint8(min(255, max(0, v))) }
