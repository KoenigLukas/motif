import { useSyncExternalStore } from 'react';

/**
 * change-volume E5: speakers that did not confirm a level change carry "not confirmed" until the
 * next read of the session confirms them, that is until the session's incarnation moves past the one
 * read after the refusal. Shared by the master slot and the member rows of one session view.
 */
interface Mark {
  readonly incarnation: number;
  readonly speakerIds: ReadonlySet<string>;
}

const marks = new Map<string, Mark>();
const listeners = new Set<() => void>();

function notify(): void {
  for (const listener of listeners) {
    listener();
  }
}

function subscribe(listener: () => void): () => void {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

/** Marks the speakers of a refused change, valid while the session stays at `incarnation`. */
export function markUnconfirmed(sessionId: string, incarnation: number, speakerIds: readonly string[]): void {
  marks.set(sessionId, { incarnation, speakerIds: new Set(speakerIds) });
  notify();
}

/** Clears every mark (tests). */
export function clearUnconfirmedMarks(): void {
  marks.clear();
  notify();
}

/** True while the speaker (any speaker when none is named) carries a "not confirmed" mark for this read of the session. */
export function useUnconfirmed(sessionId: string, incarnation: number, speakerId?: string): boolean {
  return useSyncExternalStore(subscribe, () => {
    const mark = marks.get(sessionId);
    return mark !== undefined && mark.incarnation === incarnation && (speakerId === undefined || mark.speakerIds.has(speakerId));
  });
}
