import type { ChangeEvent, ErrorCode } from '../api';
import { assertContractEventFrame } from './contractValidator';

/** One notification of the event stream (`ChangeEvent` in contracts/openapi/app-api.yaml). */

export const STREAM_OPERATION_ID = 'streamEvents';
/** Keep-alive comment interval of the contract (15 seconds). */
export const DEFAULT_KEEP_ALIVE_MS = 15_000;
/** Open streams per sign-in session (contract default). */
export const STREAM_CAP_PER_SESSION = 10;
/** Size of the replay window (the contract says "a short in-memory window"). */
export const REPLAY_WINDOW_SIZE = 100;
/** Response header set on every answer the mock injects on purpose (a marked fault, Q7). */
export const MOCK_FAULT_HEADER = 'X-Motif-Mock-Fault';

/** Answers of the next stream open that fault controls can inject. */
export type StreamOpenFaultKind = Extract<
  ErrorCode,
  | 'access_expired'
  | 'unauthenticated'
  | 'too_many_streams'
  | 'rate_limited'
  | 'database_unavailable'
  | 'internal_error'
  | 'origin_rejected'
>;

export interface StreamOpenFault {
  readonly kind: StreamOpenFaultKind;
  /** How many opens answer with it (default 1). */
  readonly count?: number;
  /** Retry-After seconds for 429 and 503 answers (default 3). */
  readonly retryAfterSeconds?: number;
}

/** Who may receive an event: the user themself and/or administrators (evaluated at delivery). */
export interface EventAudience {
  readonly userId?: string;
  /** Several users, for example the holders of Use on a speaker (A3 `SpeakerAudience`). */
  readonly userIds?: readonly string[];
  readonly admins?: boolean;
}

/** The user behind a sign-in session, as the hub needs it to evaluate an audience. */
export interface SessionPrincipal {
  readonly userId: string;
  readonly isAdmin: boolean;
}

export interface EmitOptions {
  /** Deliver to the streams of this sign-in session only; default: every stream. */
  readonly sessionId?: string;
  /** Deliver to the streams of sessions whose user is in the audience (default: no restriction). */
  readonly audience?: EventAudience;
}

export interface StreamOpenRecord {
  readonly streamId: number;
  readonly sessionId: string;
  /** The received `Last-Event-ID` request header, or null. */
  readonly lastEventId: string | null;
  readonly openedAt: number;
  readonly open: boolean;
}

export interface StreamObservation {
  readonly total: number;
  readonly bySession: Readonly<Record<string, number>>;
  /** Every open since the last reset, oldest first. */
  readonly opens: readonly StreamOpenRecord[];
}

export interface RequestLogEntry {
  readonly operationId: string;
  readonly method: string;
  readonly path: string;
  /** Milliseconds since the epoch (`Date.now()` at the request). */
  readonly at: number;
}

interface WindowEntry {
  readonly id: number;
  readonly event: string;
  readonly data: string;
  /** Null: for every stream. */
  readonly sessionId: string | null;
  readonly audience: EventAudience | null;
}

interface OpenStream {
  readonly streamId: number;
  readonly sessionId: string;
  readonly record: { -readonly [K in keyof StreamOpenRecord]: StreamOpenRecord[K] };
  readonly controller: ReadableStreamDefaultController<Uint8Array>;
  timer: ReturnType<typeof setInterval> | null;
  closed: boolean;
}

const encoder = new TextEncoder();

function frameText(id: number, event: string, data: string): string {
  return `id: ${id}\nevent: ${event}\ndata: ${data}\n\n`;
}

/**
 * The event stream of the mock server runtime: id counter, bounded replay window, open streams and
 * their fault switches. The store owns one hub; `routes/events.ts` serves `GET /events` from it.
 */
export class MockEventHub {
  private lastId = 0;
  /** Ids at or below `floor` are no longer replayable. */
  private floor = 0;
  private window: WindowEntry[] = [];
  private streams: OpenStream[] = [];
  private opens: StreamOpenRecord[] = [];
  private nextStreamId = 1;
  private readonly keepAliveMs = DEFAULT_KEEP_ALIVE_MS;
  private openFaults: { kind: StreamOpenFaultKind; remaining: number; retryAfterSeconds: number }[] =
    [];
  private requestLog: RequestLogEntry[] = [];
  private principalOf: (sessionId: string) => SessionPrincipal | null = () => null;

  /** The store tells the hub which user a session belongs to, so audiences are evaluated live. */
  setPrincipalResolver(resolver: (sessionId: string) => SessionPrincipal | null): void {
    this.principalOf = resolver;
  }

  private reaches(entry: WindowEntry, stream: OpenStream): boolean {
    if (entry.sessionId !== null && entry.sessionId !== stream.sessionId) {
      return false;
    }
    if (entry.audience === null) {
      return true;
    }
    const principal = this.principalOf(stream.sessionId);
    if (principal === null) {
      return false;
    }
    return (
      entry.audience.userId === principal.userId ||
      (entry.audience.userIds?.includes(principal.userId) ?? false) ||
      (entry.audience.admins === true && principal.isAdmin)
    );
  }

  /** Back to a fresh runtime: closes every stream cleanly and forgets ids, faults and logs. */
  reset(): void {
    this.closeStreams();
    this.lastId = 0;
    this.floor = 0;
    this.window = [];
    this.opens = [];
    this.nextStreamId = 1;
    this.openFaults = [];
    this.requestLog = [];
  }

  /* ------------------------------- stream endpoint ------------------------------ */

  /** True when the session already holds the cap of open streams. */
  isAtCap(sessionId: string): boolean {
    return this.countOpen(sessionId) >= STREAM_CAP_PER_SESSION;
  }

  /**
   * Opens a stream for a session: replays what `Last-Event-ID` missed from the window, or sends
   * `resync` when that id is unknown or outside the window.
   */
  open(sessionId: string, lastEventId: string | null, signal?: AbortSignal): Response {
    let stream!: OpenStream;
    const body = new ReadableStream<Uint8Array>({
      start: (controller) => {
        const record: StreamOpenRecord = {
          streamId: this.nextStreamId,
          sessionId,
          lastEventId,
          openedAt: Date.now(),
          open: true,
        };
        this.nextStreamId += 1;
        this.opens.push(record);
        stream = {
          streamId: record.streamId,
          sessionId,
          record: this.opens[this.opens.length - 1] as OpenStream['record'],
          controller,
          timer: null,
          closed: false,
        };
        this.streams.push(stream);
        this.startKeepAlive(stream);
        // Flush the headers like a real server: Node's fetch under MSW resolves only after the
        // first body chunk. A comment line, so clients ignore it.
        controller.enqueue(encoder.encode(': connected\n\n'));
        this.replayOnOpen(stream, lastEventId);
      },
      cancel: () => {
        this.detach(stream);
      },
    });
    signal?.addEventListener('abort', () => this.closeOne(stream), { once: true });
    return new Response(body, {
      status: 200,
      headers: {
        'Content-Type': 'text/event-stream',
        'Cache-Control': 'no-cache',
      },
    });
  }

  private replayOnOpen(stream: OpenStream, lastEventId: string | null): void {
    if (lastEventId === null) {
      // Like the server: an id-only cursor frame, so a client that saw no event still holds an id.
      this.write(stream, `id: ${this.lastId}

`);
      return;
    }
    const parsed = /^\d+$/.test(lastEventId.trim()) ? Number.parseInt(lastEventId, 10) : Number.NaN;
    if (Number.isNaN(parsed) || parsed < this.floor || parsed > this.lastId) {
      const entry = this.append({ type: 'resync' }, stream.sessionId, null);
      // Like the server (D-209): the resync frame carries the id, no id-only frame follows.
      this.write(stream, frameText(entry.id, entry.event, entry.data));
      return;
    }
    for (const entry of this.window) {
      if (entry.id > parsed && this.reaches(entry, stream)) {
        this.write(stream, frameText(entry.id, entry.event, entry.data));
      }
    }
  }

  /** Answer the next stream open(s) with an error. Returns the fault to answer, or null. */
  takeOpenFault(): StreamOpenFault | null {
    const first = this.openFaults[0];
    if (first === undefined) {
      return null;
    }
    first.remaining -= 1;
    const fault: StreamOpenFault = {
      kind: first.kind,
      retryAfterSeconds: first.retryAfterSeconds,
    };
    if (first.remaining <= 0) {
      this.openFaults.shift();
    }
    return fault;
  }

  /* ----------------------------------- emission ---------------------------------- */

  /**
   * Emits a notification to the open streams (and the replay window). The frame is validated
   * against `ChangeEvent` first; an invalid event throws, naming `streamEvents`.
   */
  emit(event: ChangeEvent, options?: EmitOptions): void {
    assertContractEventFrame({ operationId: STREAM_OPERATION_ID, event: event.type, data: event });
    const entry = this.append(event, options?.sessionId ?? null, options?.audience ?? null);
    this.deliver(entry);
  }

  private append(
    event: ChangeEvent,
    sessionId: string | null,
    audience: EventAudience | null,
  ): WindowEntry {
    this.lastId += 1;
    const entry: WindowEntry = {
      id: this.lastId,
      event: event.type,
      data: JSON.stringify(event),
      sessionId,
      audience,
    };
    this.window.push(entry);
    while (this.window.length > REPLAY_WINDOW_SIZE) {
      const evicted = this.window.shift();
      if (evicted !== undefined) {
        this.floor = evicted.id;
      }
    }
    return entry;
  }

  private deliver(entry: WindowEntry): void {
    const text = frameText(entry.id, entry.event, entry.data);
    for (const stream of [...this.streams]) {
      if (this.reaches(entry, stream)) {
        this.write(stream, text);
      }
    }
  }

  private write(stream: OpenStream, text: string): void {
    if (stream.closed) {
      return;
    }
    try {
      stream.controller.enqueue(encoder.encode(text));
    } catch {
      this.detach(stream);
    }
  }

  /* ----------------------------------- keep-alive -------------------------------- */

  private startKeepAlive(stream: OpenStream): void {
    if (stream.timer !== null) {
      clearInterval(stream.timer);
    }
    stream.timer = setInterval(() => this.write(stream, ': keep-alive\n\n'), this.keepAliveMs);
  }

  /* -------------------------------------- faults --------------------------------- */

  /** Network error on every open stream (the connection dies). */
  dropStreams(): void {
    for (const stream of [...this.streams]) {
      this.finish(stream, 'error');
    }
  }

  /** Clean end of every open stream (the server closes the connection). */
  closeStreams(): void {
    for (const stream of [...this.streams]) {
      this.finish(stream, 'close');
    }
  }

  /** Answers the next open(s) with an error response. */
  failNextOpen(fault: StreamOpenFault): void {
    this.openFaults.push({
      kind: fault.kind,
      remaining: fault.count ?? 1,
      retryAfterSeconds: fault.retryAfterSeconds ?? 3,
    });
  }

  /** Sends `signed_out` to the streams of the sessions, then closes them. */
  endSessionStreams(sessionIds: readonly string[]): void {
    for (const sessionId of sessionIds) {
      const targets = this.streams.filter((stream) => stream.sessionId === sessionId);
      if (targets.length === 0) {
        continue;
      }
      assertContractEventFrame({
        operationId: STREAM_OPERATION_ID,
        event: 'signed_out',
        data: { type: 'signed_out' },
      });
      const entry = this.append({ type: 'signed_out' }, sessionId, null);
      const text = frameText(entry.id, entry.event, entry.data);
      for (const stream of targets) {
        this.write(stream, text);
        this.finish(stream, 'close');
      }
    }
  }

  /** The sessions that currently hold an open stream. */
  openSessionIds(): string[] {
    return [...new Set(this.streams.map((stream) => stream.sessionId))];
  }

  private finish(stream: OpenStream, how: 'close' | 'error'): void {
    if (stream.closed) {
      return;
    }
    this.detach(stream);
    try {
      if (how === 'close') {
        stream.controller.close();
      } else {
        stream.controller.error(new TypeError('mock event stream dropped'));
      }
    } catch {
      // The reader already cancelled the stream.
    }
  }

  private closeOne(stream: OpenStream | undefined): void {
    if (stream !== undefined) {
      this.finish(stream, 'close');
    }
  }

  private detach(stream: OpenStream | undefined): void {
    if (stream === undefined || stream.closed) {
      return;
    }
    stream.closed = true;
    stream.record.open = false;
    if (stream.timer !== null) {
      clearInterval(stream.timer);
      stream.timer = null;
    }
    this.streams = this.streams.filter((candidate) => candidate !== stream);
  }

  /* ----------------------------------- observation ------------------------------- */

  private countOpen(sessionId?: string): number {
    return this.streams.filter((stream) => sessionId === undefined || stream.sessionId === sessionId)
      .length;
  }

  /** Open streams (per session and in total) and every open with its `Last-Event-ID`. */
  observe(): StreamObservation {
    const bySession: Record<string, number> = {};
    for (const stream of this.streams) {
      bySession[stream.sessionId] = (bySession[stream.sessionId] ?? 0) + 1;
    }
    return {
      total: this.streams.length,
      bySession,
      opens: this.opens.map((record) => ({ ...record })),
    };
  }

  /** The newest event id of this runtime (0 before the first event). */
  getLastEventId(): number {
    return this.lastId;
  }

  logRequest(entry: Omit<RequestLogEntry, 'at'>): void {
    this.requestLog.push({ ...entry, at: Date.now() });
  }

  getRequestLog(): RequestLogEntry[] {
    return this.requestLog.map((entry) => ({ ...entry }));
  }

  clearRequestLog(): void {
    this.requestLog = [];
  }
}
