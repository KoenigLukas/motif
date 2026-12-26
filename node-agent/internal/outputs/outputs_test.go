package outputs

import (
	"io/fs"
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
)

var outputID = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,64}$`)

// tree builds a MapFS from path/content pairs.
func tree(kv ...string) fstest.MapFS {
	m := fstest.MapFS{}
	for i := 0; i+1 < len(kv); i += 2 {
		m[kv[i]] = &fstest.MapFile{Data: []byte(kv[i+1])}
	}
	return m
}

func TestList(t *testing.T) {
	twoUSB := tree(
		"card1/id", "Audio\n", "card1/usbid", "1852:7022\n", "card1/usbbus", "001/009\n", "card1/pcm0p/info", "x",
		"card2/id", "Audio_1\n", "card2/usbid", "1852:7022\n", "card2/usbbus", "001/004\n", "card2/pcm0p/info", "x",
		"cards", " 1 [Audio ]: USB-Audio - DigiHug USB Audio\n x\n 2 [Audio_1 ]: USB-Audio - DigiHug USB Audio\n x\n")
	odd := tree(
		"card0/id", "My Card!\n", "card0/pcm0p/info", "x",
		"card1/id", "!!!\n", "card1/pcm0p/info", "x",
		"cards", " 0 [MyCard ]: drv - "+strings.Repeat("n", 150)+"\n x\n")
	tests := []struct {
		name string
		fsys fs.FS
		want []Output
	}{
		{"headless", os.DirFS("testdata/pi4-trixie-headless/asound"),
			[]Output{{"analog", "Analog jack"}}},
		{"usb dac", os.DirFS("testdata/pi4-trixie-usb-dac/asound"),
			[]Output{{"analog", "Analog jack"}, {"usb-1852-7022", "DigiHug USB Audio"}}},
		{"hdmi with sink", os.DirFS("testdata/handmade-hdmi-screen/asound"),
			[]Output{{"hdmi0", "HDMI 1"}}},
		{"empty tree", fstest.MapFS{}, []Output{}},
		{"capture only", tree("card0/id", "Mic\n", "card0/pcm0c/info", "x"), []Output{}},
		{"two identical usb, ordered by bus", twoUSB,
			[]Output{{"usb-1852-7022", "DigiHug USB Audio"}, {"usb-1852-7022-2", "DigiHug USB Audio"}}},
		{"odd card id and long label", odd, []Output{{"MyCard", strings.Repeat("n", 100)}}},
		{"second hdmi port, eld version only", tree("card2/id", "vc4hdmi1\n", "card2/pcm0p/info", "x",
			"card2/eld#0", "monitor_name\t\t\neld_version\t\t[0x2] CEA-861D or below\n"),
			[]Output{{"hdmi1", "HDMI 2"}}},
		{"hdmi, monitor name only", tree("card1/id", "vc4hdmi0\n", "card1/pcm0p/info", "x",
			"card1/eld#0", "monitor_name\t\tTESTMON\neld_version\t\t[0x0] reserved\n"),
			[]Output{{"hdmi0", "HDMI 1"}}},
		{"malformed usbid falls back to the card id", tree("card3/id", "Audio\n", "card3/usbid", strings.Repeat("f", 80)+"\n",
			"card3/pcm0p/info", "x", "cards", " 3 [Audio ]: USB-Audio - Some DAC\n x\n"),
			[]Output{{"Audio", "Some DAC"}}},
		{"hdmi without eld not listed", tree("card1/id", "vc4hdmi0\n", "card1/pcm0p/info", "x"), []Output{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Verifies: FR-PLAY-008, IR-AUDIO-001
			got, err := List(tc.fsys)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) == 0 {
				got = []Output{}
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
			for _, o := range got {
				if !outputID.MatchString(o.ID) || o.Label == "" || len([]rune(o.Label)) > 100 {
					t.Errorf("invalid output %v", o)
				}
			}
		})
	}
}
