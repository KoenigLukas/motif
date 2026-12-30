/**
 * The server's clock as seen from this device. Its deadlines are times of its own clock, and a device whose clock
 * is wrong would take the 30 seconds of a pairing number for over at once (BUG-158).
 */
let offset = 0;

/** Learns from the `Date` header of an answer to a request that was sent at `sentAt` or later. */
export function noteServerTime(response: Response, sentAt: number): void {
  const date = Date.parse(response.headers.get('Date') ?? '');
  if (Number.isNaN(date)) return;
  // The header has whole seconds and was written between the request and now.
  const least = date - Date.now();
  const most = date + 1000 - sentAt;
  if (offset >= least && offset <= most) return;
  offset = least <= 0 && most >= 0 ? 0 : (least + most) / 2;
}

/** The time now on the server's clock, for a comparison with a time it sent. Within a second it is this device's. */
export const serverNow = (): number => Date.now() + offset;
