import { describe, expect, it } from 'vitest';
import { createSseParser, type SseFrame } from './sseParser';
import { decodeChangeEvent } from './changeEvent';

function collect(chunks: readonly string[]): { frames: SseFrame[]; comments: string[] } {
  const frames: SseFrame[] = [];
  const comments: string[] = [];
  const parser = createSseParser({
    onFrame: (frame) => frames.push(frame),
    onComment: (text) => comments.push(text),
  });
  for (const chunk of chunks) {
    parser.push(chunk);
  }
  parser.end();
  return { frames, comments };
}

const SPEAKER_ID = '0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a8b';
const FRAME = `id: 7\nevent: resource_changed\ndata: {"type":"resource_changed","resourceType":"speaker","resourceId":"${SPEAKER_ID}"}\n\n`;

describe('createSseParser', () => {
  // Verifies: CON-APP-002 (SSE framing: id, event, data)
  it('parses id, event and data of one frame', () => {
    const { frames } = collect([FRAME]);
    expect(frames).toEqual([
      {
        id: '7',
        event: 'resource_changed',
        data: `{"type":"resource_changed","resourceType":"speaker","resourceId":"${SPEAKER_ID}"}`,
      },
    ]);
  });

  // Verifies: CON-APP-002 (partial chunks)
  it('gives the same frames for every split position of the input', () => {
    const input = `${FRAME}: keep-alive\r\n\r\nid: 8\r\nevent: resync\r\ndata: {"type":"resync"}\r\n\r\n`;
    const whole = collect([input]);
    expect(whole.frames).toHaveLength(2);
    for (let cut = 1; cut < input.length; cut += 1) {
      const split = collect([input.slice(0, cut), input.slice(cut)]);
      expect(split.frames).toEqual(whole.frames);
      expect(split.comments).toEqual(whole.comments);
    }
    const byChar = collect(input.split(''));
    expect(byChar.frames).toEqual(whole.frames);
  });

  it('accepts CRLF, LF and lone CR line ends, including a CR LF split across chunks', () => {
    const { frames } = collect(['id: 1\rdata: a\r', '\n\r\nid: 2\ndata: b\n\n']);
    expect(frames).toEqual([
      { id: '1', event: 'message', data: 'a' },
      { id: '2', event: 'message', data: 'b' },
    ]);
  });

  it('joins multi-line data with LF and strips one leading space only', () => {
    const { frames } = collect(['data:  first\ndata:second\ndata\n\n']);
    expect(frames).toEqual([{ id: undefined, event: 'message', data: ' first\nsecond\n' }]);
  });

  it('reports comment lines and dispatches nothing for them', () => {
    const { frames, comments } = collect([': keep-alive\n\n:\n\n']);
    expect(frames).toEqual([]);
    expect(comments).toEqual(['keep-alive', '']);
  });

  it('ignores retry and unknown fields, ids with NUL, and a trailing frame without blank line', () => {
    const { frames } = collect(['retry: 10\nfoo: bar\nid: a\u0000b\ndata: x\n\n', 'id: 9\ndata: cut']);
    expect(frames).toEqual([{ id: undefined, event: 'message', data: 'x' }]);
  });

  it('dispatches an id-only frame so its id counts as seen', () => {
    const { frames } = collect(['id: 42\n\n']);
    expect(frames).toEqual([{ id: '42', event: 'message', data: '' }]);
  });
});

describe('decodeChangeEvent', () => {
  // Verifies: CON-APP-002 (E11: frames not understood are ignored)
  it('returns null for invalid JSON, unknown type, unknown resourceType and non-ID resourceId', () => {
    expect(decodeChangeEvent('{not json', '1')).toBeNull();
    expect(decodeChangeEvent('[]', '1')).toBeNull();
    expect(decodeChangeEvent('{"type":"exploded"}', '1')).toBeNull();
    expect(decodeChangeEvent('{"type":"resource_changed","resourceType":"toaster"}', '1')).toBeNull();
    expect(
      decodeChangeEvent('{"type":"resource_deleted","resourceType":"room","resourceId":"../x"}', '1'),
    ).toBeNull();
  });

  it('decodes known events and treats resource_* without resourceType as resync', () => {
    expect(
      decodeChangeEvent(
        `{"type":"resource_deleted","resourceType":"room","resourceId":"${SPEAKER_ID}"}`,
        '3',
      ),
    ).toEqual({ type: 'resource_deleted', resourceType: 'room', resourceId: SPEAKER_ID, id: '3' });
    expect(decodeChangeEvent('{"type":"resource_changed","resourceType":"library"}', '4')).toEqual({
      type: 'resource_changed',
      resourceType: 'library',
      id: '4',
    });
    expect(decodeChangeEvent('{"type":"resource_changed"}', '5')).toEqual({
      type: 'resync',
      origin: 'missing_resource_type',
      id: '5',
    });
    expect(decodeChangeEvent('{"type":"resync"}', '6')).toEqual({ type: 'resync', origin: 'server', id: '6' });
    expect(decodeChangeEvent('{"type":"signed_out"}', undefined)).toEqual({ type: 'signed_out', id: undefined });
  });
});
