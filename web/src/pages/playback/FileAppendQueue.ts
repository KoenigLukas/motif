import { callApi, type LibrarySort, type MotifApiClient, type MusicSelection, type PlaybackSession, type Queue, type QueueEdit } from '../../api';
import type { NormalizedApiError } from '../../errors';
import type { QueueReread } from './PlaybackSessionSlots';

/** What is added to a queue: one file, a folder with everything inside it, or the songs of a music view. */
export type AppendItem = AppendFiles | AppendMusic;

export interface AppendMusic {
  readonly kind: 'music';
  readonly selection: MusicSelection;
  /** Right after the current song, not at the end. */
  readonly next?: boolean;
}

export interface AppendFiles {
  readonly kind: 'file' | 'folder';
  readonly libraryId: string;
  readonly itemId: string;
  /** Folders only: the order shown; Default is left out (contract). */
  readonly sort: LibrarySort;
  /** Folders only (BL-9a): a random order; the sort is then left out. */
  readonly shuffle?: boolean;
}

export type AppendResult =
  /** `added` and `skipped` as the answer counts them (D-207 G9); the growth of the queue where it does not. */
  | { readonly kind: 'added'; readonly queue: Queue; readonly added: number; readonly skipped: number }
  | { readonly kind: 'failed'; readonly error: NormalizedApiError }
  /** The playback was gone when its queue was read again. */
  | { readonly kind: 'gone' }
  /** The queue had changed again at the one retry (E11). */
  | { readonly kind: 'conflict' };

export interface AppendOptions {
  readonly api: MotifApiClient;
  readonly item: AppendItem;
  /** The queue as last read. */
  readonly queue: Queue;
  /** The playback as last read; asked again for each attempt. */
  readonly session: () => Pick<PlaybackSession, 'id' | 'incarnation'>;
  /** Reads the playback and its queue again after a stale refusal. */
  readonly reread: () => Promise<QueueReread>;
}

function appendEdit(item: AppendItem): QueueEdit['edit'] {
  if (item.kind === 'music') return { op: 'add', selection: item.selection, ...(item.next ? { next: true } : {}) };
  return {
    op: 'append',
    libraryId: item.libraryId,
    itemId: item.itemId,
    // BL-9a: a shuffled folder carries no sort. Otherwise a folder is appended in the
    // order shown; absent means Default (contract). A single file carries neither.
    ...(item.kind === 'folder' && item.shuffle
      ? { shuffle: true as const }
      : item.kind === 'folder' && item.sort !== 'default'
        ? { sort: item.sort }
        : {}),
  };
}

/**
 * QU-11, QU-12: one append to the queue of a playback. A refusal because the queue changed meanwhile is
 * read again and sent once more, silently. No other failure is sent twice.
 */
export async function appendToQueue({ api, item, queue, session, reread }: AppendOptions): Promise<AppendResult> {
  let base = queue;
  let revision = base.queueRevision;
  let incarnation = Math.max(session().incarnation, base.incarnation);
  for (let attempt = 0; attempt < 2; attempt += 1) {
    const sentBase = base;
    const result = await callApi(() =>
      api.client.POST('/playback/sessions/{sessionId}/queue', {
        params: { path: { sessionId: session().id } },
        body: {
          incarnation,
          queueRevision: revision,
          edit: appendEdit(item),
        },
      }),
    );
    if (result.ok) {
      const { data } = result;
      const added = data.added ?? Math.max(0, data.items.length - sentBase.items.length);
      return { kind: 'added', queue: data, added, skipped: data.skipped ?? 0 };
    }
    const { error } = result;
    if (error.code !== 'stale_queue_revision' && error.code !== 'stale_incarnation') {
      return { kind: 'failed', error };
    }
    // E11: the queue is re-read (its new revision is shown), then one retry.
    const read = await reread();
    if (read.gone) {
      return { kind: 'gone' };
    }
    base = read.queue ?? base;
    revision = Math.max(base.queueRevision, error.details.currentQueueRevision ?? 0);
    incarnation = Math.max(
      (read.session ?? session()).incarnation,
      base.incarnation,
      error.details.currentIncarnation ?? 0,
    );
  }
  return { kind: 'conflict' };
}
