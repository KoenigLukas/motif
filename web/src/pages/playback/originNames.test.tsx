import { screen, within } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { mockServerLifecycle, renderPage, WAIT } from '../../test/mockApp';
import { PlaybackPage } from '../PlaybackPage';

const { store, controls } = mockServerLifecycle('playback');

const reads = (operationId: string): number =>
  controls.getRequestLog().filter((entry) => entry.operationId === operationId).length;

describe('Playback origin names (CD5 PB-3)', { timeout: 20_000 }, () => {
  // PB-3 (D-206): the names come with the sessions as `originName`; no origin is read for them.
  it('names a room, a speaker and a speaker group origin from originName, without reading the origins', async () => {
    store.reset('playback-several');
    renderPage('/playback', { '/playback': <PlaybackPage /> });
    const panes = await screen.findByRole('group', { name: 'Choose another playback' }, WAIT);
    for (const name of ['Garden', 'Deck', 'Kitchen']) {
      expect(await within(panes).findByRole('button', { name: new RegExp(`^${name}: `) }, WAIT)).toBeInTheDocument();
    }
    expect(within(panes).queryByText('Speaker group')).not.toBeInTheDocument();
    expect(reads('getSpeakerGroup')).toBe(0);
    expect(reads('getSpeaker')).toBe(0);
    expect(reads('getRoom')).toBe(0);
  });
});
