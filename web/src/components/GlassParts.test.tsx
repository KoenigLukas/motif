import { cleanup, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  ConfirmDialog, EmptyState, EntityIcon, Gate, SecretDialog, SectionPane, Segments, SettingRow, SettingRows, SkeletonList, StateScene, TabBar,
} from './index';

afterEach(cleanup);

const LIGHT = { ground: 'oklch(0.5 0.1 40)' };

describe('SectionPane', () => {
  // Verifies: FR-APP-016 (colour means music)
  it('is gray, and lit only by what plays there', () => {
    const { rerender } = render(<SectionPane title="Speakers" tool={<button type="button">Add</button>} />);
    const pane = screen.getByRole('region', { name: 'Speakers' });
    expect(pane).not.toHaveAttribute('data-lit');
    expect(within(pane).getByRole('button', { name: 'Add' })).toBeInTheDocument();
    rerender(<SectionPane title="Speakers" lit={LIGHT} low />);
    const lit = screen.getByRole('region', { name: 'Speakers' });
    expect(lit).toHaveAttribute('data-lit');
    expect(lit).toHaveAttribute('data-low');
  });

  // Verifies: NFR-APP-002
  it('opens a page by its heading, or takes a name without one', () => {
    render(<><SectionPane title="Kitchen" to="/rooms/1" headingId="kitchen" /><SectionPane aria-label="Users">list</SectionPane></>);
    const heading = screen.getByRole('heading', { level: 2, name: 'Kitchen' });
    expect(heading).toHaveAttribute('id', 'kitchen');
    expect(within(heading).getByRole('link', { name: 'Kitchen' })).toHaveAttribute('href', '/rooms/1');
    expect(within(screen.getByRole('region', { name: 'Users' })).queryByRole('heading')).toBeNull();
  });
});

describe('SettingRow', () => {
  // Verifies: NFR-APP-002
  it('opens a page, does something, or only tells; its controls stand outside the link', async () => {
    const onPress = vi.fn();
    const onAction = vi.fn();
    render(
      <SettingRows label="Rows">
        <SettingRow title="Radio" note="Offline" to="/speakers/1" />
        <SettingRow title="Password" onPress={onPress} end={<button type="button">Change</button>} />
        <SettingRow title="Volume" below={<p>Checked</p>} menu={{ label: 'More for Volume', items: [{ id: 'x', label: 'Remove' }], onAction }} />
      </SettingRows>,
    );
    const [radio, password, volume] = within(screen.getByRole('list', { name: 'Rows' })).getAllByRole('listitem');
    expect(within(radio!).getByRole('link', { name: 'Radio Offline' })).toHaveAttribute('href', '/speakers/1');
    expect(radio!.querySelector('[data-icon="chevron-right"]')).not.toBeNull();
    // With a control at the end the arrow is gone.
    expect(password!.querySelector('[data-icon="chevron-right"]')).toBeNull();
    await userEvent.click(within(password!).getByRole('button', { name: 'Password' }));
    expect(onPress).toHaveBeenCalledTimes(1);
    expect(within(password!).getByRole('button', { name: 'Change' }).parentElement?.closest('button')).toBeNull();
    expect(within(volume!).queryByRole('link')).toBeNull();
    expect(volume).toHaveTextContent('Checked');
    await userEvent.click(within(volume!).getByRole('button', { name: 'More for Volume' }));
    await userEvent.click(screen.getByRole('menuitem', { name: 'Remove' }));
    expect(onAction).toHaveBeenCalledWith('x');
  });
});

describe('Segments and TabBar', () => {
  // Verifies: NFR-APP-002
  it('chooses one position by pointer and arrow key, and none while disabled', async () => {
    const user = userEvent.setup();
    const onChange = vi.fn();
    function Host({ isDisabled = false }) {
      const [value, setValue] = useState<'system' | 'light' | 'dark'>('system');
      return (
        <Segments
          label="Look"
          value={value}
          isDisabled={isDisabled}
          onChange={(next) => { onChange(next); setValue(next); }}
          options={[{ value: 'system', label: 'System' }, { value: 'light', label: 'Light' }, { value: 'dark', label: 'Dark' }]}
        />
      );
    }
    const { rerender } = render(<Host />);
    expect(within(screen.getByRole('radiogroup', { name: 'Look' })).getByRole('radio', { name: 'System' })).toBeChecked();
    await user.click(screen.getByRole('radio', { name: 'Light' }));
    await user.keyboard('{ArrowRight}');
    expect(onChange.mock.calls).toEqual([['light'], ['dark']]);
    rerender(<Host isDisabled />);
    await user.click(screen.getByRole('radio', { name: 'System' }));
    expect(onChange).toHaveBeenCalledTimes(2);
  });

  // Verifies: NFR-APP-002
  it('marks the current tab and reads what waits behind another one', () => {
    render(
      <TabBar
        label="Administration"
        items={[
          { href: '/a', label: 'Users', isCurrent: true, badge: { count: 0, label: 'waiting' } },
          { href: '/b', label: 'New speakers', badge: { count: 2, label: 'waiting' } },
        ]}
      />,
    );
    const bar = screen.getByRole('navigation', { name: 'Administration' });
    expect(within(bar).getByRole('link', { name: 'Users' })).toHaveAttribute('aria-current', 'page');
    const waiting = within(bar).getByRole('link', { name: 'New speakers, 2 waiting' });
    expect(waiting).not.toHaveAttribute('aria-current');
  });
});

describe('scenes, gate and skeletons', () => {
  // Verifies: NFR-APP-001
  it('shows tiles on a page and only words in a pane', () => {
    const { container } = render(<EmptyState title="No speakers yet." icon={<EntityIcon kind="speaker" />} />);
    expect(container.querySelector('[data-speaker-cabinet]')).not.toBeNull();
    cleanup();
    const small = render(<StateScene art="tiles" size="pane" title="Nothing here" />);
    expect(small.container.querySelector('svg')).toBeNull();
    expect(screen.getByRole('heading', { level: 2, name: 'Nothing here' })).toHaveAttribute('tabindex', '-1');
  });

  // Verifies: NFR-APP-002
  it('gives a screen without navigation one main landmark, with the line below inside it', () => {
    render(<Gate title="Welcome home" after="First start?"><button type="button">Sign in</button></Gate>);
    const main = screen.getByRole('main');
    expect(within(main).getByRole('heading', { level: 1, name: 'Welcome home' })).toBeInTheDocument();
    expect(main).toHaveTextContent('First start?');
    expect(within(main).getByRole('img', { name: 'motif' })).toBeInTheDocument();
  });

  // Verifies: FR-APP-006
  it('draws as many bones as the shape usually has, or as asked', () => {
    const count = (node: React.ReactElement) => {
      const found = render(node).container.querySelectorAll('li').length;
      cleanup();
      return found;
    };
    expect(count(<SkeletonList statusText="Loading." shape="hero" />)).toBe(1);
    expect(count(<SkeletonList statusText="Loading." shape="tiles" />)).toBe(6);
    expect(count(<SkeletonList statusText="Loading." shape="tiles" rows={2} />)).toBe(2);
  });
});

describe('dialogs', () => {
  // Verifies: FR-APP-012 (S1: shown once, never lost by accident)
  it('closes a secret only by Done or the X', async () => {
    const user = userEvent.setup();
    const onDone = vi.fn();
    render(<SecretDialog title="Invitation" label="Invitation link" value="https://motif.local/signup#x" onDone={onDone} />);
    const dialog = screen.getByRole('dialog', { name: 'Invitation' });
    expect(within(dialog).getByRole('group', { name: 'Invitation link' })).toHaveTextContent('https://motif.local/signup#x');
    await user.keyboard('{Escape}');
    await user.click(document.body);
    expect(onDone).not.toHaveBeenCalled();
    await user.click(within(dialog).getByRole('button', { name: 'Done' }));
    await user.click(within(dialog).getByRole('button', { name: 'Close' }));
    expect(onDone).toHaveBeenCalledTimes(2);
  });

  // Verifies: NFR-APP-002
  it('puts the leading action first in the foot and has one Close, not two', () => {
    const dialog = (blocked: boolean) => (
      <ConfirmDialog
        isOpen
        title="Edit room"
        description=""
        confirmLabel="Save"
        confirmVariant="primary"
        cancelLabel={blocked ? 'Close' : 'Cancel'}
        blockedAlert={blocked ? { title: 'Gone.' } : null}
        leading={<button type="button">Delete room</button>}
        onConfirm={() => undefined}
        onCancel={() => undefined}
      />
    );
    const { rerender } = render(dialog(false));
    expect(screen.getAllByRole('button').map((button) => button.getAttribute('aria-label') ?? button.textContent)).toEqual(['Close', 'Delete room', 'Cancel', 'Save']);
    rerender(dialog(true));
    expect(screen.getAllByRole('button', { name: 'Close' })).toHaveLength(1);
  });
});
