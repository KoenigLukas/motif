import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useCallback, useEffect, useState } from 'react';
import { TestRouter } from '../../test/router';
import { describe, expect, it } from 'vitest';
import { callApi, type components } from '../../api';
import { SessionProvider, useSession } from '../../session';
import { ToastProvider } from '../../components';
import { MOCK_IDS } from '../../mock/scenarios';
import { SpeakerSessionVolume } from './SpeakerSessionVolume';
import { dragSlider } from '../../test/dragSlider';
import { mockServerLifecycle } from '../../test/mockApp';

type Speaker = components['schemas']['Speaker'];

const { store, controls } = mockServerLifecycle('playback');

const KITCHEN = MOCK_IDS.kitchenSpeaker;
const RIGHT = MOCK_IDS.livingRoomRightSpeaker;

/** Reads the speaker as the speaker page does and renders the slot with a re-read callback. */
function Harness({ speakerId }: { readonly speakerId: string }) {
  const { api, me } = useSession();
  const [speaker, setSpeaker] = useState<Speaker | null>(null);
  const read = useCallback(async () => {
    if (!api) {
      return;
    }
    const result = await callApi(() =>
      api.client.GET('/speakers/{speakerId}', { params: { path: { speakerId } } }),
    );
    setSpeaker(result.ok ? result.data : null);
  }, [api, speakerId]);
  useEffect(() => {
    if (me) {
      void Promise.resolve().then(read);
    }
  }, [me, read]);
  if (!speaker) return <p>Not loaded</p>;
  return (
    <>
      <button type="button" onClick={() => void read()}>Read again</button>
      <SpeakerSessionVolume speaker={speaker} onRefresh={() => void read()} />
    </>
  );
}

function renderSpeaker(speakerId: string) {
  store.reset('playback');
  return render(
    <TestRouter initialEntries={[`/speakers/${speakerId}`]}>
      <ToastProvider renderRegion={false}>
        <SessionProvider readinessPollMs={30}>
          <Harness speakerId={speakerId} />
        </SessionProvider>
      </ToastProvider>
    </TestRouter>,
  );
}

describe('C5.7 session volume on the speaker page', { timeout: 20_000 }, () => {
  // Verifies: FR-AUDIO-009 (A listener adjusts one speaker in a room session), FR-AUDIO-010 (Per-speaker adjustment uses the current master)
  it('PB-20, CV-9 shows level, Volume, the saved volume line and Open playback, and sends the level', async () => {
    renderSpeaker(KITCHEN);
    expect(await screen.findByRole('heading', { level: 2, name: 'Volume in this playback' })).toBeInTheDocument();
    const slider = screen.getByRole('slider', { name: /^Session volume of / });
    expect(slider).toHaveAttribute('aria-valuetext', '80%');
    expect(screen.getByText('Volume 44')).toBeInTheDocument();
    expect(screen.getByText(/^Applies to this playback only\. The saved volume stays at \d+\.$/)).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Open playback' })).toHaveAttribute(
      'href',
      `/playback/${MOCK_IDS.kitchenSession}`,
    );
    expect(screen.queryByRole('slider', { name: 'Master volume' })).not.toBeInTheDocument();

    const since = Date.now();
    const user = userEvent.setup();
    slider.focus();
    await user.keyboard('{PageDown}');
    await waitFor(() => expect(screen.getByText('Volume 39')).toBeInTheDocument());
    expect(slider).toHaveAttribute('aria-valuetext', '70%');
    const sends = controls
      .getRequestLog()
      .filter((entry) => entry.operationId === 'setSpeakerSessionVolume' && entry.at >= since);
    expect(sends).toHaveLength(1);
  });

  // Verifies: FR-PLAY-007 (Hidden origin), FR-AUDIO-010 (Member Use does not authorize the session master)
  it('PB-20 shows a busy speaker the level only, with no link and no session detail', async () => {
    renderSpeaker(RIGHT);
    expect(await screen.findByText('This speaker is in use by another session.')).toBeInTheDocument();
    expect(screen.getByRole('slider', { name: /^Session volume of / })).toHaveAttribute('aria-valuetext', '55%');
    expect(screen.getByText('Volume 33')).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Open playback' })).not.toBeInTheDocument();
  });

  // PB-20 offline: soft-disabled with a visible reason; no requirement scenario
  it('PB-20 disables the level of an offline speaker with its reason', async () => {
    renderSpeaker(KITCHEN);
    await screen.findByRole('slider', { name: /^Session volume of / });
    controls.setSpeakerOnline(KITCHEN, false);
    // No live stream in this harness: the re-read comes from a refused send's refresh or a remount.
    cleanup();
    render(
      <TestRouter>
        <ToastProvider renderRegion={false}>
          <SessionProvider readinessPollMs={30}>
            <Harness speakerId={KITCHEN} />
          </SessionProvider>
        </ToastProvider>
      </TestRouter>,
    );
    const slider = await screen.findByRole('slider', { name: /Session volume of / });
    expect(slider).toHaveAttribute('aria-disabled', 'true');
    expect(screen.getByText("Kitchen is offline. Its level can't be changed right now.")).toBeInTheDocument();
  });

  // Verifies: FR-PLAY-010, FR-APP-006
  it('CV-2 forgets a level that was only dragged to when the speaker goes offline', async () => {
    renderSpeaker(KITCHEN);
    const slider = await screen.findByRole('slider', { name: /^Session volume of / });
    const since = Date.now();
    // A plain click: a pointer of its own would let go of the slider.
    const readAgain = () => fireEvent.click(screen.getByRole('button', { name: 'Read again' }));
    const release = dragSlider(slider, 35);
    controls.setSpeakerOnline(KITCHEN, false);
    readAgain();
    await waitFor(() => expect(slider).toHaveAttribute('aria-disabled', 'true'));
    release();
    controls.setSpeakerOnline(KITCHEN, true);
    readAgain();
    await waitFor(() => expect(slider).not.toHaveAttribute('aria-disabled'));
    expect(slider).toHaveAttribute('aria-valuetext', '80%');
    expect(
      controls.getRequestLog().filter((entry) => entry.operationId === 'setSpeakerSessionVolume' && entry.at >= since),
    ).toHaveLength(0);
  });

  // PB-20: the section is not drawn for an idle speaker
  it('draws nothing while the speaker has no session volume', async () => {
    renderSpeaker(KITCHEN);
    await screen.findByRole('slider', { name: /^Session volume of / });
    controls.endPlaybackSession(MOCK_IDS.kitchenSession);
    cleanup();
    render(
      <TestRouter>
        <ToastProvider renderRegion={false}>
          <SessionProvider readinessPollMs={30}>
            <Harness speakerId={KITCHEN} />
          </SessionProvider>
        </ToastProvider>
      </TestRouter>,
    );
    await waitFor(() => expect(screen.queryByText('Not loaded')).not.toBeInTheDocument());
    expect(screen.queryByRole('heading', { name: 'Volume in this playback' })).not.toBeInTheDocument();
  });
});
