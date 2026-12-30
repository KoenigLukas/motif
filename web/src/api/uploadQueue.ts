import type { NormalizedApiError } from '../errors/catalogue';
import { API_BASE_PATH } from './base';
import { MAX_ENTRY_PATH_BYTES, entryNameProblem, pathBytes } from './entryName';
import type { LibraryUpload } from './schemas';
import { uploadLibraryFile, type UploadFile, type UploadOptions, type UploadResult } from './upload';

/** Where a batch of files goes. `folderName` is only shown ("to Live"). */
export interface UploadTarget {
  readonly libraryId: string;
  readonly folderId?: string;
  readonly folderName?: string;
  /** The folder names from the library root down to the target folder (empty at the root): the whole path must stay within 960 bytes. */
  readonly path?: readonly string[];
}

/** Why a row failed: an answer or network failure, or a client check that kept the file from being sent. */
export type UploadFailure =
  | { readonly kind: 'api'; readonly error: NormalizedApiError; /** The row is a dropped folder that could not be created. */ readonly subject?: 'folder' }
  | { readonly kind: 'invalidName'; readonly reason?: 'characters' | 'tooLong' }
  | { readonly kind: 'folder' }
  /** A dropped folder tree with more files than `MAX_DROP_FILES`: nothing of the drop was queued. */
  | { readonly kind: 'tooMany'; readonly limit: number };

/** Why waiting and running rows were cancelled all together (the row shows the matching text). */
export type CancelReason = 'rightsLost';

export type UploadItemState =
  /** `isInterrupted`: the connection was lost under this file; it is sent again by itself. */
  | { readonly kind: 'waiting'; readonly isInterrupted?: true }
  | { readonly kind: 'uploading'; readonly percent: number }
  /** A `429` answer: the upload is sent again by itself when `seconds` reached 0 (once). */
  | { readonly kind: 'rateWait'; readonly seconds: number }
  | { readonly kind: 'done'; readonly result: LibraryUpload }
  | { readonly kind: 'failed'; readonly failure: UploadFailure }
  | { readonly kind: 'cancelled'; readonly reason?: CancelReason }
  /** A waiting file that was not sent because the server reported `507 storage_full`. */
  | { readonly kind: 'stopped' };

export interface UploadItem {
  readonly id: string;
  readonly name: string;
  readonly size: number;
  readonly target: UploadTarget;
  readonly state: UploadItemState;
}

export type UploadSender = (
  target: UploadTarget,
  file: UploadFile,
  options: Pick<UploadOptions, 'onProgress' | 'signal'>,
) => Promise<UploadResult>;

export interface UploadQueueOptions {
  /** Defaults to `uploadLibraryFile` with `uploadOptions`. */
  readonly upload?: UploadSender;
  /** Passed to the default sender (base URL, `onSessionEnded`). */
  readonly uploadOptions?: Pick<UploadOptions, 'baseUrl' | 'onSessionEnded' | 'refresh' | 'wasRenewedSince'>;
  /** Whether the server is there and ready; asked after a lost connection. Defaults to `getReadiness`. */
  readonly isServerReady?: () => Promise<boolean>;
  /** Uploads at the same time (ADR 0063: two). */
  readonly concurrency?: number;
  /** A file was stored: the page re-reads the folder. */
  readonly onUploaded?: (item: UploadItem, result: LibraryUpload) => void;
  /** A file failed (not a cancel): the page reacts to `library_read_only` and `forbidden`. */
  readonly onFailed?: (item: UploadItem, failure: UploadFailure) => void;
}

const DEFAULT_WAIT_SECONDS = 5;
const MAX_WAIT_SECONDS = 30;
/** How often a queue without a connection asks for the server. The end of an outage in the browser asks at once. */
const ASK_AGAIN_MS = 5000;

async function isServerReady(baseUrl = API_BASE_PATH): Promise<boolean> {
  try {
    return (await fetch(`${baseUrl}/health/ready`, { cache: 'no-store', signal: AbortSignal.timeout(ASK_AGAIN_MS) })).ok;
  } catch {
    return false;
  }
}

/** The failure is that of the connection or of the whole server, not of this file. */
const isOutage = (error: NormalizedApiError): boolean =>
  error.kind === 'network' || (error.kind === 'catalogue' && error.code === 'database_unavailable');

/**
 * The client check of LF-5/E8: one path segment, not empty, no control character or leading dot,
 * at most 255 bytes. Returns the reason a name is refused (E8 has one text for each), or null.
 */
export function uploadNameProblem(name: string): 'characters' | 'tooLong' | null {
  const problem = entryNameProblem(name);
  return problem === null ? null : problem === 'empty' ? 'characters' : problem;
}

export function isValidUploadName(name: string): boolean {
  return uploadNameProblem(name) === null;
}

/** True when sending the row again can succeed: not for a refused name, content or size, a taken name or a read-only library. */
export function isRetryable(state: UploadItemState): boolean {
  if (state.kind === 'stopped') {
    return true;
  }
  if (state.kind !== 'failed' || state.failure.kind !== 'api') {
    return false;
  }
  const { error } = state.failure;
  if (error.kind === 'network') {
    return true;
  }
  if (error.kind === 'unknown_http') {
    return error.status >= 500;
  }
  return (
    error.code === 'storage_full' ||
    error.code === 'rate_limited' ||
    error.code === 'internal_error' ||
    error.code === 'database_unavailable' ||
    error.code === 'library_unavailable'
  );
}

function isActive(state: UploadItemState): boolean {
  return state.kind === 'waiting' || state.kind === 'uploading' || state.kind === 'rateWait';
}

interface Control {
  controller: AbortController;
  timer?: ReturnType<typeof setInterval>;
}

/**
 * The upload queue (FR-AUDIO-018, ADR 0063): two uploads at a time, per-file state, cancel one or
 * all, one automatic retry after `429`, and `507` stops the files not yet sent. Without a connection
 * it waits and goes on by itself. Plain class with a
 * subscribe/getSnapshot pair, so a hook can bind it with `useSyncExternalStore`.
 */
export class UploadQueue {
  private items: readonly UploadItem[] = [];
  private readonly listeners = new Set<() => void>();
  private readonly controls = new Map<string, Control>();
  private readonly files = new Map<string, UploadFile>();
  /** Files whose connection broke although the server was there: the next time they fail. */
  private readonly suspects = new Set<string>();
  /** Set while the server gives no answer: nothing is sent. */
  private outage: Promise<boolean> | null = null;
  private nextId = 1;
  private options: UploadQueueOptions;

  constructor(options: UploadQueueOptions = {}) {
    this.options = options;
  }

  /** Replaces the options (callbacks) without losing the queue. */
  setOptions(options: UploadQueueOptions): void {
    this.options = options;
  }

  subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  };

  getSnapshot = (): readonly UploadItem[] => this.items;

  /** True while a file waits, uploads or waits to be sent again (the page's leave guard asks this). */
  hasActive = (): boolean => this.items.some((item) => isActive(item.state));

  /** Queues files in the order given; names failing the client check become error rows and are not sent. */
  add(files: readonly UploadFile[], target: UploadTarget): readonly string[] {
    const ids: string[] = [];
    const added: UploadItem[] = [];
    for (const file of files) {
      const id = `upload-${this.nextId++}`;
      ids.push(id);
      const problem =
        uploadNameProblem(file.name) ?? (pathBytes([...(target.path ?? []), file.name]) > MAX_ENTRY_PATH_BYTES ? 'tooLong' : null);
      if (problem === null) {
        this.files.set(id, file);
      }
      added.push({
        id,
        name: file.name,
        size: file.size,
        target,
        state:
          problem === null
            ? { kind: 'waiting' }
            : { kind: 'failed', failure: { kind: 'invalidName', reason: problem } },
      });
    }
    this.items = [...this.items, ...added];
    this.emit();
    this.pump();
    return ids;
  }

  /** Adds error rows for dropped folders (this browser can't read a folder); nothing is sent. */
  addFolders(names: readonly string[], target: UploadTarget): void {
    const added = names.map<UploadItem>((name) => ({
      id: `upload-${this.nextId++}`,
      name,
      size: 0,
      target,
      state: { kind: 'failed', failure: { kind: 'folder' } },
    }));
    this.items = [...this.items, ...added];
    this.emit();
  }

  /** Adds error rows that were refused before any upload (a dropped folder that could not be created, a name over the limit). */
  addFailed(entries: readonly { readonly name: string; readonly failure: UploadFailure }[], target: UploadTarget): void {
    const added = entries.map<UploadItem>(({ name, failure }) => ({
      id: `upload-${this.nextId++}`,
      name,
      size: 0,
      target,
      state: { kind: 'failed', failure },
    }));
    this.items = [...this.items, ...added];
    this.emit();
  }

  /** Aborts one waiting or running file; the server removes the partial file. */
  cancel = (id: string): void => {
    const item = this.items.find((candidate) => candidate.id === id);
    if (!item || !isActive(item.state)) {
      return;
    }
    this.release(id);
    this.files.delete(id);
    this.setState(id, { kind: 'cancelled' });
    this.pump();
  };

  /** Cancels every waiting and running file; a `reason` is kept on each row so the row can say why (E9). */
  cancelAll = (reason?: CancelReason): void => {
    const state: UploadItemState = reason === undefined ? { kind: 'cancelled' } : { kind: 'cancelled', reason };
    for (const item of this.items) {
      if (isActive(item.state)) {
        this.release(item.id);
        this.files.delete(item.id);
        this.items = this.items.map((candidate) => (candidate.id === item.id ? { ...candidate, state } : candidate));
      }
    }
    this.emit();
  };

  /** Puts a retryable row back in the queue. */
  retry = (id: string): void => {
    const item = this.items.find((candidate) => candidate.id === id);
    if (!item || !isRetryable(item.state) || !this.files.has(id)) {
      return;
    }
    this.suspects.delete(id);
    this.setState(id, { kind: 'waiting' });
    this.pump();
  };

  /** Makes a folder for files to come; without a connection once more when the server answers again. */
  async createFolder<T extends { readonly ok: true } | { readonly ok: false; readonly error: NormalizedApiError }>(create: () => Promise<T>): Promise<T> {
    const created = await create();
    if (created.ok || !isOutage(created.error)) return created;
    await this.untilServer(() => true);
    return create();
  }

  /** Removes done, cancelled and failed rows (and stopped ones). */
  clearFinished(): void {
    const keep = this.items.filter((item) => isActive(item.state));
    for (const item of this.items) {
      if (!isActive(item.state)) {
        this.files.delete(item.id);
      }
    }
    this.items = keep;
    this.emit();
  }

  private emit(): void {
    for (const listener of [...this.listeners]) {
      listener();
    }
  }

  private setState(id: string, state: UploadItemState): void {
    this.items = this.items.map((item) => (item.id === id ? { ...item, state } : item));
    this.emit();
  }

  private release(id: string): void {
    const control = this.controls.get(id);
    if (control) {
      if (control.timer !== undefined) {
        clearInterval(control.timer);
      }
      this.controls.delete(id);
      control.controller.abort();
    }
  }

  private runningCount(): number {
    return this.items.filter((item) => item.state.kind === 'uploading' || item.state.kind === 'rateWait').length;
  }

  /** Resolves when the server answers again; sent files wait as long. True when it was there all along. */
  private untilServer(isWanted: () => boolean): Promise<boolean> {
    this.outage ??= this.askForServer(isWanted).finally(() => {
      this.outage = null;
    });
    return this.outage;
  }

  private async askForServer(isWanted: () => boolean): Promise<boolean> {
    const ask = this.options.isServerReady ?? (() => isServerReady(this.options.uploadOptions?.baseUrl));
    if (await ask()) return true;
    do {
      await new Promise<void>((resolve) => {
        const done = (): void => {
          clearTimeout(timer);
          window.removeEventListener('online', done);
          resolve();
        };
        const timer = setTimeout(done, ASK_AGAIN_MS);
        window.addEventListener('online', done);
      });
    } while (isWanted() && !(await ask()));
    return false;
  }

  private pump(): void {
    if (this.outage) {
      return;
    }
    const limit = this.options.concurrency ?? 2;
    for (;;) {
      if (this.runningCount() >= limit) {
        return;
      }
      const next = this.items.find((item) => item.state.kind === 'waiting');
      if (!next) {
        return;
      }
      this.start(next.id, true);
    }
  }

  private start(id: string, firstAttempt: boolean): void {
    const file = this.files.get(id);
    const item = this.items.find((candidate) => candidate.id === id);
    if (!file || !item) {
      return;
    }
    const control: Control = { controller: new AbortController() };
    this.controls.set(id, control);
    this.setState(id, { kind: 'uploading', percent: 0 });
    const send: UploadSender =
      this.options.upload ??
      ((target, blob, sendOptions) =>
        uploadLibraryFile(target.libraryId, target.folderId, blob, { ...this.options.uploadOptions, ...sendOptions }));
    void send(item.target, file, {
      signal: control.controller.signal,
      onProgress: (loaded, total) => {
        if (this.controls.get(id) !== control) {
          return;
        }
        const percent = total > 0 ? Math.min(100, Math.floor((loaded / total) * 100)) : 0;
        const current = this.items.find((candidate) => candidate.id === id);
        if (current?.state.kind === 'uploading' && current.state.percent !== percent) {
          this.setState(id, { kind: 'uploading', percent });
        }
      },
    }).then((result) => {
      if (this.controls.get(id) !== control) {
        return; // cancelled meanwhile
      }
      this.settle(id, control, result, firstAttempt);
    });
  }

  private settle(id: string, control: Control, result: UploadResult, firstAttempt: boolean): void {
    const item = this.items.find((candidate) => candidate.id === id);
    if (!item) {
      return;
    }
    if (result.ok) {
      this.controls.delete(id);
      this.files.delete(id);
      this.suspects.delete(id);
      this.setState(id, { kind: 'done', result: result.data });
      this.options.onUploaded?.(item, result.data);
      this.pump();
      return;
    }
    const { error } = result;
    if (error.kind === 'catalogue' && error.code === 'rate_limited' && firstAttempt) {
      const raw = error.details.retryAfterSeconds ?? DEFAULT_WAIT_SECONDS;
      let seconds = Math.min(MAX_WAIT_SECONDS, Math.max(1, raw));
      this.setState(id, { kind: 'rateWait', seconds });
      control.timer = setInterval(() => {
        seconds -= 1;
        if (seconds > 0) {
          this.setState(id, { kind: 'rateWait', seconds });
          return;
        }
        clearInterval(control.timer);
        this.controls.delete(id);
        this.start(id, false);
      }, 1000);
      return;
    }
    this.controls.delete(id);
    if (isOutage(error) && !this.suspects.has(id)) {
      this.setState(id, { kind: 'waiting', isInterrupted: true });
      void this.untilServer(this.hasActive).then((wasThere) => {
        if (wasThere) this.suspects.add(id);
        this.pump();
      });
      return;
    }
    const failure: UploadFailure = { kind: 'api', error };
    this.setState(id, { kind: 'failed', failure });
    if (error.kind === 'catalogue' && error.code === 'storage_full') {
      for (const candidate of this.items) {
        if (candidate.state.kind === 'rateWait') {
          this.release(candidate.id); // clears the pause timer; the file stays for Retry
        }
      }
      this.items = this.items.map((candidate) =>
        candidate.state.kind === 'waiting' || candidate.state.kind === 'rateWait'
          ? { ...candidate, state: { kind: 'stopped' } }
          : candidate,
      );
      this.emit();
    }
    this.options.onFailed?.({ ...item, state: { kind: 'failed', failure } }, failure);
    this.pump();
  }
}
