//go:build unix

package decoder

import (
	"reflect"
	"testing"
)

func ms(v int64) *int64 { return &v }

// Verifies: FR-AUDIO-011 (actual codec and container from ffprobe, not the
// file name).
func TestMapProbe(t *testing.T) {
	tests := []struct {
		name string
		json string
		want Analysis
	}{
		{
			name: "flac with cover art",
			json: `{"streams":[{"codec_type":"audio","codec_name":"flac","sample_rate":"44100","channels":2,"bits_per_sample":0,"bits_per_raw_sample":"24","duration":"3.000000"},
				{"codec_type":"video","codec_name":"mjpeg","disposition":{"attached_pic":1}}],"format":{"format_name":"flac","duration":"3.000000"}}`,
			want: Analysis{Format: "flac", Codec: "flac", SampleRate: 44100, Channels: 2, BitsPerSample: 24, DurationMs: ms(3000)},
		},
		{
			name: "wav 16-bit",
			json: `{"streams":[{"codec_type":"audio","codec_name":"pcm_s16le","sample_rate":"48000","channels":1,"bits_per_sample":16}],"format":{"format_name":"wav","duration":"1.5"}}`,
			want: Analysis{Format: "wav", Codec: "pcm_s16le", SampleRate: 48000, Channels: 1, BitsPerSample: 16, DurationMs: ms(1500)},
		},
		{
			name: "mp3 without duration",
			json: `{"streams":[{"codec_type":"audio","codec_name":"mp3","sample_rate":"44100","channels":2,"duration":"N/A"}],"format":{"format_name":"mp3","duration":"N/A"}}`,
			want: Analysis{Format: "mp3", Codec: "mp3", SampleRate: 44100, Channels: 2},
		},
		{
			name: "aac-lc in m4a",
			json: `{"streams":[{"codec_type":"audio","codec_name":"aac","profile":"LC","sample_rate":"44100","channels":2,"duration":"2.0006"}],"format":{"format_name":"mov,mp4,m4a,3gp,3g2,mj2"}}`,
			want: Analysis{Format: "m4a", Codec: "aac-lc", SampleRate: 44100, Channels: 2, DurationMs: ms(2001)},
		},
		{
			name: "he-aac in m4a",
			json: `{"streams":[{"codec_type":"audio","codec_name":"aac","profile":"HE-AAC","sample_rate":"44100","channels":2}],"format":{"format_name":"mov,mp4,m4a,3gp,3g2,mj2"}}`,
			want: Analysis{Format: "m4a", Codec: "aac", SampleRate: 44100, Channels: 2},
		},
		{
			name: "mp4 with video",
			json: `{"streams":[{"codec_type":"video","codec_name":"h264"},{"codec_type":"audio","codec_name":"aac","profile":"LC","sample_rate":"48000","channels":2}],"format":{"format_name":"mov,mp4,m4a,3gp,3g2,mj2"}}`,
			want: Analysis{Format: "mp4", Codec: "aac-lc", SampleRate: 48000, Channels: 2},
		},
		{
			name: "video only",
			json: `{"streams":[{"codec_type":"video","codec_name":"h264"}],"format":{"format_name":"matroska,webm","duration":"10"}}`,
			want: Analysis{Format: "video", DurationMs: ms(10000)},
		},
		{
			name: "vorbis in ogg",
			json: `{"streams":[{"codec_type":"audio","codec_name":"vorbis","sample_rate":"44100","channels":2}],"format":{"format_name":"ogg"}}`,
			want: Analysis{Format: "vorbis", Codec: "vorbis", SampleRate: 44100, Channels: 2},
		},
		{
			name: "opus in ogg",
			json: `{"streams":[{"codec_type":"audio","codec_name":"opus","sample_rate":"48000","channels":2}],"format":{"format_name":"ogg"}}`,
			want: Analysis{Format: "opus", Codec: "opus", SampleRate: 48000, Channels: 2},
		},
		{
			name: "flac in ogg",
			json: `{"streams":[{"codec_type":"audio","codec_name":"flac","sample_rate":"44100","channels":2}],"format":{"format_name":"ogg"}}`,
			want: Analysis{Format: "ogg", Codec: "flac", SampleRate: 44100, Channels: 2},
		},
		{
			name: "odd names are not passed on",
			json: `{"streams":[{"codec_type":"audio","codec_name":"/srv/x","sample_rate":"44100","channels":2}],"format":{"format_name":"Weird Name"}}`,
			want: Analysis{Format: "unknown", Codec: "unknown", SampleRate: 44100, Channels: 2},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := mapProbe([]byte(tt.json))
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("mapProbe =\n %+v\nwant\n %+v", got, tt.want)
			}
		})
	}
	if _, err := mapProbe([]byte("not json")); err == nil {
		t.Error("mapProbe accepted invalid JSON")
	}
}

func TestBoundedBuffer(t *testing.T) {
	b := &boundedBuffer{max: 4}
	if n, _ := b.Write([]byte("abc")); n != 3 {
		t.Fatal("short write")
	}
	if n, _ := b.Write([]byte("defg")); n != 4 {
		t.Fatal("short write")
	}
	if b.String() != "abcd" || !b.truncated {
		t.Errorf("buffer = %q truncated=%v", b.String(), b.truncated)
	}
}
