import type { UploadFile } from './upload';

/** A scripted XMLHttpRequest for the upload tests (jsdom has no upload progress). */
export class FakeXhr {
  method = '';
  url = '';
  headers: Record<string, string> = {};
  withCredentials = false;
  sent: unknown = undefined;
  aborted = false;
  status = 0;
  responseText = '';
  private responseHeaders = '';
  upload: { onprogress: ((event: ProgressEvent) => void) | null } = { onprogress: null };
  onload: (() => void) | null = null;
  onerror: (() => void) | null = null;
  ontimeout: (() => void) | null = null;
  onabort: (() => void) | null = null;

  open(method: string, url: string): void {
    this.method = method;
    this.url = url;
  }

  setRequestHeader(name: string, value: string): void {
    this.headers[name] = value;
  }

  send(body: unknown): void {
    this.sent = body;
  }

  abort(): void {
    this.aborted = true;
    this.onabort?.();
  }

  getAllResponseHeaders(): string {
    return this.responseHeaders;
  }

  progress(loaded: number, total: number): void {
    this.upload.onprogress?.({ lengthComputable: true, loaded, total } as ProgressEvent);
  }

  respond(status: number, body: unknown, headers: Record<string, string> = {}): void {
    this.status = status;
    this.responseText = body === undefined ? '' : JSON.stringify(body);
    this.responseHeaders = Object.entries(headers)
      .map(([name, value]) => `${name}: ${value}`)
      .join('\r\n');
    this.onload?.();
  }

  fail(): void {
    this.onerror?.();
  }

  asXhr(): XMLHttpRequest {
    return this as unknown as XMLHttpRequest;
  }
}

/** A named Blob of `size` bytes. */
export function makeFile(name: string, size = 10): UploadFile {
  return Object.assign(new Blob([new Uint8Array(size)]), { name });
}

export function errorBody(code: string, details?: Record<string, unknown>): unknown {
  return { error: { code, message: code, ...(details ? { details } : {}) } };
}
