package main

import (
	"encoding/binary"
	"math"
	"math/rand/v2"
)

const rate = 48000

// tune is what the synthesizer plays.
type tune struct {
	style   string
	seed    uint64
	seconds int
	gain    float64 // how loud, 1 is normal
}

// style is how one kind of music sounds.
type timbre struct {
	bpm             int
	chords          [][]int // semitones above the root, one chord per bar
	pad, keys, bass float64 // how loud each voice is
	drums           float64
	lead            float64
	arp             bool
	swing           float64
	bright          float64 // harmonics of the keys
	kick            string  // the steps of a bar of 16 with a kick, snare, hat
	snare, hat      string
	echo            float64
}

var (
	soft  = [][]int{{0, 4, 7, 11}, {9, 12, 16, 19}, {5, 9, 12, 16}, {7, 11, 14, 17}}
	minor = [][]int{{0, 3, 7, 10}, {8, 12, 15, 19}, {3, 7, 10, 14}, {10, 14, 17, 20}}
	jazzy = [][]int{{2, 5, 9, 12}, {7, 11, 14, 17}, {0, 4, 7, 11}, {9, 13, 16, 19}}
	drone = [][]int{{0, 7, 12, 14}, {0, 7, 12, 16}, {5, 12, 16, 19}, {0, 7, 11, 14}}
)

var sounds = map[string]timbre{
	"ambient":   {bpm: 60, chords: drone, pad: .5, lead: .12, bright: .2, echo: .5},
	"piano":     {bpm: 76, chords: soft, pad: .08, keys: .55, bass: .15, arp: true, bright: .35, echo: .25},
	"strings":   {bpm: 66, chords: minor, pad: .55, keys: .12, lead: .15, bright: .3, echo: .35},
	"synthwave": {bpm: 104, chords: minor, pad: .22, keys: .28, bass: .4, drums: .6, lead: .16, arp: true, bright: .8, echo: .3, kick: "x...x...x...x...", snare: "....x.......x...", hat: "..x...x...x...x."},
	"house":     {bpm: 122, chords: minor, pad: .15, keys: .34, bass: .45, drums: .8, bright: .6, echo: .2, kick: "x...x...x...x...", snare: "....x.......x...", hat: "..x...x...x...x."},
	"techno":    {bpm: 130, chords: drone, pad: .1, keys: .2, bass: .5, drums: .95, arp: true, bright: .9, echo: .35, kick: "x...x...x...x...", snare: "............x...", hat: "x.x.x.x.x.x.x.xx"},
	"lofi":      {bpm: 78, chords: jazzy, pad: .1, keys: .4, bass: .35, drums: .5, lead: .1, swing: .16, bright: .2, echo: .15, kick: "x.....x...x.....", snare: "....x.......x...", hat: "x.x.x.x.x.x.x.x."},
	"jazz":      {bpm: 132, chords: jazzy, keys: .4, bass: .4, drums: .28, lead: .2, swing: .3, bright: .3, echo: .12, kick: "x.......x.......", snare: "......x.......x.", hat: "x...x.x.x...x.x."},
	"latin":     {bpm: 98, chords: soft, keys: .42, bass: .42, drums: .5, lead: .14, bright: .45, echo: .12, kick: "x..x..x.x..x..x.", snare: "...x..x....x..x.", hat: "x.xxx.xxx.xxx.xx"},
	"soul":      {bpm: 88, chords: soft, pad: .15, keys: .38, bass: .42, drums: .55, lead: .12, swing: .08, bright: .4, echo: .15, kick: "x..x....x.x.....", snare: "....x.......x..x", hat: "x.x.x.x.x.x.x.x."},
	"rock":      {bpm: 126, chords: minor, pad: .1, keys: .42, bass: .45, drums: .8, lead: .14, bright: 1.3, echo: .1, kick: "x..x..x.x..x..x.", snare: "....x.......x...", hat: "x.x.x.x.x.x.x.x."},
}

func hz(note float64) float64 { return 440 * math.Pow(2, (note-69)/12) }

type mixer struct{ l, r []float32 }

// note adds one note with n harmonics, an attack and a decay.
func (m *mixer) note(at, dur, note, gain, attack, decay, bright, pan float64) {
	start, n := int(at*rate), int((dur+decay)*rate)
	f := hz(note)
	var amps [6]float64
	for h := range amps {
		amps[h] = math.Pow(bright*.6, float64(h)) / float64(h+1)
	}
	gl, gr := gain*math.Sqrt(.5-pan/2), gain*math.Sqrt(.5+pan/2)
	n = min(n, len(m.l)-start)
	fall := math.Exp(-.5 / math.Max(.2, decay) / rate)
	// Each harmonic is a point that turns by a fixed angle per sample, which
	// costs a small part of a sine.
	type turn struct{ s, c, ds, dc float64 }
	var all [6]turn
	turns := all[:0]
	for h, amp := range amps {
		if amp < .003 || f*float64(h+1) > 12000 {
			break
		}
		ds, dc := math.Sincos(2 * math.Pi * f * float64(h+1) / rate)
		turns = append(turns, turn{0, amp, ds, dc})
	}
	level := 1.0
	for i := range n {
		v := 0.0
		for h := range turns {
			p := &turns[h]
			p.s, p.c = p.s*p.dc+p.c*p.ds, p.c*p.dc-p.s*p.ds
			v += p.s
		}
		t := float64(i) / rate
		env := level * min(1, t/attack)
		if t > dur {
			e := max(0, 1-(t-dur)/decay)
			env *= e * e
		}
		m.l[start+i] += float32(v * env * gl)
		m.r[start+i] += float32(v * env * gr)
		level *= fall
	}
}

func (m *mixer) hit(at float64, kind byte, gain float64, rng *rand.Rand) {
	start := int(at * rate)
	length := map[byte]int{'k': rate / 4, 's': rate / 6, 'h': rate / 24}[kind]
	phase, last := 0.0, 0.0
	for i := 0; i < length && start+i < len(m.l); i++ {
		t := float64(i) / rate
		var v float64
		switch kind {
		case 'k':
			phase += (45 + 110*math.Exp(-t*38)) / rate
			v = math.Sin(2*math.Pi*phase) * math.Exp(-t*14) * 1.2
		case 's':
			phase += 185.0 / rate
			v = (rng.Float64()*2-1)*math.Exp(-t*24)*.5 + math.Sin(2*math.Pi*phase)*math.Exp(-t*30)*.4
		default:
			n := rng.Float64()*2 - 1
			v = (n - last) * math.Exp(-t*90) * .22
			last = n
		}
		m.l[start+i] += float32(v * gain)
		m.r[start+i] += float32(v * gain)
	}
}

// render plays the song: 16-bit little-endian stereo.
func (s tune) render() []byte {
	d := sounds[s.style]
	rng := rand.New(rand.NewPCG(s.seed, 99)) // #nosec G404 -- invented music.
	m := &mixer{l: make([]float32, s.seconds*rate), r: make([]float32, s.seconds*rate)}
	root := float64(48 + rng.IntN(9))
	bpm := float64(d.bpm) * (.94 + .12*rng.Float64())
	step := 60 / bpm / 4
	bar := step * 16
	scale := []int{0, 2, 4, 7, 9, 12, 14, 16}
	if d.chords[0][1] == 3 {
		scale = []int{0, 3, 5, 7, 10, 12, 15, 17}
	}
	shift := rng.IntN(len(d.chords))
	bars := int(float64(s.seconds)/bar) + 1
	melody := make([]int, 8)
	for i := range melody {
		melody[i] = rng.IntN(len(scale))
	}
	for b := range bars {
		at := float64(b) * bar
		chord := d.chords[(b+shift)%len(d.chords)]
		full := b >= 2 && b < bars-2
		if d.pad > 0 {
			for i, c := range chord {
				m.note(at, bar*.95, root+float64(c), d.pad*.2, .5, 1.2, d.bright*.6, float64(i)*.4-.6)
			}
		}
		if d.keys > 0 && b > 0 {
			if d.arp {
				for i := 0; i < 16; i += 2 {
					c := chord[(i/2+b)%len(chord)] + 12*((i/4)%2)
					m.note(at+float64(i)*step, step*1.5, root+float64(c), d.keys*.3*(.8+.4*rng.Float64()), .006, .7, d.bright, .5*math.Sin(float64(i+b)))
				}
			} else {
				for _, h := range []int{0, 6, 10} {
					if rng.IntN(5) == 0 {
						continue
					}
					for i, c := range chord {
						m.note(at+(float64(h)+d.swing*float64(h%2))*step+float64(i)*.006, step*3, root+float64(c), d.keys*.18, .008, .6, d.bright, float64(i)*.25-.35)
					}
				}
			}
		}
		if d.bass > 0 && b > 0 {
			for _, h := range []int{0, 3, 6, 8, 11, 14} {
				if rng.IntN(3) == 0 && h != 0 {
					continue
				}
				n := chord[0]
				if h == 11 {
					n = chord[2]
				}
				m.note(at+float64(h)*step, step*1.6, root-24+float64(n%12), d.bass*.5, .008, .15, .7, 0)
			}
		}
		if d.lead > 0 && b%4 != 0 {
			for i, n := range melody {
				if (i+b)%3 == 0 {
					continue
				}
				m.note(at+float64(i*2)*step, step*2, root+12+float64(scale[(n+b/4)%len(scale)]), d.lead*.45, .03, .6, d.bright*.7, .2)
			}
		}
		if d.drums > 0 && full {
			for i := range 16 {
				t := at + (float64(i)+d.swing*float64(i%2))*step
				if d.kick[i] == 'x' {
					m.hit(t, 'k', d.drums*.55, rng)
				}
				if d.snare[i] == 'x' {
					m.hit(t, 's', d.drums*.45, rng)
				}
				if d.hat[i] == 'x' {
					m.hit(t, 'h', d.drums*.6, rng)
				}
			}
		}
	}
	// An echo from side to side, a soft limit, and a fade at both ends.
	delay := int(step * 3 * rate)
	echo := float32(d.echo * .6)
	peak := 0.0
	for i := range m.l {
		if i >= delay {
			m.l[i] += echo * m.r[i-delay]
			m.r[i] += echo * m.l[i-delay]
		}
		peak = max(peak, math.Abs(float64(m.l[i])), math.Abs(float64(m.r[i])))
	}
	out := make([]byte, len(m.l)*4)
	for i := range m.l {
		fade := min(1, float64(i)/(rate*.05), float64(len(m.l)-i)/(rate*2.5))
		for c, v := range []float32{m.l[i], m.r[i]} {
			v := math.Tanh(float64(v)/peak*1.5*max(1, s.gain)) * .7 * min(1.35, s.gain) * fade
			binary.LittleEndian.PutUint16(out[i*4+c*2:], uint16(int16(v*32000))) // #nosec G115 -- below 1.
		}
	}
	return out
}
