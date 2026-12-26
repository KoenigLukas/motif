import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { en } from '../test/englishText';
import { ConnectionNotice, ToastProvider, useToast, type ConnectionNoticeProps } from './index';

const PAUSED = en('errors.liveUpdatesPaused.message');

function region(container: HTMLElement): HTMLElement {
  const el = container.querySelector<HTMLElement>('[data-connection-notice]');
  if (!el) throw new Error('region missing');
  return el;
}

describe('ConnectionNotice (CD2, live-updates section 7)', () => {
  afterEach(() => {
    vi.useRealTimers();
    cleanup();
  });

  // Verifies: NFR-APP-001
  // Verifies: NFR-APP-002
  it('keeps an empty polite status region while hidden and never creates an assertive one (A14, N2)', () => {
    const { container } = render(<ConnectionNotice state="hidden" />);
    const live = region(container);
    expect(live).toHaveAttribute('role', 'status');
    expect(live).toHaveAttribute('aria-live', 'polite');
    expect(live).toBeEmptyDOMElement();
    expect(container.querySelector('[role="alert"], [aria-live="assertive"]')).toBeNull();
  });

  // Verifies: NFR-APP-001 (Language audit: E4 and E6 keep a truthful lead, codes only in Details)
  it.each([
    [
      'rateLimited',
      'The server is busy. Live updates are paused, so what you see may be out of date.',
      'Code: rate_limited',
    ],
    [
      'serverError',
      'The server had a problem. Live updates are paused, so what you see may be out of date.',
      'Code: internal_error',
    ],
  ] as const)('shows its own text, Retry and collapsed Details for %s (E4, E6)', async (kind, text, details) => {
    const user = userEvent.setup();
    const onRetry = vi.fn();
    const { container } = render(
      <ConnectionNotice state="interrupted" kind={kind} onRetry={onRetry} />,
    );
    const live = region(container);
    expect(live).toHaveTextContent(text);
    expect(live).not.toHaveTextContent(PAUSED);
    expect(live.querySelector('details')).not.toHaveAttribute('open');
    await user.click(screen.getByText('Details'));
    expect(screen.getByText(details)).toBeVisible();
    await user.click(screen.getByRole('button', { name: 'Retry' }));
    expect(onRetry).toHaveBeenCalledTimes(1);
  });

  // Verifies: NFR-APP-001
  it.each([
    ['network', 'No answer from the server (network failure).'],
    ['watchdog', 'The server stopped sending updates.'],
    ['offline', 'This device is offline.'],
  ] as const)('shows the interrupted text, Retry and collapsed Details for %s (E8 to E10)', async (kind, details) => {
    const user = userEvent.setup();
    const onRetry = vi.fn();
    const { container } = render(
      <ConnectionNotice state="interrupted" kind={kind} onRetry={onRetry} />,
    );
    const live = region(container);
    expect(live).toHaveTextContent(PAUSED);
    expect(live.querySelector('[data-orb="beat"]')).not.toBeNull();
    expect(live.querySelector('details')).not.toHaveAttribute('open');
    await user.click(screen.getByText('Details'));
    expect(screen.getByText(details)).toBeVisible();
    await user.click(screen.getByRole('button', { name: 'Retry' }));
    expect(onRetry).toHaveBeenCalledTimes(1);
    expect(container.querySelector('[role="alert"], [aria-live="assertive"]')).toBeNull();
  });

  // Verifies: NFR-APP-002
  it('marks Retry aria-busy, keeps its label and stays enabled while retrying, also offline (A18)', () => {
    const onRetry = vi.fn();
    render(<ConnectionNotice state="interrupted" kind="offline" retrying onRetry={onRetry} />);
    const retry = screen.getByRole('button', { name: /Retry/ });
    expect(retry).toHaveTextContent('Retry');
    expect(retry).toHaveAttribute('data-pending', 'true');
    expect(retry).not.toBeDisabled();
  });

  // Verifies: NFR-APP-002
  it('announces recovery once in the region and shows no box when focus is outside (N2)', () => {
    const { container } = render(<ConnectionNotice state="recovered" focusInside={false} />);
    const live = region(container);
    expect(live).toHaveTextContent('Live updates are back.');
    expect(screen.queryByRole('button')).toBeNull();
    expect(live.querySelector('[data-orb="lit"]')).toBeNull();
  });

  // Verifies: NFR-APP-002
  it('stays as a success notice with Dismiss while focus is inside; Dismiss and blur call back (N6)', async () => {
    const user = userEvent.setup();
    const onDismiss = vi.fn();
    const onFocusLeave = vi.fn();
    function Harness({ state }: Pick<ConnectionNoticeProps, 'state'>) {
      return (
        <>
          <ConnectionNotice
            state={state}
            focusInside
            onRetry={() => {}}
            onDismiss={onDismiss}
            onFocusLeave={onFocusLeave}
          />
          <button type="button">Elsewhere</button>
        </>
      );
    }
    const { rerender, container } = render(<Harness state="interrupted" />);
    const retry = screen.getByRole('button', { name: 'Retry' });
    retry.focus();
    rerender(<Harness state="recovered" />);
    const dismiss = screen.getByRole('button', { name: 'Dismiss' });
    expect(dismiss).toBe(retry); // same element: focus is not lost
    expect(dismiss).toHaveFocus();
    expect(region(container)).toHaveTextContent('Live updates are back.');
    expect(region(container).querySelector('[data-orb="lit"]')).not.toBeNull();

    await user.click(dismiss);
    expect(onDismiss).toHaveBeenCalledTimes(1);

    act(() => dismiss.focus());
    fireEvent.blur(dismiss, { relatedTarget: screen.getByText('Elsewhere') });
    expect(onFocusLeave).toHaveBeenCalledTimes(1);
  });
});

describe('Toast: persistent warning, strip and merging (N4, A24)', () => {
  afterEach(() => {
    vi.useRealTimers();
    cleanup();
  });

  function Adder({ onReady }: { onReady: (api: ReturnType<typeof useToast>) => void }) {
    onReady(useToast());
    return null;
  }

  // Verifies: NFR-APP-002
  it('keeps a persistent warning after the auto-dismiss time and dismisses it by its control (A24)', () => {
    vi.useFakeTimers();
    let api!: ReturnType<typeof useToast>;
    render(
      <ToastProvider>
        <Adder onReady={(a) => (api = a)} />
      </ToastProvider>,
    );
    act(() => {
      api.addToast({ variant: 'warning', title: 'Speaker Garage is offline.', persistent: true });
      api.addToast({ variant: 'warning', title: 'Transient warning.', persistent: false });
      // A warning is persistent by default (owner decision, components.md Toast row).
      api.addToast({ variant: 'warning', title: 'Default warning.' });
    });
    expect(screen.getByText('Speaker Garage is offline.')).toBeInTheDocument();
    act(() => {
      vi.advanceTimersByTime(60_000);
    });
    expect(screen.getByText('Speaker Garage is offline.')).toBeInTheDocument();
    expect(screen.queryByText('Transient warning.')).toBeNull();
    expect(screen.getByText('Default warning.')).toBeInTheDocument();
    fireEvent.click(screen.getAllByRole('button', { name: 'Dismiss notification' })[0]!);
    expect(screen.queryByText('Speaker Garage is offline.')).toBeNull();
  });

  // Verifies: FR-PLAY-010
  it('merges toasts of one kind within one second into one composed text, and starts anew after', () => {
    vi.useFakeTimers();
    let api!: ReturnType<typeof useToast>;
    render(
      <ToastProvider>
        <Adder onReady={(a) => (api = a)} />
      </ToastProvider>,
    );
    const add = (name: string) =>
      api.addToast({
        variant: 'warning',
        persistent: true,
        title: `Speaker ${name} is offline.`,
        mergeKey: 'speaker-offline',
        mergeTitle: (n) => `${n} speakers are offline.`,
      });
    act(() => {
      add('Garage');
    });
    act(() => {
      vi.advanceTimersByTime(400);
      add('Kitchen');
    });
    expect(screen.getAllByRole('button', { name: 'Dismiss notification' })).toHaveLength(1);
    expect(screen.getByText('2 speakers are offline.')).toBeInTheDocument();
    act(() => {
      vi.advanceTimersByTime(400);
      add('Den');
    });
    expect(screen.getByText('3 speakers are offline.')).toBeInTheDocument();
    act(() => {
      vi.advanceTimersByTime(1200);
      add('Attic');
    });
    expect(screen.getAllByRole('button', { name: 'Dismiss notification' })).toHaveLength(2);
    expect(screen.getByText('Speaker Attic is offline.')).toBeInTheDocument();
  });
});
