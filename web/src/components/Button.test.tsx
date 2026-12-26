import { createRef } from 'react';
import { act, cleanup, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { RouterProvider } from 'react-aria-components';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { CloseIcon, PlayIcon } from '../icons';
import { Button, IconButton, Link, PageHeader, SkipLink } from './index';

describe('Interactive and navigation base components', () => {
  afterEach(() => {
    cleanup();
  });
  // Verifies: NFR-APP-002
  it('renders SkipLink as the first focusable control pointing to #main (A6)', async () => {
    const user = userEvent.setup();
    render(
      <div>
        <SkipLink />
        <button type="button">Sign out</button>
        <main id="main" tabIndex={-1}>
          Content
        </main>
      </div>,
    );

    const skipLink = screen.getByRole('link', { name: 'Skip to main content' });
    expect(skipLink).toHaveAttribute('href', '#main');

    await user.tab();
    expect(skipLink).toHaveFocus();
  });

  // Verifies: NFR-APP-002
  it('supports Button variants, press interaction, and disabled state', async () => {
    const user = userEvent.setup();
    const onPress = vi.fn();

    const { rerender } = render(
      <Button variant="primary" fullWidth onPress={onPress}>
        Save
      </Button>,
    );

    const button = screen.getByRole('button', { name: 'Save' });
    await user.click(button);
    expect(onPress).toHaveBeenCalledTimes(1);

    rerender(
      <Button variant="destructive" isDisabled onPress={onPress}>
        Delete
      </Button>,
    );
    const disabled = screen.getByRole('button', { name: 'Delete' });
    expect(disabled).toBeDisabled();
    await user.click(disabled);
    expect(onPress).toHaveBeenCalledTimes(1);
  });

  // Verifies: FR-APP-006
  it('keeps Button label visible, shows spinner, and blocks duplicate activation when isPending', async () => {
    const user = userEvent.setup();
    const onPress = vi.fn();
    const onSubmit = vi.fn((e: React.FormEvent) => e.preventDefault());

    render(
      <form onSubmit={onSubmit}>
        <Button type="submit" variant="primary" isPending onPress={onPress}>
          Save
        </Button>
      </form>,
    );

    const button = screen.getByRole('button', { name: 'Save' });
    expect(button).toHaveAttribute('data-pending', 'true');
    expect(button).toHaveAttribute('aria-busy', 'true');
    expect(button).toHaveAttribute('aria-disabled', 'true');
    expect(button).toHaveAttribute('type', 'button');
    expect(screen.getByText('Save')).toBeVisible();
    expect(button.querySelector('[data-icon="loader"]')).not.toBeNull();

    await user.click(button);
    button.focus();
    await user.keyboard('{Enter}');
    expect(onPress).not.toHaveBeenCalled();
    expect(onSubmit).not.toHaveBeenCalled();
  });

  // Verifies: NFR-APP-002
  it('renders IconButton with accessible name, decorative icon, and tooltip supplement (A9)', async () => {
    const user = userEvent.setup();
    const onPress = vi.fn();

    render(
      <IconButton aria-label="Remove speaker Garage" onPress={onPress}>
        <CloseIcon />
      </IconButton>,
    );

    const button = screen.getByRole('button', {
      name: 'Remove speaker Garage',
    });
    const icon = button.querySelector('svg');
    expect(icon).toHaveAttribute('aria-hidden', 'true');

    await user.tab();
    expect(button).toHaveFocus();
    expect(await screen.findByRole('tooltip')).toHaveTextContent('Remove speaker Garage');

    await user.keyboard('{Enter}');
    expect(onPress).toHaveBeenCalledTimes(1);
  });

  // Verifies: NFR-APP-002
  it('keeps hover handlers but drops press handlers while pending, like React Aria', async () => {
    const user = userEvent.setup();
    const onHoverStart = vi.fn();
    const onPressStart = vi.fn();
    render(
      <Button isPending onHoverStart={onHoverStart} onPressStart={onPressStart}>
        Save
      </Button>,
    );
    await user.hover(screen.getByRole('button'));
    await user.click(screen.getByRole('button'));
    expect(onHoverStart).toHaveBeenCalled();
    expect(onPressStart).not.toHaveBeenCalled();
  });

  // Verifies: FR-APP-006
  it('takes the announcement label from textContent and clears it after the delay', async () => {
    vi.useFakeTimers();
    try {
      const { rerender } = render(
        <Button>
          <PlayIcon /> Refresh
        </Button>,
      );
      const region = document.querySelector('[data-pending-announcer]');
      // Created on mount, long before the first announcement.
      expect(region).not.toBeNull();
      expect(region).toHaveAttribute('aria-live', 'assertive');
      expect(region).toHaveAttribute('aria-atomic', 'true');
      expect(region).not.toHaveAttribute('role');

      act(() => screen.getByRole('button').focus());
      rerender(
        <Button isPending>
          <PlayIcon /> Refresh
        </Button>,
      );
      act(() => {
        vi.advanceTimersByTime(99);
      });
      expect(region).toHaveTextContent('');
      act(() => {
        vi.advanceTimersByTime(2);
      });
      expect(region).toHaveTextContent('Refresh, loading');
      act(() => {
        vi.advanceTimersByTime(7000);
      });
      expect(region).toHaveTextContent('');
    } finally {
      vi.useRealTimers();
    }
  });

  // Verifies: NFR-APP-002
  it('wraps RAC Link with RouterProvider integration and preserves aria-current', async () => {
    const user = userEvent.setup();
    const navigate = vi.fn();

    render(
      <RouterProvider navigate={navigate}>
        <nav aria-label="Main">
          <Link variant="nav" href="/speakers" aria-current="page">
            Speakers
          </Link>
          <Link variant="inline" href="/rooms">
            Rooms
          </Link>
        </nav>
      </RouterProvider>,
    );

    const currentLink = screen.getByRole('link', { name: 'Speakers' });
    expect(currentLink).toHaveAttribute('aria-current', 'page');
    expect(currentLink).toHaveAttribute('data-current', 'true');

    const roomsLink = screen.getByRole('link', { name: 'Rooms' });
    await user.click(roomsLink);
    expect(navigate).toHaveBeenCalledWith('/rooms', undefined);
  });

  // Verifies: NFR-APP-002
  it('renders PageHeader with focusable level-1 heading ref, subtitle, and action (A7, A11)', () => {
    const headingRef = createRef<HTMLHeadingElement>();

    render(
      <PageHeader
        ref={headingRef}
        title="Speakers"
        subtitle="Manage your speakers"
        action={<Button variant="primary">Adopt</Button>}
      />,
    );

    const heading = screen.getByRole('heading', { level: 1, name: 'Speakers' });
    expect(heading).toHaveAttribute('tabindex', '-1');
    expect(screen.getByText('Manage your speakers')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Adopt' })).toBeInTheDocument();

    headingRef.current?.focus();
    expect(heading).toHaveFocus();
  });
});
