package outputs

import (
	"errors"
	"os"
	"testing"
)

// Verifies: FR-AUDIO-005
func TestResolve(t *testing.T) {
	usb := os.DirFS("testdata/pi4-trixie-usb-dac/asound")
	tests := []struct {
		id   string
		want Card
	}{
		{"analog", Card{"Headphones", KindAnalog}},
		{"usb-1852-7022", Card{"Audio", KindUSB}},
	}
	for _, tc := range tests {
		got, err := Resolve(usb, tc.id)
		if err != nil || got != tc.want {
			t.Errorf("Resolve(%q) = %v, %v; want %v", tc.id, got, err, tc.want)
		}
	}
	hdmi, err := Resolve(os.DirFS("testdata/handmade-hdmi-screen/asound"), "hdmi0")
	if err != nil || hdmi != (Card{"vc4hdmi0", KindHDMI}) {
		t.Errorf("hdmi0 = %v, %v", hdmi, err)
	}
	if _, err := Resolve(usb, "hdmi1"); !errors.Is(err, ErrNoOutput) {
		t.Errorf("unlisted output: err = %v, want ErrNoOutput", err)
	}
	if _, err := Resolve(usb, "../etc"); !errors.Is(err, ErrNoOutput) {
		t.Errorf("odd output: err = %v", err)
	}
}
