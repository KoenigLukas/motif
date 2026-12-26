/**
 * Hand-written Server-Sent Events line parser (CD2 Q1 (a), live-updates.md section 3).
 * It follows the event-stream interpretation rules of the HTML standard for the fields
 * motif uses (`id`, `event`, `data`), accepts CRLF, LF and CR line ends, and keeps state
 * across chunks, so a frame split anywhere (inside a line or between CR and LF) parses
 * the same as an unsplit one. `retry` is ignored: the connection manager owns the timing.
 */

/** One dispatched frame (a block of field lines ended by a blank line). */
export interface SseFrame {
  /** The `id` field of this frame, or undefined when the frame carried none. */
  readonly id: string | undefined;
  /** The `event` field, or `message` when absent. */
  readonly event: string;
  /** The `data` lines joined with LF. */
  readonly data: string;
}

export interface SseParserHandlers {
  readonly onFrame: (frame: SseFrame) => void;
  /** A comment line (`: ...`), such as the server's keep-alive. */
  readonly onComment?: (text: string) => void;
}

export interface SseParser {
  /** Feeds decoded text; any split is allowed. */
  push(text: string): void;
  /** Ends the stream: a trailing frame without its blank line is discarded (HTML standard). */
  end(): void;
}

export function createSseParser(handlers: SseParserHandlers): SseParser {
  let buffer = '';
  let skipLeadingLf = false;
  let id: string | undefined;
  let event = '';
  let dataLines: string[] = [];
  let hasFields = false;

  const resetFrame = (): void => {
    id = undefined;
    event = '';
    dataLines = [];
    hasFields = false;
  };

  const dispatch = (): void => {
    if (!hasFields) {
      return;
    }
    const frame: SseFrame = {
      id,
      event: event.length > 0 ? event : 'message',
      data: dataLines.join('\n'),
    };
    resetFrame();
    handlers.onFrame(frame);
  };

  const processLine = (line: string): void => {
    if (line.length === 0) {
      dispatch();
      return;
    }
    if (line.startsWith(':')) {
      handlers.onComment?.(line.slice(1).replace(/^ /, ''));
      return;
    }
    const colon = line.indexOf(':');
    const field = colon === -1 ? line : line.slice(0, colon);
    let value = colon === -1 ? '' : line.slice(colon + 1);
    if (value.startsWith(' ')) {
      value = value.slice(1);
    }
    switch (field) {
      case 'id':
        if (!value.includes('\u0000')) {
          id = value;
          hasFields = true;
        }
        break;
      case 'event':
        event = value;
        hasFields = true;
        break;
      case 'data':
        dataLines.push(value);
        hasFields = true;
        break;
      default:
        // `retry` and unknown fields are ignored.
        break;
    }
  };

  return {
    push(text: string): void {
      let chunk = text;
      if (skipLeadingLf && chunk.length > 0) {
        if (chunk.startsWith('\n')) {
          chunk = chunk.slice(1);
        }
        skipLeadingLf = false;
      }
      buffer += chunk;
      let start = 0;
      for (let i = 0; i < buffer.length; i += 1) {
        const ch = buffer[i];
        if (ch !== '\n' && ch !== '\r') {
          continue;
        }
        processLine(buffer.slice(start, i));
        if (ch === '\r') {
          if (i + 1 < buffer.length) {
            if (buffer[i + 1] === '\n') {
              i += 1;
            }
          } else {
            skipLeadingLf = true;
          }
        }
        start = i + 1;
      }
      buffer = buffer.slice(start);
    },
    end(): void {
      buffer = '';
      skipLeadingLf = false;
      resetFrame();
    },
  };
}
