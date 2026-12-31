import { createRef } from 'react';
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { SpeakerIcon } from '../icons';
import {
  Alert,
  Badge,
  CountBadge,
  EmptyState,
  FullPageState,
  SkeletonBlock,
  SkeletonList,
  ToastProvider,
  useToast,
  type BadgeVariant,
} from './index';

describe('Feedback, state, and badge components', () => {
  afterEach(() => {
    vi.useRealTimers();
    cleanup();
  });

  // Verifies: NFR-APP-001
  // Verifies: NFR-APP-002
  it('renders Alert with semantic live-region roles, icon, collapsed Details, and action (A14, A20, M2)', async () => {
    const user = userEvent.setup();
    const onRetry = vi.fn();
    const onDismiss = vi.fn();

    const { rerender } = render(
      <Alert
        variant="danger"
        title="You do not have permission to do that."
        body="Ask an administrator."
        details="Code: forbidden"
        action={{ label: 'Retry', onPress: onRetry }}
        onDismiss={onDismiss}
      />,
    );

    const alert = screen.getByRole('alert');
    expect(alert).toHaveTextContent('You do not have permission to do that.');
    expect(alert).toHaveTextContent('Ask an administrator.');
    expect(alert.querySelector('[data-icon="alert-error"]')).not.toBeNull();

    const detailsEl = alert.querySelector('details');
    expect(detailsEl).not.toBeNull();
    expect(detailsEl).not.toHaveAttribute('open');
    await user.click(screen.getByText('Details'));
    expect(detailsEl).toHaveAttribute('open');
    expect(screen.getByText('Code: forbidden')).toBeVisible();

    await user.click(screen.getByRole('button', { name: 'Retry' }));
    expect(onRetry).toHaveBeenCalledTimes(1);

    await user.click(screen.getByRole('button', { name: 'Dismiss alert' }));
    expect(onDismiss).toHaveBeenCalledTimes(1);

    rerender(<Alert variant="info" title="Your session has ended. Sign in again." />);
    const status = screen.getByRole('status');
    expect(status).toHaveTextContent('Your session has ended. Sign in again.');
    expect(status.querySelector('[data-icon="alert-info"]')).not.toBeNull();
  });

  // Verifies: NFR-APP-002
  it('renders persistent Toast live regions when empty and honors 6 s auto-dismiss, hover/focus pause, and sticky errors (A14, A24)', () => {
    vi.useFakeTimers();
    const onAction = vi.fn();

    function Harness() {
      const { addToast } = useToast();
      return (
        <div>
          <button
            type="button"
            onClick={() =>
              addToast({
                variant: 'success',
                title: 'Speaker Garage renamed.',
                action: { label: 'Undo', onPress: onAction },
              })
            }
          >
            Add success
          </button>
          <button
            type="button"
            onClick={() =>
              addToast({
                id: 'speaker-err',
                variant: 'danger',
                title: 'Speaker Garage could not stop.',
              })
            }
          >
            Add error
          </button>
        </div>
      );
    }

    render(
      <ToastProvider>
        <Harness />
      </ToastProvider>,
    );

    // A14: persistent live regions present in DOM before any toast appears
    const politeRegion = screen.getByRole('status');
    const assertiveRegion = screen.getByRole('alert');
    expect(politeRegion).toHaveAttribute('aria-live', 'polite');
    expect(assertiveRegion).toHaveAttribute('aria-live', 'assertive');
    expect(politeRegion).toBeEmptyDOMElement();
    expect(assertiveRegion).toBeEmptyDOMElement();

    // Auto-dismiss after 6000 ms
    fireEvent.click(screen.getByRole('button', { name: 'Add success' }));
    expect(within(politeRegion).getByText('Speaker Garage renamed.')).toBeInTheDocument();

    act(() => {
      vi.advanceTimersByTime(5999);
    });
    expect(within(politeRegion).getByText('Speaker Garage renamed.')).toBeInTheDocument();

    act(() => {
      vi.advanceTimersByTime(1);
    });
    expect(within(politeRegion).queryByText('Speaker Garage renamed.')).not.toBeInTheDocument();

    // Pause on hover, resume remaining time on mouseLeave
    fireEvent.click(screen.getByRole('button', { name: 'Add success' }));
    const toastTitle = within(politeRegion).getByText('Speaker Garage renamed.');
    const toastCard = toastTitle.parentElement?.parentElement;
    expect(toastCard).not.toBeNull();

    act(() => {
      vi.advanceTimersByTime(3000);
    });
    fireEvent.mouseEnter(toastCard!);

    act(() => {
      vi.advanceTimersByTime(20000);
    });
    expect(within(politeRegion).getByText('Speaker Garage renamed.')).toBeInTheDocument();

    fireEvent.mouseLeave(toastCard!);
    act(() => {
      vi.advanceTimersByTime(2999);
    });
    expect(within(politeRegion).getByText('Speaker Garage renamed.')).toBeInTheDocument();

    act(() => {
      vi.advanceTimersByTime(1);
    });
    expect(within(politeRegion).queryByText('Speaker Garage renamed.')).not.toBeInTheDocument();

    // Pause on focus inside toast, stay paused while moving focus between controls inside the toast
    fireEvent.click(screen.getByRole('button', { name: 'Add success' }));
    const actionBtn = within(politeRegion).getByRole('button', { name: 'Undo' });
    const dismissBtn = within(politeRegion).getByRole('button', { name: 'Dismiss notification' });

    fireEvent.click(actionBtn);
    expect(onAction).toHaveBeenCalledTimes(1);

    act(() => {
      vi.advanceTimersByTime(2000);
    });
    fireEvent.focus(actionBtn);
    act(() => {
      vi.advanceTimersByTime(15000);
    });
    expect(within(politeRegion).getByText('Speaker Garage renamed.')).toBeInTheDocument();

    fireEvent.blur(actionBtn, { relatedTarget: dismissBtn });
    fireEvent.focus(dismissBtn);
    act(() => {
      vi.advanceTimersByTime(15000);
    });
    expect(within(politeRegion).getByText('Speaker Garage renamed.')).toBeInTheDocument();

    fireEvent.blur(dismissBtn, { relatedTarget: null });
    act(() => {
      vi.advanceTimersByTime(4000);
    });
    expect(within(politeRegion).queryByText('Speaker Garage renamed.')).not.toBeInTheDocument();

    // Error toast never auto-dismisses, stays until dismissed or replaced
    fireEvent.click(screen.getByRole('button', { name: 'Add error' }));
    expect(within(assertiveRegion).getByText('Speaker Garage could not stop.')).toBeInTheDocument();

    act(() => {
      vi.advanceTimersByTime(60000);
    });
    expect(within(assertiveRegion).getByText('Speaker Garage could not stop.')).toBeInTheDocument();

    fireEvent.click(within(assertiveRegion).getByRole('button', { name: 'Dismiss notification' }));
    expect(within(assertiveRegion).queryByText('Speaker Garage could not stop.')).not.toBeInTheDocument();
  });

  // Verifies: NFR-APP-002
  it('closes a success toast that is only a title after 3 s, and keeps one with a body for 6 s (A24)', () => {
    vi.useFakeTimers();

    function SuccessHarness() {
      const { addToast } = useToast();
      return (
        <button
          type="button"
          onClick={() => {
            addToast({ variant: 'success', title: 'Output of Garage set to Analog jack.' });
            addToast({ variant: 'success', title: 'Album added.', body: 'Only the first files were added.' });
          }}
        >
          Save
        </button>
      );
    }

    render(
      <ToastProvider>
        <SuccessHarness />
      </ToastProvider>,
    );
    fireEvent.click(screen.getByRole('button', { name: 'Save' }));

    act(() => {
      vi.advanceTimersByTime(2999);
    });
    expect(screen.getByText('Output of Garage set to Analog jack.')).toBeInTheDocument();

    act(() => {
      vi.advanceTimersByTime(1);
    });
    expect(screen.queryByText('Output of Garage set to Analog jack.')).not.toBeInTheDocument();
    expect(screen.getByText('Album added.')).toBeInTheDocument();

    act(() => {
      vi.advanceTimersByTime(3000);
    });
    expect(screen.queryByText('Album added.')).not.toBeInTheDocument();
  });

  // Verifies: NFR-APP-002
  it('enforces >= 6000 ms floor on polite toasts, replaces matching toast id, and guards useToast', () => {
    vi.useFakeTimers();

    function BadConsumer() {
      useToast();
      return null;
    }
    expect(() => render(<BadConsumer />)).toThrow(/useToast must be used within a ToastProvider/);

    function ReplacementHarness() {
      const { addToast } = useToast();
      return (
        <button
          type="button"
          onClick={() =>
            addToast({
              id: 'short-toast',
              variant: 'info',
              title: 'Checking speakers.',
              durationMs: 1000,
            })
          }
        >
          Trigger info
        </button>
      );
    }

    render(
      <ToastProvider>
        <ReplacementHarness />
      </ToastProvider>,
    );

    const politeRegion = screen.getByRole('status');
    fireEvent.click(screen.getByRole('button', { name: 'Trigger info' }));
    fireEvent.click(screen.getByRole('button', { name: 'Trigger info' }));
    expect(within(politeRegion).getAllByText('Checking speakers.')).toHaveLength(1);

    act(() => {
      vi.advanceTimersByTime(5999);
    });
    expect(within(politeRegion).getByText('Checking speakers.')).toBeInTheDocument();

    act(() => {
      vi.advanceTimersByTime(1);
    });
    expect(within(politeRegion).queryByText('Checking speakers.')).not.toBeInTheDocument();
  });

  // Verifies: FR-APP-006
  // Verifies: NFR-APP-002
  it('renders static aria-busy SkeletonList and shows M9 slow-load Retry alert after 10 s (A14, A21, M9)', () => {
    vi.useFakeTimers();
    const onRetry = vi.fn();

    const { container } = render(
      <div>
        <SkeletonBlock width="medium" />
        <SkeletonList
          statusText="Loading speakers."
          rows={3}
          slowMessage="The speakers have not loaded yet."
          onRetry={onRetry}
        />
      </div>,
    );

    const busyRegion = container.querySelector('[aria-busy="true"]');
    expect(busyRegion).not.toBeNull();
    expect(screen.getByRole('status')).toHaveTextContent('Loading speakers.');
    const hiddenList = busyRegion?.querySelector('ul[aria-hidden="true"]');
    expect(hiddenList?.querySelectorAll('li')).toHaveLength(3);

    expect(screen.queryByText('This is taking longer than expected.')).not.toBeInTheDocument();

    act(() => {
      vi.advanceTimersByTime(9999);
    });
    expect(screen.queryByText('This is taking longer than expected.')).not.toBeInTheDocument();

    act(() => {
      vi.advanceTimersByTime(1);
    });
    expect(screen.getByText('This is taking longer than expected.')).toBeInTheDocument();
    expect(screen.getByText('The speakers have not loaded yet.')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(onRetry).toHaveBeenCalledTimes(1);
    expect(screen.queryByText('This is taking longer than expected.')).not.toBeInTheDocument();
  });

  // Verifies: NFR-APP-001
  it('renders EmptyState with optional action and omits action cleanly when unauthorized (M7)', () => {
    const { rerender } = render(
      <EmptyState
        icon={<SpeakerIcon size="lg" />}
        title="No speakers yet."
        body="A speaker appears here after you add it from the pending speakers."
        action={{ label: 'Go to Pending speakers', href: '/admin/pending-speakers' }}
      />,
    );

    expect(screen.getByRole('heading', { level: 2, name: 'No speakers yet.' })).toBeInTheDocument();
    expect(
      screen.getByRole('link', { name: 'Go to Pending speakers' }),
    ).toHaveAttribute('href', '/admin/pending-speakers');

    rerender(<EmptyState icon={<SpeakerIcon size="lg" />} title="No speakers yet." />);
    expect(screen.getByRole('heading', { level: 2, name: 'No speakers yet.' })).toBeInTheDocument();
    expect(screen.queryByRole('link')).not.toBeInTheDocument();
    expect(screen.queryByRole('button')).not.toBeInTheDocument();
  });

  // Verifies: NFR-APP-001
  it('renders FullPageState matching not-ready and not-found wireframes with focusable h1', () => {
    const headingRef = createRef<HTMLHeadingElement>();
    const onRetry = vi.fn();

    const { rerender } = render(
      <FullPageState
        ref={headingRef}
        showBrandHeader
        title="Server not ready"
        body="The server is starting or not available yet. motif opens as soon as it is ready."
        secondaryText="This page will retry on its own."
        statusText="Checking again in a few seconds."
        action={{ label: 'Retry', onPress: onRetry }}
      />,
    );

    const main = screen.getByRole('main');
    expect(main).toHaveAttribute('id', 'main');
    // It goes on by itself: the ball rolls.
    expect(main.querySelector('[data-logo]')).toHaveAttribute('data-logo', 'roll');
    const h1 = screen.getByRole('heading', { level: 1, name: 'Server not ready' });
    expect(h1).toHaveAttribute('tabindex', '-1');
    headingRef.current?.focus();
    expect(h1).toHaveFocus();
    expect(screen.getByRole('status')).toHaveTextContent('Checking again in a few seconds.');
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(onRetry).toHaveBeenCalledTimes(1);

    rerender(
      <FullPageState
        title="Page not found"
        body="There is no page at this address."
        action={{ label: 'Go to Speakers', href: '/speakers' }}
      />,
    );
    expect(screen.queryByRole('main')).not.toBeInTheDocument();
    expect(screen.getByRole('heading', { level: 1, name: 'Page not found' })).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Go to Speakers' })).toHaveAttribute('href', '/speakers');
  });

  // Verifies: NFR-APP-002
  // Verifies: NFR-APP-001
  it('renders every Badge variant with an icon shape and text label (A20) and CountBadge with screen-reader label', () => {
    const cases: Array<[BadgeVariant, string]> = [
      ['online', 'Online'],
      ['offline', 'Offline'],
      ['info', 'Waiting'],
      ['warning', 'Reconnecting'],
      ['danger', 'Fault'],
      ['success', 'Connected'],
      ['can-play', 'Can play'],
      ['can-manage', 'Can manage'],
    ];

    const speakerShapes = new Set<string>();
    const rightsShapes = new Set<string>();

    for (const [variant, label] of cases) {
      const { container } = render(<Badge variant={variant} label={label} />);
      expect(container).toHaveTextContent(label);
      const svg = container.querySelector('svg');
      expect(svg, `Badge ${variant} must render an icon`).not.toBeNull();
      expect(svg).toHaveAttribute('aria-hidden', 'true');
      if (variant === 'can-play' || variant === 'can-manage') {
        rightsShapes.add(svg?.innerHTML ?? '');
      }
      if (variant === 'online' || variant === 'offline') {
        speakerShapes.add(svg?.innerHTML ?? '');
      }
    }
    expect(speakerShapes.size).toBe(2);
    // Rights badges: two distinct shapes, neither reused by a speaker-state badge.
    expect(rightsShapes.size).toBe(2);
    for (const shape of rightsShapes) {
      expect(speakerShapes.has(shape)).toBe(false);
    }

    const { container: countContainer, rerender } = render(
      <CountBadge count={0} srLabel="pending speakers" />,
    );
    expect(countContainer).toBeEmptyDOMElement();

    rerender(<CountBadge count={2} srLabel="pending speakers" />);
    const visiblePill = countContainer.querySelector('[aria-hidden="true"]');
    expect(visiblePill).toHaveTextContent('2');
    expect(countContainer).toHaveTextContent('2, 2 pending speakers');
  });
});
