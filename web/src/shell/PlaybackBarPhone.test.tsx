import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { describe, expect, it } from 'vitest';
import { MOCK_IDS } from '../mock/scenarios';
import { mockServerLifecycle, renderMotifApp, WAIT } from '../test/mockApp';

const { server, controls } = mockServerLifecycle('playback-cover');

const KITCHEN = MOCK_IDS.kitchenSession;
const FIRST_COVER = `/api/v1/playback/sessions/${KITCHEN}/covers/${MOCK_IDS.kitchenCover}`;

async function openBar() {
  renderMotifApp('/rooms');
  const region = await screen.findByRole('region', { name: 'Now playing' }, WAIT);
  await within(region).findByText('Glass Harbour', undefined, WAIT);
  return within(region);
}
const button = (bar: Awaited<ReturnType<typeof openBar>>, name: RegExp) => bar.findByRole('button', { name }, WAIT);
const covers = (inside: HTMLElement) => [...inside.querySelectorAll('img')].map((each) => each.getAttribute('src'));

describe('A phone in the player bar', { timeout: 20_000 }, () => {
  // Verifies: FR-AUDIO-023 (cover of the phone's song), FR-APP-016
  it('shows the cover of the phone in the bar and on its room, and none after the next song', async () => {
    const bar = await openBar();
    const region = screen.getByRole('region', { name: 'Now playing' });
    const card = await screen.findByRole('article', { name: 'Kitchen' }, WAIT);
    for (const place of [region, card]) await waitFor(() => expect(covers(place)).toEqual([FIRST_COVER]), WAIT);
    controls.setBluetoothTrack(KITCHEN, { title: 'Paper Moons' });
    await bar.findByText('Paper Moons', undefined, WAIT);
    expect(document.querySelector('img')).toBeNull();
    controls.setBluetoothCover(KITCHEN);
    for (const place of [region, card]) await waitFor(() => expect(covers(place)).toHaveLength(1), WAIT);
    expect(covers(document.body)).not.toContain(FIRST_COVER);
  });

  // Verifies: FR-AUDIO-023 (the phone's state counts), FR-AUDIO-016
  it('turns to Resume only when the phone confirms the pause, and follows the phone', async () => {
    const bar = await openBar();
    controls.setBluetoothPhone(KITCHEN, { mode: 'silent', timeoutMs: 100 });
    await userEvent.click(await button(bar, /^Pause /));
    expect(await bar.findByText('The phone did not react in time.', undefined, WAIT)).toBeInTheDocument();
    await button(bar, /^Pause /);
    controls.setBluetoothPhone(KITCHEN, { mode: 'obey' });
    await userEvent.click(await button(bar, /^Pause /));
    await button(bar, /^Resume /);
    expect(bar.queryByText('The phone did not react in time.')).not.toBeInTheDocument();
    controls.setBluetoothPlayback(KITCHEN, 'playing');
    await button(bar, /^Pause /);
  });

  // Verifies: FR-AUDIO-023, FR-AUDIO-017 (a stale Next is not sent for another song)
  it('sends no second Next when the phone changed its song meanwhile', async () => {
    const bar = await openBar();
    let calls = 0;
    server.use(
      http.post('*/playback/sessions/:sessionId/next', () => {
        calls += 1;
        controls.setBluetoothTrack(KITCHEN, { title: 'Paper Moons' });
        return HttpResponse.json(
          { error: { code: 'stale_incarnation', message: 'stale', details: { currentIncarnation: 99 } } },
          { status: 409 },
        );
      }),
    );
    await userEvent.click(await button(bar, /^Next /));
    await bar.findByText('Paper Moons', undefined, WAIT);
    await waitFor(async () => expect(await button(bar, /^Next /)).not.toHaveAttribute('aria-disabled'), WAIT);
    expect(calls).toBe(1);
    // The new song says enough.
    expect(bar.queryByRole('alert')).not.toBeInTheDocument();
  });

  // Verifies: FR-AUDIO-023 (a phone that reacts late is still followed)
  it('takes the error back when the phone skips after all', async () => {
    const bar = await openBar();
    controls.setBluetoothPhone(KITCHEN, { mode: 'silent', timeoutMs: 100 });
    await userEvent.click(await button(bar, /^Next /));
    await bar.findByText('The phone did not react in time.', undefined, WAIT);
    controls.setBluetoothTrack(KITCHEN, { title: 'Paper Moons' });
    await bar.findByText('Paper Moons', undefined, WAIT);
    expect(bar.queryByText('The phone did not react in time.')).not.toBeInTheDocument();
  });
});
