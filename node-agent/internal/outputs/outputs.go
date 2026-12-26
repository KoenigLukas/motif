// Package outputs lists the audio outputs the node offers, read from the
// /proc/asound tree (ADR 0075 points 1 to 3). It never opens /dev.
package outputs

import (
	"errors"
	"io/fs"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/KoenigLukas/motif/node-agent/internal/contract/nodeapi"
)

// Default is the output a node plays on until one is chosen.
const Default = "analog"

// Output is one selectable output: an OutputId and its label.
type Output struct {
	ID    string
	Label string
}

const (
	maxLabel = nodeapi.RuleNodeOutputsOutputsItemLabelMaxLength
	// maxID is the length bound inside the OutputId pattern (nodeapi.RuleOutputId,
	// {1,64}); the generator emits a pattern's bounds only as the pattern.
	maxID = 64

	rankAnalog = 0
	rankHDMI0  = 1
	rankHDMI1  = 2
	rankUSB    = 3
	rankOther  = 4
)

var (
	cardDir = regexp.MustCompile(`^card(\d+)$`)
	badID   = regexp.MustCompile(`[^A-Za-z0-9._:-]`)
	usbID   = regexp.MustCompile(`^[0-9a-fA-F]{4}:[0-9a-fA-F]{4}$`)
)

type candidate struct {
	rank   int
	num    int
	id     string
	label  string
	usbBus string
	cardID string
}

// List returns the outputs found under fsys, which is rooted at /proc/asound.
// A missing tree gives an empty list; a malformed card is skipped.
func List(fsys fs.FS) ([]Output, error) {
	cands, err := candidates(fsys)
	if err != nil {
		return nil, err
	}
	out := make([]Output, 0, len(cands))
	for _, c := range cands {
		out = append(out, Output{ID: c.id, Label: c.label})
	}
	return out, nil
}

// Kind is the kind of an output, which decides the ALSA plugin of its device.
type Kind string

// The kinds of output.
const (
	KindAnalog Kind = "analog"
	KindHDMI   Kind = "hdmi"
	KindUSB    Kind = "usb"
	KindOther  Kind = "other"
)

// Card names the ALSA card behind an output.
type Card struct {
	// ID is the ALSA card ID (the content of /proc/asound/cardN/id), never
	// the card number, which shifts with snd-aloop and USB devices.
	ID   string
	Kind Kind
}

// ErrNoOutput is returned by Resolve for an output the node does not offer.
var ErrNoOutput = errors.New("no such output")

// Resolve returns the ALSA card behind output id, read from fsys (rooted at
// /proc/asound). It gives ErrNoOutput when the output is not listed.
func Resolve(fsys fs.FS, id string) (Card, error) {
	cands, err := candidates(fsys)
	if err != nil {
		return Card{}, err
	}
	for _, c := range cands {
		if c.id != id {
			continue
		}
		k := KindOther
		switch c.rank {
		case rankAnalog:
			k = KindAnalog
		case rankHDMI0, rankHDMI1:
			k = KindHDMI
		case rankUSB:
			k = KindUSB
		}
		return Card{ID: c.cardID, Kind: k}, nil
	}
	return Card{}, ErrNoOutput
}

func candidates(fsys fs.FS) ([]candidate, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	names := cardNames(fsys)
	var cands []candidate
	for _, e := range entries {
		m := cardDir.FindStringSubmatch(e.Name())
		if m == nil || !e.IsDir() {
			continue
		}
		n, _ := strconv.Atoi(m[1])
		if c, ok := inspect(fsys, e.Name(), n, names[n]); ok {
			cands = append(cands, c)
		}
	}
	sort.SliceStable(cands, func(i, j int) bool {
		a, b := cands[i], cands[j]
		if a.rank != b.rank {
			return a.rank < b.rank
		}
		if a.rank == rankUSB && a.usbBus != b.usbBus {
			return a.usbBus < b.usbBus
		}
		return a.num < b.num
	})
	seen := map[string]int{}
	for i := range cands {
		c := &cands[i]
		id := c.id
		seen[id]++
		if k := seen[id]; k > 1 {
			suffix := "-" + strconv.Itoa(k)
			if len(id)+len(suffix) > maxID {
				id = id[:maxID-len(suffix)]
			}
			id += suffix
		}
		c.id = id
	}
	return cands, nil
}

func inspect(fsys fs.FS, dir string, num int, name string) (candidate, bool) {
	if !hasPlayback(fsys, dir) {
		return candidate{}, false
	}
	idRaw, err := fs.ReadFile(fsys, path.Join(dir, "id"))
	if err != nil {
		return candidate{}, false
	}
	cid := strings.TrimSpace(string(idRaw))
	c := candidate{num: num, cardID: cid}
	switch cid {
	case "Headphones":
		c.rank, c.id, c.label = rankAnalog, Default, "Analog jack"
	case "vc4hdmi0", "vc4hdmi1":
		if !hdmiSink(fsys, dir) {
			return candidate{}, false
		}
		if cid == "vc4hdmi0" {
			c.rank, c.id, c.label = rankHDMI0, "hdmi0", "HDMI 1"
		} else {
			c.rank, c.id, c.label = rankHDMI1, "hdmi1", "HDMI 2"
		}
	default:
		if raw, err := fs.ReadFile(fsys, path.Join(dir, "usbid")); err == nil {
			usb := strings.TrimSpace(string(raw))
			if usbID.MatchString(usb) {
				id := strings.ToLower(strings.ReplaceAll(usb, ":", "-"))
				bus, _ := fs.ReadFile(fsys, path.Join(dir, "usbbus"))
				c.rank, c.id = rankUSB, "usb-"+id
				c.usbBus = strings.TrimSpace(string(bus))
				c.label = label(name, c.id)
				return c, true
			}
		}
		id := badID.ReplaceAllString(cid, "")
		if len(id) > maxID {
			id = id[:maxID]
		}
		if id == "" {
			return candidate{}, false
		}
		c.rank, c.id = rankOther, id
		c.label = label(name, id)
	}
	return c, true
}

func label(name, fallback string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		name = fallback
	}
	if r := []rune(name); len(r) > maxLabel {
		name = string(r[:maxLabel])
	}
	return name
}

func hasPlayback(fsys fs.FS, dir string) bool {
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		n := e.Name()
		if e.IsDir() && strings.HasPrefix(n, "pcm") && strings.HasSuffix(n, "p") {
			return true
		}
	}
	return false
}

func hdmiSink(fsys fs.FS, dir string) bool {
	raw, err := fs.ReadFile(fsys, path.Join(dir, "eld#0"))
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(raw), "\n") {
		key, val, _ := strings.Cut(strings.TrimRight(line, "\r"), "\t")
		val = strings.TrimSpace(val)
		switch key {
		case "eld_version":
			if val != "" && !strings.HasPrefix(val, "[0x0]") {
				return true
			}
		case "monitor_name":
			if val != "" {
				return true
			}
		}
	}
	return false
}

// cardNames maps card numbers to the names on the first line of each entry
// in the cards file: " 3 [Audio ]: USB-Audio - DigiHug USB Audio".
func cardNames(fsys fs.FS) map[int]string {
	names := map[int]string{}
	raw, err := fs.ReadFile(fsys, "cards")
	if err != nil {
		return names
	}
	for _, line := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || !strings.HasPrefix(fields[1], "[") {
			continue
		}
		n, err := strconv.Atoi(fields[0])
		if err != nil {
			continue
		}
		if _, name, ok := strings.Cut(line, " - "); ok {
			names[n] = strings.TrimSpace(name)
		}
	}
	return names
}
