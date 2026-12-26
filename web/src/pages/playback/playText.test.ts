import { describe, expect, it } from 'vitest';
import { createAppIntl } from '../../i18n';
import type { NormalizedApiError, NormalizedErrorDetails } from '../../errors';
import { playControlState, startErrorAlert, type PlayTarget } from './playText';

const intl = createAppIntl('en');
const DECK: PlayTarget = { kind: 'speaker', id: 'deck', name: 'Deck' };
const PATIO: PlayTarget = { kind: 'room', id: 'patio', name: 'Patio' };
const PARTY: PlayTarget = { kind: 'speakerGroup', id: 'party', name: 'Party' };
const NAMES = new Map([
  ['deck', 'Deck'],
  ['grill', 'Grill'],
]);

function apiError(code: string, details: NormalizedErrorDetails = {}): NormalizedApiError {
  return {
    kind: 'catalogue',
    status: 409,
    code,
    displayClass: 'inline',
    detailsText: `Code: ${code}`,
    details,
  } as unknown as NormalizedApiError;
}

describe('playControlState (SP-2)', () => {
  // Verifies: FR-APP-003 (Standard user lacks Manage)
  it('hides the control without Use and shows Play with Use alone', () => {
    expect(playControlState(intl, { target: DECK, use: false, playback: { state: 'idle' }, online: true })).toEqual({
      kind: 'hidden',
    });
    expect(playControlState(intl, { target: DECK, use: true, playback: { state: 'idle' }, online: true })).toEqual({
      kind: 'play',
      reason: null,
      sessionId: null,
    });
  });

  // Verifies: FR-PLAY-001 (SP-2: the member state is its own kind)
  it('gives the origin its session and another origin the reason with the link', () => {
    const origin = { kind: 'room' as const, id: 'patio' };
    expect(
      playControlState(intl, { target: PATIO, use: true, playback: { state: 'playing', sessionId: 's1', origin }, members: [] }),
    ).toEqual({ kind: 'origin', sessionId: 's1' });
    expect(
      playControlState(intl, {
        target: DECK,
        use: true,
        playback: { state: 'starting', sessionId: 's1', origin },
        online: true,
        originName: 'Patio',
      }),
    ).toEqual({ kind: 'member', reason: 'Playing as part of Patio.', sessionId: 's1' });
    expect(
      playControlState(intl, { target: PARTY, use: true, playback: { state: 'playing', sessionId: 's1', origin }, members: [] }),
    ).toEqual({ kind: 'member', reason: 'Playing in another session.', sessionId: 's1' });
  });

  // Verifies: FR-PLAY-006 (No member online)
  it('disables Play for busy, offline, empty and no-member-online targets', () => {
    const idle = { state: 'idle' as const };
    expect(playControlState(intl, { target: DECK, use: true, playback: { state: 'busy' }, online: true })).toMatchObject({
      reason: 'In use by another session.',
      sessionId: null,
    });
    expect(playControlState(intl, { target: DECK, use: true, playback: idle, online: false })).toMatchObject({
      reason: 'Deck is offline.',
    });
    expect(playControlState(intl, { target: PATIO, use: true, playback: idle, members: [] })).toMatchObject({
      reason: 'Patio has no speakers yet.',
    });
    expect(playControlState(intl, { target: PARTY, use: true, playback: idle, members: [] })).toMatchObject({
      reason: 'This speaker group has no speakers.',
    });
    expect(
      playControlState(intl, { target: PATIO, use: true, playback: idle, members: [{ online: false }] }),
    ).toMatchObject({ reason: 'None of the speakers in Patio is online.' });
  });
});

describe('startErrorAlert (E4 to E13)', () => {
  const context = { target: PATIO, names: NAMES, canManage: false };

  // Verifies: FR-PLAY-005 (Group start with a busy member)
  it('E4 names the busy speakers, links a visible session and says nothing about a hidden one', () => {
    expect(
      startErrorAlert(intl, apiError('speaker_busy', { speakerIds: ['deck', 'grill'], sessionId: 's9' }), context),
    ).toEqual({
      title: 'Deck and Grill are already playing in another session, so nothing was started on Patio.',
      link: { label: 'Open that playback', href: '/playback/s9' },
    });
    expect(
      startErrorAlert(intl, apiError('speaker_busy', { speakerIds: ['deck'] }), { ...context, target: DECK }),
    ).toEqual({
      title: 'Deck is already playing in another session, so nothing was started.',
      body: 'Stop that playback first, or ask the person who started it.',
    });
    expect(startErrorAlert(intl, apiError('speaker_busy', { speakerIds: ['x'] }), context).title).toBe(
      'A speaker is already playing in another session.',
    );
  });

  // Verifies: FR-PLAY-006 (No member online)
  it('E5 to E7 name the target and say nothing was started', () => {
    expect(startErrorAlert(intl, apiError('no_online_member'), context)).toEqual({
      title: 'None of the speakers in Patio is online, so nothing was started.',
      body: 'Check that they are switched on.',
    });
    expect(startErrorAlert(intl, apiError('no_online_member'), { ...context, names: new Map() }).title).toBe(
      'Patio has no speakers yet.',
    );
    expect(startErrorAlert(intl, apiError('speaker_offline'), { ...context, target: DECK })).toEqual({
      title: 'Deck is offline, so nothing was started.',
      body: 'Check its power and network, then try again.',
    });
  });

  // Verifies: FR-PLAY-006 (Empty group)
  it('E5 group_empty links Add speakers only with Manage', () => {
    expect(startErrorAlert(intl, apiError('group_empty'), { ...context, target: PARTY })).toEqual({
      title: 'This speaker group has no speakers.',
    });
    expect(startErrorAlert(intl, apiError('group_empty'), { ...context, target: PARTY, canManage: true }).link).toEqual({
      label: 'Add speakers to the group.',
      href: '/speaker-groups/party',
    });
  });

  // Verifies: NFR-PLAY-001 (Later prepare fails)
  it('E11 and E12 offer one Retry and fall back to the 5.3 text for an unknown speaker', () => {
    expect(startErrorAlert(intl, apiError('node_refused', { speakerIds: ['grill'] }), context)).toEqual({
      title: "Grill couldn't get ready, so nothing was started.",
      body: 'Check the speaker and try again.',
      retry: true,
    });
    expect(startErrorAlert(intl, apiError('node_timeout', { speakerIds: ['nope'] }), context)).toEqual({
      title: 'A speaker did not answer in time.',
      retry: true,
    });
  });

  // Verifies: FR-PLAY-009 (Unsupported source)
  it('E1, E9, E10 and E13 use the 5.3 texts', () => {
    expect(startErrorAlert(intl, apiError('source_unsupported'), context).title).toBe('That audio source is not available.');
    expect(startErrorAlert(intl, apiError('not_found'), context)).toMatchObject({ gone: true });
    expect(startErrorAlert(intl, apiError('forbidden'), context).body).toBe('Ask an administrator.');
    const network = { ...apiError('x'), kind: 'network', code: null } as unknown as NormalizedApiError;
    expect(startErrorAlert(intl, network, context).title).toBe(
      "Can't reach the motif server, so it is not clear whether playback started.",
    );
  });

  it('joins names in plain English', () => {
  });
});
