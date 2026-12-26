// Package decoder is the server's side and the helper's side of the confined
// decoder of ADR 0073 (points 1 to 3, FEAT-040).
//
// The server opens a library file itself (through os.Root, with its
// confinement and mount checks, FR-AUDIO-013, FR-AUDIO-015) and hands the open
// descriptor to the helper motif-decoder over a Unix socket. The helper runs
// ffprobe and then ffmpeg on that descriptor and streams back the analysis and
// the decoded audio in the output profile of NFR-AUDIO-004: signed 16-bit
// little-endian, interleaved stereo, 48 kHz (mono is mapped to both channels
// and 44.1 kHz is resampled by ffmpeg's -ac 2 -ar 48000). The server checks
// the analysis against the input profile of FR-AUDIO-011 (CheckProfile) before
// it uses any of the audio.
//
// Client is the server's side, Helper the helper's side; cmd/motif-decoder
// wires Helper to its flags and signals.
//
// # Wire protocol
//
// One connection carries one decode. Every message in both directions is a
// frame:
//
//	+---------+--------+----------------------+-------------------+
//	| version | type   | length (uint32, BE)  | payload (length)  |
//	| 1 byte  | 1 byte | 4 bytes              | 0..MaxPayload     |
//	+---------+--------+----------------------+-------------------+
//
// The version is ProtocolVersion (1). A frame with another version, an unknown
// type or a length over MaxPayload (64 KiB) is a protocol error, and the side
// that reads it closes the connection, so a server and a helper of different
// builds never misread each other. The raw mode's "raw" member was added
// under version 1 because that stays safe in both directions: an older helper
// ignores the member and refuses the pipe in its regular-file check, and a
// newer helper answers an older client's file request unchanged.
//
// The exchange:
//
//  1. Client to helper: one request frame (type 'Q', JSON {"startMs": n};
//     the raw mode adds "raw", see below),
//     sent in a single sendmsg together with the file descriptor as
//     SCM_RIGHTS ancillary data. A request without exactly one descriptor is
//     refused. The helper waits for it at most its request timeout (10 s),
//     and not at all once it shuts down.
//  2. Helper to client: an analysis frame (type 'A', JSON of Analysis), then
//     any number of PCM frames (type 'P', raw s16le stereo 48 kHz bytes, at
//     most MaxPayload each), then one trailer frame (type 'T', JSON
//     {"exitOK": bool, "kind": "...", "reason": "..."}), then the helper
//     closes the connection.
//  3. A refusal before decoding (the helper is at its -max-procs limit, the
//     request is malformed, ffprobe failed) is a trailer frame alone, with
//     exitOK false. The refusal at the limit sets "busy": true and no kind;
//     the client answers it with ErrBusy, since the file is not at fault.
//
// After the first PCM frame the client bounds each read by its IdleTimeout
// (not in the raw mode, whose paused phone sends nothing for minutes):
// a decode that sends nothing for that long (a share hanging mid-file) ends
// with KindUnreadable "share unavailable", and the client closes the
// connection.
//
// The client may close the connection at any time; the helper then kills
// (SIGKILL) its running ffprobe or ffmpeg at once. That is how the client
// refuses an analysis, gives up after its first-PCM bound, or stops a stream.
//
// # Raw mode
//
// The Bluetooth capture stream (ADR 0077 point 6, FEAT-044) is already PCM:
// the server passes the read end of its own pipe, fed from the capture
// upload, with the request {"startMs": 0, "raw": {"format": "s16le", "rate":
// 44100 or 48000, "channels": 2}} (Client.OpenRaw). The description is decoded
// strictly (no unknown fields, no other format, rate or channel count, no
// start position); anything else is the "invalid request" refusal. Only in
// this mode the helper takes a descriptor that is a pipe opened for reading
// only, or a socket, and refuses a regular file ("not a pipe"); the file mode
// still refuses anything but a regular file. The helper runs no ffprobe and
// no input-profile check, starts ffmpeg with the descriptor as its standard
// input and the fixed arguments of rawDecodeArgs (-probesize 32
// -analyzeduration 0 -f s16le -ar <rate> -ac 2 -i pipe:0, recorded by the
// contact test), and once ffmpeg runs sends an analysis frame that repeats
// the description (format s16le, codec pcm_s16le), its acceptance. The PCM
// frames and the trailer follow as for a file. The end of the input (the
// server closes the pipe's write end) flushes ffmpeg's tail and ends with a
// clean trailer; a pipe that stays open without data keeps the decode
// waiting, so the client sets no idle bound on a raw stream. The raw decode
// holds a -max-procs slot like a file decode.
//
// Reasons are short fixed phrases chosen by the helper, never ffmpeg's own
// text, so they hold no host path (IR-AUDIO-003).
package decoder
