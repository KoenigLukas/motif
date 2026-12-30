import { act, render } from '@testing-library/react';
import { createElement } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ApiResult } from '../api';
import { normalizeNetworkError } from '../errors/catalogue';
import type { LiveDocumentLike } from './connection';
import { REREAD_TIMING, type RereadHandle, type RereadView } from './rereadScheduler';
import { createTestLiveUpdates } from './testing';
import { useLiveReload } from './useLiveReload';

const OK: ApiResult<unknown> = { ok: true, data: {}, status: 200 } as ApiResult<unknown>;
const FAIL: ApiResult<unknown> = {
  ok: false,
  error: normalizeNetworkError(),
} as ApiResult<unknown>;

class FakeDocument implements LiveDocumentLike {
  visibilityState: DocumentVisibilityState = 'visible';
  private readonly listeners = new Set<(event: Event) => void>();
  addEventListener(_type: string, listener: (event: Event) => void): void {
    this.listeners.add(listener);
  }
  removeEventListener(_type: string, listener: (event: Event) => void): void {
    this.listeners.delete(listener);
  }
  set(state: DocumentVisibilityState): void {
    this.visibilityState = state;
    for (const listener of [...this.listeners]) {
      listener(new Event('visibilitychange'));
    }
  }
}

interface Pending {
  resolve(result: ApiResult<unknown> | boolean): void;
}

function setup(random = () => 0.5) {
  const doc = new FakeDocument();
  const live = createTestLiveUpdates({ document: doc, random });
  const pending: Pending[] = [];
  const make = (over?: Partial<RereadView>): { handle: RereadHandle; failures: () => number } => {
    let failures = 0;
    const handle = live.scheduler.register({
      resourceTypes: ['speaker'],
      read: () =>
        new Promise((resolve) => {
          pending.push({ resolve });
        }),
      onFailure: () => {
        failures += 1;
      },
      ...over,
    });
    return { handle, failures: () => failures };
  };
  /** Answers the oldest unanswered read. */
  const answer = async (result: ApiResult<unknown> | boolean = OK): Promise<void> => {
    pending.shift()?.resolve(result);
    await vi.advanceTimersByTimeAsync(0);
  };
  return { doc, live, make, answer, pending };
}

const speakerChanged = (live: ReturnType<typeof setup>['live'], id?: string): void =>
  live.changed('speaker', id);

beforeEach(() => {
  vi.useFakeTimers();
});
afterEach(() => {
  vi.useRealTimers();
});

describe('re-read scheduler', () => {
  // Verifies: CON-APP-002 (T8: the first read starts at once when idle)
  it('starts the first read at once', () => {
    const { live, make, pending } = setup();
    const { handle } = make();
    speakerChanged(live, 's1');
    expect(handle.reads()).toBe(1);
    expect(pending).toHaveLength(1);
  });

  // Verifies: CON-APP-002 (T8: exactly one trailing read), NFR-SEC-001
  it('reads once more for all events that came shortly after the first', async () => {
    const { live, make, answer } = setup();
    const { handle } = make();
    speakerChanged(live, 's1');
    await answer();
    for (let i = 0; i < 5; i += 1) {
      speakerChanged(live, `s${i}`);
    }
    await vi.advanceTimersByTimeAsync(REREAD_TIMING.gapMs - 1);
    expect(handle.reads()).toBe(1);
    await vi.advanceTimersByTimeAsync(1);
    expect(handle.reads()).toBe(2);
    await answer();
    await vi.advanceTimersByTimeAsync(5_000);
    expect(handle.reads()).toBe(2);
  });

  // Verifies: FR-PLAY-010, NFR-SEC-001 (T8: a few reads at once, then one per second)
  it('follows a few changes at once and paces a view that keeps changing', async () => {
    const { live, make } = setup();
    const { handle } = make({ read: () => Promise.resolve(OK) });
    const change = async (seconds: number) => {
      for (let i = 0; i < seconds * 20; i += 1) {
        speakerChanged(live, 's1');
        await vi.advanceTimersByTimeAsync(50);
      }
    };
    await change(0.7);
    expect(handle.reads()).toBe(REREAD_TIMING.burst);
    await change(20);
    expect(handle.reads()).toBeLessThanOrEqual(REREAD_TIMING.burst + 21);
    await vi.advanceTimersByTimeAsync(REREAD_TIMING.paceMs * REREAD_TIMING.burst);
    const before = handle.reads();
    await change(0.7);
    expect(handle.reads()).toBe(before + REREAD_TIMING.burst);
  });

  // Verifies: FR-PLAY-010 (a device whose clock is corrected)
  it('goes on reading at once after the clock was set back', async () => {
    const { live, make, answer } = setup();
    const { handle } = make();
    speakerChanged(live, 's1');
    await answer();
    vi.setSystemTime(Date.now() - 3_600_000);
    speakerChanged(live, 's1');
    expect(handle.reads()).toBe(2);
  });

  // Verifies: CON-APP-002 (events are deduplicated by resourceType and resourceId)
  it('collapses identical events into one trailing read', async () => {
    const { live, make, answer } = setup();
    const { handle } = make();
    speakerChanged(live, 's1');
    speakerChanged(live, 's1');
    speakerChanged(live, 's1');
    expect(handle.reads()).toBe(1);
    await answer();
    await vi.advanceTimersByTimeAsync(REREAD_TIMING.paceMs);
    expect(handle.reads()).toBe(2);
  });

  // Verifies: NFR-SEC-001 (a storm of more than 50 events in a second becomes one resync)
  it('turns more than 50 events within a second into one resync', async () => {
    const { live, make } = setup();
    const a = make();
    const b = make({ resourceTypes: ['room'] });
    for (let i = 0; i < 51; i += 1) {
      speakerChanged(live, `s${i}`);
    }
    expect(live.scheduler.getStats().storms).toBe(1);
    expect(a.handle.reads()).toBe(1);
    expect(b.handle.reads()).toBe(1); // the resync reloads the room view too
  });

  // Verifies: FR-PLAY-010 (LU-2, LU-7: reloadDue reloads every view once; a resync right after does not repeat it)
  it('reloads every view once on reloadDue and not again for a resync right after', async () => {
    const { live, make, answer } = setup();
    const a = make();
    const b = make({ resourceTypes: ['room'] });
    live.source.opened({ firstOpen: true, reloadDue: true });
    expect(a.handle.reads()).toBe(1);
    expect(b.handle.reads()).toBe(1);
    await answer();
    await answer();
    live.resync();
    await vi.advanceTimersByTimeAsync(REREAD_TIMING.paceMs * 2);
    expect(a.handle.reads()).toBe(1);
    expect(b.handle.reads()).toBe(1);
  });

  // Verifies: NFR-SEC-001 (a storm right after an open reload still reloads every view)
  it('reloads views matched only by the last storm event even right after an open reload', () => {
    const { live, make } = setup();
    const rooms = make({ resourceTypes: ['room'] });
    live.source.opened({ reloadDue: true });
    expect(rooms.handle.reads()).toBe(1);
    const other = make({ resourceTypes: ['room'], match: (e) => e.resourceId === 'last' });
    for (let i = 0; i < 50; i += 1) {
      speakerChanged(live, `s${i}`);
    }
    live.changed('room', 'last');
    expect(live.scheduler.getStats().storms).toBe(1);
    expect(other.handle.reads()).toBe(1);
  });

  // Verifies: NFR-SEC-001, CON-APP-002 (LU-10: refused stream, visible tab re-reads at most once per 15 s)
  it('re-reads on visible while refused, at most once per 15 seconds', async () => {
    const { doc, live, make, answer } = setup();
    const a = make();
    live.source.status('refused');
    doc.set('hidden');
    doc.set('visible');
    expect(a.handle.reads()).toBe(1);
    await answer();
    await vi.advanceTimersByTimeAsync(10_000);
    doc.set('hidden');
    doc.set('visible');
    expect(a.handle.reads()).toBe(1);
    await vi.advanceTimersByTimeAsync(6_000);
    doc.set('hidden');
    doc.set('visible');
    expect(a.handle.reads()).toBe(2);
  });

  // Verifies: NFR-SEC-001, FR-PLAY-010 (LU-14: hidden tab marks dirty, runs no read; one coalesced read on visible)
  it('marks views dirty while hidden and reads once when visible again', async () => {
    const { doc, live, make } = setup();
    const a = make();
    const b = make({ resourceTypes: ['room'] });
    doc.set('hidden');
    speakerChanged(live, 's1');
    speakerChanged(live, 's2');
    live.resync();
    await vi.advanceTimersByTimeAsync(60_000);
    expect(a.handle.reads()).toBe(0);
    expect(b.handle.reads()).toBe(0);
    doc.set('visible');
    expect(a.handle.reads()).toBe(1);
    expect(b.handle.reads()).toBe(1);
    doc.set('hidden');
    doc.set('visible');
    expect(a.handle.reads()).toBe(1); // nothing dirty: no read
  });

  // Verifies: CON-APP-002 (T9: a failed background read is retried once after 2 to 4 s, then the old data stays)
  it('retries a failed read once after 2 to 4 seconds and then gives up', async () => {
    const { live, make, answer } = setup(() => 0.5);
    const { handle, failures } = make();
    speakerChanged(live, 's1');
    await answer(FAIL);
    await vi.advanceTimersByTimeAsync(2_999);
    expect(handle.reads()).toBe(1);
    await vi.advanceTimersByTimeAsync(1);
    expect(handle.reads()).toBe(2);
    expect(failures()).toBe(0);
    await answer(FAIL);
    expect(failures()).toBe(1);
    await vi.advanceTimersByTimeAsync(60_000);
    expect(handle.reads()).toBe(2);
  });

  // Verifies: CON-APP-002 (P5: an event while a read is in flight causes exactly one trailing read)
  it('starts one trailing read after an in-flight read when events arrive meanwhile', async () => {
    const { live, make, answer } = setup();
    const { handle } = make();
    speakerChanged(live, 's1');
    speakerChanged(live, 's2');
    live.resync();
    expect(handle.reads()).toBe(1);
    await vi.advanceTimersByTimeAsync(5_000); // still in flight: not repeated
    expect(handle.reads()).toBe(1);
    await answer();
    await vi.advanceTimersByTimeAsync(0);
    expect(handle.reads()).toBe(2);
    await answer();
    await vi.advanceTimersByTimeAsync(5_000);
    expect(handle.reads()).toBe(2);
  });

  // Verifies: CON-APP-002 (matching: an absent resourceId matches every view of the type)
  it('matches by type, by match() and by an absent resourceId', () => {
    const { live, make } = setup();
    const one = make({ match: (e) => e.resourceId === 'a' });
    const rooms = make({ resourceTypes: ['room'] });
    speakerChanged(live, 'b');
    expect(one.handle.reads()).toBe(0);
    expect(rooms.handle.reads()).toBe(0);
    speakerChanged(live);
    expect(one.handle.reads()).toBe(1); // no resourceId: matches all views of the type
    expect(rooms.handle.reads()).toBe(0);
  });

  it('stops reading after unregister', async () => {
    const { live, make, answer } = setup();
    const { handle } = make();
    speakerChanged(live, 's1');
    speakerChanged(live, 's2');
    handle.unregister();
    await answer();
    await vi.advanceTimersByTimeAsync(10_000);
    live.resync();
    expect(handle.reads()).toBe(1);
  });
});

describe('useLiveReload', () => {
  function Probe(props: { refresh: () => Promise<boolean> }): null {
    useLiveReload({ resourceTypes: ['speaker'], refresh: props.refresh });
    return null;
  }

  // Verifies: CON-APP-002 (the hook registers while mounted and drives the silent refresh)
  it('calls refresh on a matching event and unregisters on unmount', () => {
    const live = createTestLiveUpdates();
    const refresh = vi.fn(() => Promise.resolve(true));
    const view = render(createElement(Probe, { refresh }), { wrapper: live.Provider });
    expect(live.scheduler.getStats().views).toBe(1);
    act(() => live.changed('speaker', 's1'));
    expect(refresh).toHaveBeenCalledTimes(1);
    act(() => live.changed('room', 'r1'));
    expect(refresh).toHaveBeenCalledTimes(1);
    view.unmount();
    expect(live.scheduler.getStats().views).toBe(0);
    live.resync();
    expect(refresh).toHaveBeenCalledTimes(1);
  });
});
