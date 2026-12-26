import { useState } from 'react';
import { cleanup, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { ReactElement } from 'react';
import {
  Badge,
  KeyValueList,
  MemberStatusBadge,
  Slider,
  SpeakerConnectionBadge,
  fingerprintGroups,
  type BadgeVariant,
} from './index';

/** Status meanings and their one glyph (web/design/components.md "Status marks", FEAT-105). */
const MEANING_GLYPH: Record<string, string> = {
  online: 'online',
  offline: 'offline',
  connecting: 'loader',
  starting: 'circle-dashed',
  playing: 'playing',
  stopping: 'square-dashed',
  expired: 'timer-off',
  reconnecting: 'refresh',
  positive: 'alert-success',
  failed: 'alert-error',
  check: 'alert-warning',
  info: 'alert-info',
  unknown: 'circle-help',
  redeemed: 'user-check',
  admin: 'shield-check',
  standard: 'user',
  you: 'circle-user',
  device: 'monitor',
  canPlay: 'circle-play',
  canManage: 'pencil',
};

const BADGE_MEANING: Record<BadgeVariant, string> = {
  online: 'online',
  offline: 'offline',
  connecting: 'connecting',
  info: 'info',
  warning: 'check',
  danger: 'failed',
  success: 'positive',
  neutral: 'unknown',
  'can-play': 'canPlay',
  'can-manage': 'canManage',
  valid: 'positive',
  redeemed: 'redeemed',
  expired: 'expired',
  revoked: 'failed',
  admin: 'admin',
  standard: 'standard',
  you: 'you',
  'current-device': 'device',
};

const FP = `sha256:${'0123456789abcdef'.repeat(4)}`;

describe('C3 components', () => {
  afterEach(() => {
    cleanup();
    vi.restoreAllMocks();
  });

  // Verifies: NFR-APP-001 (state by icon plus text, never colour only)
  it('speaker badges show text and an icon for every state', () => {
    const { container } = render(
      <>
        <SpeakerConnectionBadge state="online" />
        <SpeakerConnectionBadge state="offline" />
        <SpeakerConnectionBadge state="connecting" />
      </>,
    );
    for (const text of ['Online', 'Offline', 'Connecting']) {
      expect(screen.getByText(text)).toBeInTheDocument();
    }
    expect(container.querySelectorAll('svg[aria-hidden="true"]')).toHaveLength(3);
  });

  // Verifies: NFR-APP-002 (one meaning, one glyph across Badge and MemberStatusBadge)
  it('gives each status meaning its own glyph and each glyph one meaning', () => {
    const cases: [ReactElement, string][] = [
      ...Object.entries(BADGE_MEANING).map(
        ([variant, meaning]): [ReactElement, string] => [<Badge variant={variant as BadgeVariant} label="x" />, meaning],
      ),
      [<MemberStatusBadge status="starting" />, 'starting'],
      [<MemberStatusBadge status="playing" />, 'playing'],
      [<MemberStatusBadge status="offline" />, 'offline'],
      [<MemberStatusBadge status="recovering" />, 'reconnecting'],
      [<MemberStatusBadge status="output_fault" />, 'check'],
      [<MemberStatusBadge status="stopping" />, 'stopping'],
      [<MemberStatusBadge status="stop_unconfirmed" />, 'unknown'],
    ];
    for (const [element, meaning] of cases) {
      const { container, unmount } = render(element);
      expect(container.querySelector('svg')?.getAttribute('data-icon'), meaning).toBe(MEANING_GLYPH[meaning]);
      unmount();
    }
    expect(new Set(Object.values(MEANING_GLYPH)).size).toBe(Object.keys(MEANING_GLYPH).length);
  });

  // Verifies: NFR-APP-002 (one look per status on every surface: the signal, ADR 0119)
  it('draws a playing member as a signal and keeps Online without a tone', () => {
    const { container: member } = render(<MemberStatusBadge status="playing" />);
    expect(member.firstElementChild).toHaveAttribute('data-tone', 'playing');
    const { container } = render(<SpeakerConnectionBadge state="online" size="sm" />);
    expect(container.firstElementChild).not.toHaveAttribute('data-tone');
    expect(container.firstElementChild?.className).toMatch(/sm/);
  });

  // Verifies: NFR-APP-002, ADR 0015 (grouped display, exact string copied)
  it('fingerprint is grouped by four and copies the exact string with confirmation', async () => {
    const user = userEvent.setup();
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true });

    const { prefix, groups } = fingerprintGroups(FP);
    expect(prefix).toBe('sha256:');
    expect(groups).toHaveLength(16);

    render(<KeyValueList items={[{ label: 'Server fingerprint', fingerprint: FP }, { label: 'Address', value: '10.0.0.5' }]} />);
    expect(screen.getAllByRole('term')).toHaveLength(2);
    expect(screen.getByText('10.0.0.5')).toBeInTheDocument();
    expect(screen.getByTestId('fingerprint-value').querySelectorAll('[data-group]')).toHaveLength(16);

    await user.click(screen.getByRole('button', { name: 'Copy server fingerprint' }));
    expect(writeText).toHaveBeenCalledWith(FP);
    expect(await screen.findByRole('status')).toHaveTextContent('Copied');
    expect(screen.getByRole('status')).not.toHaveTextContent('0123');
  });

  it('fingerprint says so when copying is unavailable', async () => {
    const user = userEvent.setup();
    Object.defineProperty(navigator, 'clipboard', { value: undefined, configurable: true });
    render(<KeyValueList items={[{ label: 'Fingerprint', fingerprint: FP }]} />);
    await user.click(screen.getByRole('button', { name: 'Copy fingerprint' }));
    expect(await screen.findByText(/Select the fingerprint and copy it yourself/)).toBeInTheDocument();
  });

  // Verifies: NFR-APP-002 (slider keyboard model, visible value)
  it('Slider shows the value as text and steps by 1 and 10', async () => {
    const user = userEvent.setup();
    const onChangeEnd = vi.fn();
    function Harness() {
      const [v, setV] = useState(40);
      return <Slider label="Saved volume" value={v} onChange={setV} onChangeEnd={onChangeEnd} />;
    }
    render(<Harness />);
    const thumb = screen.getByRole('slider', { name: /Saved volume/ });
    expect(thumb).toHaveAttribute('min', '0');
    expect(thumb).toHaveAttribute('max', '100');
    expect(screen.getByText('40')).toBeInTheDocument();
    thumb.focus();
    await user.keyboard('{ArrowRight}');
    expect(screen.getByText('41')).toBeInTheDocument();
    await user.keyboard('{PageUp}');
    expect(screen.getByText('51')).toBeInTheDocument();
    await user.keyboard('{Home}');
    expect(screen.getByText('Muted')).toBeInTheDocument();
    expect(onChangeEnd).toHaveBeenCalled();
  });
});
