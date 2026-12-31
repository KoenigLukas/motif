import { render, screen, waitFor } from '@testing-library/react';
import { Component, lazy, Suspense, type ReactNode } from 'react';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { readNewerPage } from '../api';
import { loadLater } from './loadLater';

vi.mock('../api', () => ({ readNewerPage: vi.fn() }));

const gone = () => Promise.reject(new TypeError('Failed to fetch dynamically imported module'));
const reload = vi.fn();

class Failed extends Component<{ children: ReactNode }, { failed: boolean }> {
  state = { failed: false };
  static getDerivedStateFromError() {
    return { failed: true };
  }
  render() {
    return this.state.failed ? 'failed' : this.props.children;
  }
}

function open(load: () => Promise<{ Page: () => ReactNode }>) {
  const Page = lazy(async () => ({ default: (await loadLater(load)).Page }));
  render(<Failed><Suspense fallback="loading"><Page /></Suspense></Failed>);
}

beforeEach(() => {
  reload.mockClear();
  vi.stubGlobal('location', { ...window.location, reload });
  vi.spyOn(console, 'error').mockImplementation(() => undefined);
});
afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

// Verifies: FR-OPS-015 (after an update an open tab still opens a page it had not loaded yet)
it('loads the address anew when the file of a page went away with an update', async () => {
  vi.mocked(readNewerPage).mockResolvedValue('/assets/index-two.js');
  open(gone);
  await waitFor(() => expect(reload).toHaveBeenCalledOnce());
  expect(screen.getByText('loading')).toBeInTheDocument();
});

// Verifies: FR-OPS-015 (a page that cannot be loaded for another reason never reloads the tab again and again)
it('passes the failure on when the server gives out the same version or no answer', async () => {
  vi.mocked(readNewerPage).mockResolvedValue(null);
  open(gone);
  expect(await screen.findByText('failed')).toBeInTheDocument();
  expect(reload).not.toHaveBeenCalled();
});
