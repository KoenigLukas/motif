import { describe, expect, it } from 'vitest';
import { render, screen } from '../../test/testingLibrary';
import { TestRouter } from '../../test/router';
import { PlayControl, type PlayControlProps } from './PlayControl';

const ORIGIN = { kind: 'room' as const, id: 'bedroom' };
const IN_ROOM_SESSION = { state: 'playing' as const, sessionId: 'sess-1', origin: ORIGIN };

function renderControl(props: Omit<PlayControlProps, 'onPlay'>) {
  return render(
    <TestRouter>
      <PlayControl {...props} onPlay={() => undefined} />
    </TestRouter>,
  );
}

describe('PlayControl member state (SP-2)', () => {
  // Verifies: FR-PLAY-001 (SP-2: a speaker row in another origin's session shows Open playback, no Play)
  it('a speaker directory row shows Open playback described by the reason, and no Play', async () => {
    renderControl({
      layout: 'row',
      target: { kind: 'speaker', id: 'deck', name: 'Deck' },
      use: true,
      playback: IN_ROOM_SESSION,
      online: true,
      originName: 'Bedroom',
    });
    expect(screen.queryByRole('button')).toBeNull();
    const open = await screen.findByRole('link', { name: 'Open playback on Deck' });
    expect(open).toHaveAttribute('href', '/playback/sess-1');
    expect(open).toHaveAccessibleDescription('Playing as part of Bedroom.');
  });

  // Verifies: FR-PLAY-001 (SP-2: rooms and groups keep the disabled Play with the visible reason)
  it('a group row in the same state keeps the disabled Play with the visible reason', async () => {
    renderControl({
      layout: 'row',
      target: { kind: 'speakerGroup', id: 'party', name: 'Party' },
      use: true,
      playback: IN_ROOM_SESSION,
      members: [{ online: true }],
    });
    const play = await screen.findByRole('button', { name: 'Play on Party' });
    expect(play).toHaveAttribute('aria-disabled', 'true');
    expect(play).toHaveAccessibleDescription(/Playing in another session\./);
    expect(screen.getByText('Playing in another session.')).toBeVisible();
  });
});
