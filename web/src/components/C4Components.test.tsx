import { useState } from 'react';
import { cleanup, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  Badge,
  MemberPicker,
  changeAccess,
  type AccessValue,
  type MemberPickerItem,
} from './index';

afterEach(() => {
  cleanup();
});

const SPEAKERS: MemberPickerItem[] = [
  { id: 's1', name: 'Deck', kind: 'speaker', secondary: 'No room', badge: <Badge variant="online" label="Online" /> },
  {
    id: 's2',
    name: 'Kitchen',
    secondary: 'Now in room Hall. Adding moves it to Patio.',
    searchText: 'by the stove',
  },
  { id: 's3', name: 'Hall speaker', disabledReason: 'Hall is playing. Stop its playback first.' },
];

function PickerHarness({ onChange }: { onChange?: (ids: string[]) => void }) {
  const [ids, setIds] = useState<string[]>([]);
  return (
    <MemberPicker
      label="Speakers"
      searchLabel="Search speakers"
      items={SPEAKERS}
      selectedIds={ids}
      onChange={(next) => {
        setIds(next);
        onChange?.(next);
      }}
      emptyText="No other speakers that you can manage."
    />
  );
}

describe('MemberPicker', () => {
  // Verifies: FR-ROOM-008, FR-GRP-001 (checkbox list, polite "N selected.", disabled row with reason)
  it('selects rows, announces the count and keeps disabled rows unselectable with their reason', async () => {
    const user = userEvent.setup();
    render(<PickerHarness />);

    expect(screen.getByRole('group', { name: 'Speakers' })).toBeInTheDocument();
    expect(screen.getByText('0 selected.')).toHaveAttribute('role', 'status');
    expect(screen.getByText('0 selected.')).toBeInTheDocument();
    expect(screen.getByText('Now in room Hall. Adding moves it to Patio.')).toBeInTheDocument();
    expect(screen.getByText('Online')).toBeInTheDocument();
    // FEAT-105: a row with a kind leads with that entity's icon, hidden from assistive technology.
    const deckIcon = screen.getByRole('checkbox', { name: /Deck/ }).closest('label')?.querySelector('[data-entity="speaker"]');
    expect(deckIcon).toHaveAttribute('aria-hidden', 'true');
    expect(screen.getByRole('checkbox', { name: /Kitchen/ }).closest('label')?.querySelector('[data-entity]')).toBeNull();

    const hall = screen.getByRole('checkbox', { name: /Hall speaker/ });
    expect(hall).toBeDisabled();
    expect(screen.getByText('Hall is playing. Stop its playback first.')).toBeInTheDocument();

    await user.click(screen.getByRole('checkbox', { name: /Deck/ }));
    await user.click(screen.getByRole('checkbox', { name: /Kitchen/ }));
    expect(screen.getByText('2 selected.')).toBeInTheDocument();
  });

  // Verifies: FR-ROOM-008 (BUG-134: the status stands beside the name, not on a line of its own)
  it('draws the badge in the line of the name', () => {
    render(<PickerHarness />);
    const line = screen.getByText('Deck').parentElement;
    expect(line).toContainElement(screen.getByText('Online'));
    expect(line).not.toContainElement(screen.getByText('No room'));
  });

  // Verifies: NFR-APP-002 (labelled search; selection survives narrowing)
  it('filters locally by name and extra text and keeps hidden selections', async () => {
    const user = userEvent.setup();
    const onChange = vi.fn();
    render(<PickerHarness onChange={onChange} />);

    await user.click(screen.getByRole('checkbox', { name: /Deck/ }));
    await user.type(screen.getByRole('searchbox', { name: 'Search speakers' }), 'stove');
    expect(screen.queryByRole('checkbox', { name: /Deck/ })).not.toBeInTheDocument();
    expect(screen.getByRole('checkbox', { name: /Kitchen/ })).toBeInTheDocument();
    expect(screen.getByText('1 selected.')).toBeInTheDocument();

    await user.clear(screen.getByRole('searchbox', { name: 'Search speakers' }));
    await user.type(screen.getByRole('searchbox', { name: 'Search speakers' }), 'zzz');
    expect(screen.getByText('No match for "zzz".')).toBeInTheDocument();
  });
});

describe('access rule', () => {
  // Verifies: FR-PERM-002 (GE-3: Manage implies Use; unchecking Use clears Manage)
  it('applies the Manage-implies-Use rule', () => {
    const none: AccessValue = { play: false, manage: false };
    expect(changeAccess(none, 'manage', true)).toEqual({
      value: { play: true, manage: true },
      manageCleared: false,
    });
    expect(changeAccess({ play: true, manage: true }, 'manage', false)).toEqual({
      value: { play: true, manage: false },
      manageCleared: false,
    });
    expect(changeAccess({ play: true, manage: true }, 'play', false)).toEqual({
      value: { play: false, manage: false },
      manageCleared: true,
    });
    expect(changeAccess({ play: true, manage: false }, 'play', false).manageCleared).toBe(false);
  });
});
