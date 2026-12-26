import { describe, expect, it } from 'vitest';
import { audioFixtures, flacBytes, flacWithPictureBytes, pngBytes, wavBytes } from '../../e2e/audioFixtures';

const text = (bytes: Uint8Array, from: number, to: number) => String.fromCharCode(...bytes.slice(from, to));

describe('upload fixtures', () => {
  // Verifies: FR-AUDIO-018
  it('builds a WAV with a 44-byte PCM header the probe accepts', () => {
    const wav = wavBytes(8);
    expect(text(wav, 0, 4)).toBe('RIFF');
    expect(text(wav, 8, 12)).toBe('WAVE');
    expect(text(wav, 12, 16)).toBe('fmt ');
    expect(text(wav, 36, 40)).toBe('data');
    expect(wav.length).toBe(44 + 8 * 4);
    const view = new DataView(wav.buffer, wav.byteOffset, wav.byteLength);
    expect(view.getUint16(20, true)).toBe(1); // PCM
    expect(view.getUint16(22, true)).toBe(2);
    expect(view.getUint32(24, true)).toBe(44100);
    expect(view.getUint16(32, true)).toBe(4); // block align
    expect(view.getUint16(34, true)).toBe(16);
  });

  // Verifies: FR-AUDIO-018
  it('builds a FLAC of 42 bytes with STREAMINFO at 44100 Hz, stereo, 16 bit', () => {
    const flac = flacBytes();
    expect(flac.length).toBe(42);
    expect(text(flac, 0, 4)).toBe('fLaC');
    expect(flac[4]! & 0x7f).toBe(0);
    expect(flac[7]).toBe(34);
    const d = flac.subarray(8, 42);
    expect((d[10]! << 12) | (d[11]! << 4) | (d[12]! >> 4)).toBe(44100);
    expect(((d[12]! >> 1) & 7) + 1).toBe(2);
    expect((((d[12]! & 1) << 4) | (d[13]! >> 4)) + 1).toBe(16);
  });

  it('builds a FLAC with a PICTURE block that holds the PNG', () => {
    const flac = flacWithPictureBytes();
    expect(flac[4]! & 0x80).toBe(0); // STREAMINFO is not the last block
    expect(flac[42]).toBe(0x80 | 6);
    const png = pngBytes();
    expect(text(flac, flac.length - png.length + 1, flac.length - png.length + 4)).toBe('PNG');
  });

  it('builds a PNG, a cue sheet and a 3 MiB oversize file', () => {
    expect(pngBytes().subarray(0, 8)).toEqual(Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]));
    expect(audioFixtures.cue().buffer.toString()).toContain('FILE');
    expect(audioFixtures.oversize().buffer.length).toBeGreaterThanOrEqual(3 * 1024 * 1024);
    for (const fixture of [audioFixtures.wav(), audioFixtures.flac(), audioFixtures.flacWithCover(), audioFixtures.png()]) {
      expect(fixture.name.length).toBeGreaterThan(0);
      expect(fixture.mimeType).toMatch(/\//);
    }
  });
});
