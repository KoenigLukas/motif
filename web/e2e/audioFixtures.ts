/// <reference types="node" />
import { randomFillSync } from 'node:crypto';
import { crc32, deflateSync } from 'node:zlib';

/**
 * Test files for the upload specs, built in memory (no files on disk, no network). Each fixture is
 * `{ name, mimeType, buffer }`, the shape Playwright's `setInputFiles` takes. The audio files carry
 * only the header the server's probe reads (ADR 0054): they pass the header probe, they are not
 * playable.
 */
interface UploadFixture {
  readonly name: string;
  readonly mimeType: string;
  readonly buffer: Buffer;
}

/** A 1x1 PNG of one opaque magenta: a coloured cover, whose light is no place's own colour (ADR 0124). */
const PNG_BASE64 =
  'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAIAAACQd1PeAAAADElEQVR4nGM4IbcFAANMAZuB/o29AAAAAElFTkSuQmCC';

function u32be(value: number): number[] {
  return [(value >>> 24) & 0xff, (value >>> 16) & 0xff, (value >>> 8) & 0xff, value & 0xff];
}

function u32le(value: number): number[] {
  return [value & 0xff, (value >>> 8) & 0xff, (value >>> 16) & 0xff, (value >>> 24) & 0xff];
}

function u16le(value: number): number[] {
  return [value & 0xff, (value >>> 8) & 0xff];
}

function ascii(text: string): number[] {
  return Array.from(text, (char) => char.charCodeAt(0));
}

/** The bytes of a 1x1 PNG. */
export function pngBytes(): Buffer {
  return Buffer.from(PNG_BASE64, 'base64');
}

/**
 * A square RGB PNG of `side` px whose first 100 lines are noise: at 1200 px over 100 KiB, so the server
 * scales it (ADR 0130), and under the 2 MiB an upload may have in the tests.
 */
export function noisyPngBytes(side = 1200): Buffer {
  const line = 1 + side * 3; // a filter byte, then the pixels
  const pixels = Buffer.alloc(line * side);
  for (let row = 0; row < 100; row += 1) {
    randomFillSync(pixels, row * line + 1, side * 3);
  }
  const chunk = (type: string, data: Buffer): Buffer => {
    const body = Buffer.concat([Buffer.from(ascii(type)), data]);
    return Buffer.concat([Buffer.from(u32be(data.length)), body, Buffer.from(u32be(crc32(body)))]);
  };
  const header = Buffer.from([...u32be(side), ...u32be(side), 8, 2, 0, 0, 0]); // 8 bits, RGB
  return Buffer.concat([
    Buffer.from([0x89, ...ascii('PNG\r\n'), 0x1a, 0x0a]),
    chunk('IHDR', header),
    chunk('IDAT', deflateSync(pixels)),
    chunk('IEND', Buffer.alloc(0)),
  ]);
}

/**
 * A WAV file with a 44-byte PCM header and `samples` frames of 16-bit silence.
 * `extraBytes` appends zero bytes to the data chunk (the oversize file).
 */
export function wavBytes(
  samples = 8,
  extraBytes = 0,
  { channels = 2, sampleRate = 44_100 } = {},
): Buffer {
  const frameBytes = channels * 2;
  const dataLength = samples * frameBytes + extraBytes;
  const header = [
    ...ascii('RIFF'),
    ...u32le(36 + dataLength),
    ...ascii('WAVE'),
    ...ascii('fmt '),
    ...u32le(16),
    ...u16le(1),
    ...u16le(channels),
    ...u32le(sampleRate),
    ...u32le(sampleRate * frameBytes),
    ...u16le(frameBytes),
    ...u16le(16),
    ...ascii('data'),
    ...u32le(dataLength),
  ];
  return Buffer.concat([Buffer.from(header), Buffer.alloc(dataLength)]);
}

function streamInfo(): number[] {
  // 34 bytes: block sizes, frame sizes, 44100 Hz, 2 channels, 16 bit, 4410 samples, MD5.
  return [
    ...[0x10, 0x00, 0x10, 0x00], // min and max block size 4096
    ...[0, 0, 0, 0, 0, 0], // min and max frame size unknown
    0x0a, 0xc4, 0x42, 0xf0, // 44100 Hz, 2 channels, 16 bit, high bits of the sample count
    ...u32be(4410),
    ...new Array<number>(16).fill(0), // MD5 unknown
  ];
}

/** A FLAC file: `fLaC` and the STREAMINFO block (42 bytes), 44100 Hz, stereo, 16 bit. */
export function flacBytes(): Buffer {
  return Buffer.from([...ascii('fLaC'), 0x80, 0, 0, 34, ...streamInfo()]);
}

/** A FLAC file whose second metadata block is a PICTURE (front cover, image/png) holding a 1x1 PNG. */
export function flacWithPictureBytes(): Buffer {
  const png = pngBytes();
  const mime = ascii('image/png');
  const picture = [
    ...u32be(3), // front cover
    ...u32be(mime.length),
    ...mime,
    ...u32be(0), // no description
    ...u32be(1),
    ...u32be(1),
    ...u32be(24),
    ...u32be(0),
    ...u32be(png.length),
    ...png,
  ];
  const length = picture.length;
  return Buffer.from([
    ...ascii('fLaC'),
    0x00, 0, 0, 34, // STREAMINFO, not the last block
    ...streamInfo(),
    0x80 | 6, (length >>> 16) & 0xff, (length >>> 8) & 0xff, length & 0xff, // PICTURE, last block
    ...picture,
  ]);
}

/**
 * A FLAC file whose second metadata block is a VORBIS_COMMENT with `TITLE` and `ARTIST` (the tags
 * the server reads for display, D-228, ADR 0096). Comments are UTF-8, lengths little-endian.
 */
export function flacWithTagsBytes(title: string, artist: string): Buffer {
  const utf8 = (text: string): number[] => [...Buffer.from(text, 'utf8')];
  const comment = (text: string): number[] => {
    const bytes = utf8(text);
    return [...u32le(bytes.length), ...bytes];
  };
  const vendor = utf8('motif-e2e');
  const block = [
    ...u32le(vendor.length),
    ...vendor,
    ...u32le(2),
    ...comment(`TITLE=${title}`),
    ...comment(`ARTIST=${artist}`),
  ];
  const length = block.length;
  return Buffer.from([
    ...ascii('fLaC'),
    0x00, 0, 0, 34, // STREAMINFO, not the last block
    ...streamInfo(),
    0x80 | 4, (length >>> 16) & 0xff, (length >>> 8) & 0xff, length & 0xff, // VORBIS_COMMENT, last block
    ...block,
  ]);
}

/** The fixtures by role. */
export const audioFixtures = {
  wav: (): UploadFixture => ({ name: 'Tiny.wav', mimeType: 'audio/wav', buffer: wavBytes() }),
  flac: (): UploadFixture => ({ name: 'Tiny.flac', mimeType: 'audio/flac', buffer: flacBytes() }),
  flacWithCover: (): UploadFixture => ({
    name: 'Cover inside.flac',
    mimeType: 'audio/flac',
    buffer: flacWithPictureBytes(),
  }),
  /** A FLAC with title and artist tags; its file name differs from the title (D-228). */
  flacWithTags: (): UploadFixture => ({
    name: '01 morning light.flac',
    mimeType: 'audio/flac',
    buffer: flacWithTagsBytes('Morning Light', 'The Test Quartet'),
  }),
  png: (name = 'cover.png'): UploadFixture => ({ name, mimeType: 'image/png', buffer: pngBytes() }),
  cue: (): UploadFixture => ({
    name: 'Tiny.cue',
    mimeType: 'text/plain',
    buffer: Buffer.from('FILE "Tiny.wav" WAVE\n  TRACK 01 AUDIO\n    INDEX 01 00:00:00\n'),
  }),
  /** A WAV of 3 MiB: over the size limit of the e2e stack. */
  oversize: (): UploadFixture => ({
    name: 'Too big.wav',
    mimeType: 'audio/wav',
    buffer: wavBytes(0, 3 * 1024 * 1024),
  }),
} as const;
