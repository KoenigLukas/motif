import { act, cleanup, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ToastProvider } from '../components';
import type { LiveConnection, LiveListener } from '../live';
import { UpdateNotice } from './UpdateNotice';

const page = (build: string) =>
  `<!DOCTYPE html><html><head><script src="/browser-check.js"></script>
   <script type="module" crossorigin src="/assets/index-${build}.js"></script>
   <link rel="stylesheet" crossorigin href="/assets/index-${build}.css"></head><body></body></html>`;

/** What the server answers for `/`; null: it cannot be reached. */
let served: string | null;
const read = vi.fn(() =>
  served === null ? Promise.reject(new TypeError('Failed to fetch')) : Promise.resolve(new Response(served)),
);

/** The document of this tab names the files of a build, as the release bundle does. */
function runBuild(build: string) {
  for (const element of new DOMParser().parseFromString(page(build), 'text/html').querySelectorAll('script, link')) {
    const own = document.importNode(element);
    own.setAttribute('data-test-build', '');
    document.head.append(own);
  }
}

function openTab() {
  const listeners = new Set<LiveListener>();
  const connection = {
    subscribe: (listener: LiveListener) => {
      listeners.add(listener);
      return () => void listeners.delete(listener);
    },
  } as unknown as LiveConnection;
  render(
    <ToastProvider>
      <UpdateNotice connection={connection} />
    </ToastProvider>,
  );
  /** The live connection opens, for the first time or after the server was away. */
  return async () => {
    const calls = read.mock.calls.length;
    await act(async () => {
      listeners.forEach((listener) =>
        listener.onOpened?.({ firstOpen: false, afterNotice: false, afterVisibleRecovery: false, reloadDue: false }),
      );
      await new Promise((resolve) => setTimeout(resolve, 0));
    });
    return read.mock.calls.length - calls;
  };
}

const notice = () => screen.queryByText('motif was updated.');

describe('UpdateNotice (FEAT-223)', () => {
  beforeEach(() => {
    served = page('one');
    vi.stubGlobal('fetch', read);
  });
  afterEach(() => {
    cleanup();
    document.querySelectorAll('[data-test-build]').forEach((element) => element.remove());
    vi.unstubAllGlobals();
  });

  // Verifies: FR-OPS-015 (an open tab offers the pages of the new version and never loads them by itself)
  it('offers to reload once the server gives out other pages, and only then', async () => {
    runBuild('one');
    const reload = vi.fn();
    vi.stubGlobal('location', { ...window.location, reload });
    const connect = openTab();
    await connect();
    expect(notice()).toBeNull();

    // The server is not back yet, then it is: the page of a failed answer says nothing.
    served = null;
    await connect();
    expect(notice()).toBeNull();
    served = page('two');
    await connect();
    await waitFor(() => expect(notice()).toBeInTheDocument());
    expect(screen.getByRole('status')).toHaveTextContent('The music plays on while you reload.');
    expect(reload).not.toHaveBeenCalled();

    await userEvent.click(screen.getByRole('button', { name: 'Reload' }));
    expect(reload).toHaveBeenCalledOnce();
  });

  // Verifies: FR-OPS-015 (a closed offer comes back with the next update, not with the next lost connection)
  it('stays closed until another update', async () => {
    runBuild('one');
    served = page('two');
    const connect = openTab();
    await connect();
    await userEvent.click(screen.getByRole('button', { name: 'Dismiss notification' }));
    await connect();
    expect(notice()).toBeNull();

    served = page('three');
    await connect();
    expect(notice()).toBeInTheDocument();
  });

  // Verifies: FR-OPS-015 (the development server names no built files: nothing to compare)
  it('asks nothing when the page names no built files', async () => {
    const connect = openTab();
    expect(await connect()).toBe(0);
  });
});
