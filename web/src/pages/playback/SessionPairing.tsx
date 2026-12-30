import { useServerNow } from '../../hooks/useTimers';
import { useState, type ReactNode } from 'react';
import { useIntl } from 'react-intl';
import { callApi } from '../../api';
import { useSession } from '../../session/SessionContext';
import { Message, PairingComparison, type PairingComparisonState } from '../../components';
import { apiErrorTexts } from '../../errors';
import { useLateNotice } from '../shared/useLateNotice';
import { formatRemaining } from './sessionText';
import type { SessionSlotContext } from './PlaybackSessionSlots';

interface PairingNotice {
  readonly attemptId: string;
  readonly variant: 'danger' | 'warning' | 'info';
  readonly title: string;
  readonly body?: string;
}

/**
 * The Bluetooth pairing card (FR-AUDIO-002, ADR 0077, D-194; start-playback SP-17 to SP-19, E15 to E17).
 * The one module behind the session view's `pairing` slot: it reads `bluetoothPairing` (with its `status`)
 * from the session and calls `answerBluetoothPairing`.
 */
export function SessionPairing({ context }: { readonly context: SessionSlotContext }) {
  const intl = useIntl();
  const { api, refreshMe } = useSession();
  const { session, isStarter } = context;
  const pairing = session.bluetoothPairing ?? null;

  const [pending, setPending] = useState<'accept' | 'refuse' | null>(null);
  // `409 pairing_attempt_expired`: this attempt is over; its card shows the "tap the speaker again" text.
  const [over, setOver] = useState<string | null>(null);
  const [stale, setStale] = useState<string | null>(null);
  // E15 `forbidden`: the card of this attempt is removed; only the alert stays.
  const [removedAttemptId, setRemovedAttemptId] = useState<string | null>(null);
  const [notice, setNotice] = useState<PairingNotice | null>(null);
  const late = useLateNotice();
  /** Shows a failure in the card or, once the user has turned to another playback, as a toast. */
  const say = (next: PairingNotice, showInPlace: () => void = () => setNotice(next)) => {
    const { variant, title, body } = next;
    late.report(session, { variant, title, ...(body ? { body } : {}) }, showInPlace);
  };

  async function reread(): Promise<boolean> {
    if (!api) {
      return false;
    }
    const result = await callApi(() =>
      api.client.GET('/playback/sessions/{sessionId}', { params: { path: { sessionId: session.id } } }),
    );
    if (result.ok) {
      context.setSession(result.data);
      return true;
    }
    if (result.error.code === 'not_found') {
      context.markGone(); // E3 override
    }
    return false;
  }

  async function answer(attemptId: string, accept: boolean) {
    if (!api || pending) {
      return;
    }
    setPending(accept ? 'accept' : 'refuse');
    setStale(null);
    setNotice(null);
    const result = await callApi(() =>
      api.client.POST('/playback/sessions/{sessionId}/bluetooth-pairing/{attemptId}', {
        params: { path: { sessionId: session.id, attemptId } },
        body: { incarnation: session.incarnation, accept },
      }),
    );
    setPending(null);
    if (result.ok) {
      // The returned session carries the attempt with its new `status` (accepted or failed).
      context.setSession(result.data);
      return;
    }
    const error = result.error;
    if (error.code === 'pairing_attempt_expired') {
      // E17: the attempt is over (expired, replaced or answered); a newer one may already be in the re-read.
      setOver(attemptId);
      await reread();
      // In its place the card itself says it.
      say({ attemptId, variant: 'info', title: intl.formatMessage({ id: 'playback.pairing.requestEnded' }) }, () => undefined);
    } else if (error.code === 'stale_incarnation') {
      // E16: re-read; the same attempt still present is answered again by the user, never resent.
      if (await reread()) {
        say({ attemptId, variant: 'warning', title: intl.formatMessage({ id: 'playback.pairing.stale' }) }, () => setStale(attemptId));
      }
    } else if (error.code === 'session_not_active') {
      // E16: 5.3 text with its action; the re-read below is the reload.
      say({
        attemptId,
        variant: 'danger',
        title: intl.formatMessage({ id: 'playback.ended.ended' }),
        body: intl.formatMessage({ id: 'playback.pairing.reload' }),
      });
      await reread();
    } else if (error.code === 'not_found') {
      // E15: the attempt is unknown or ended; if the session itself is gone the view says so.
      if (await reread()) {
        say({ attemptId, variant: 'info', title: intl.formatMessage({ id: 'playback.pairing.requestEnded' }) });
      }
    } else if (error.code === 'forbidden') {
      // E15: the card is removed; who I am and the session are read again.
      setRemovedAttemptId(attemptId);
      say({
        attemptId,
        variant: 'danger',
        title: intl.formatMessage({ id: 'playback.pairing.starterOnly' }),
      });
      await refreshMe();
      context.refresh();
    } else {
      say({
        attemptId,
        variant: 'danger',
        title: apiErrorTexts(intl, error).message,
      });
    }
  }

  const shownNotice = notice && (!pairing || pairing.attemptId === notice.attemptId) ? notice : null;
  const noticeAlert = shownNotice ? (
    <Message
      variant={shownNotice.variant}
      title={shownNotice.title}
      body={shownNotice.body}
      onDismiss={() => setNotice(null)}
    />
  ) : null;

  // No card for others (SP-17); an E15 alert of this tab stays after the re-read says so.
  if (!isStarter) {
    return noticeAlert;
  }

  if (pairing === null) {
    // The attempt the answer found over is gone from the re-read too: its card keeps saying what to do.
    return (
      <>
        {noticeAlert}
        {over ? <PairingComparison code="" state="invalid" onAnswer={() => undefined} /> : null}
      </>
    );
  }

  if (pairing.attemptId === removedAttemptId) {
    return noticeAlert;
  }

  return (
    <>
      {noticeAlert}
      <Countdown key={pairing.attemptId} expiresAt={pairing.expiresAt}>
        {(left) => (
          <PairingComparison
            code={pairing.comparisonCode}
            state={cardState(pairing.status, left, over === pairing.attemptId, pending !== null)}
            pendingAnswer={pending ?? undefined}
            validFor={left <= 0 ? undefined : formatRemaining(intl, left)}
            staleNotice={
              stale === pairing.attemptId
                ? intl.formatMessage({ id: 'playback.pairing.stale' })
                : undefined
            }
            onAnswer={(accept) => void answer(pairing.attemptId, accept)}
          />
        )}
      </Countdown>
    </>
  );
}

/** The card's state from the attempt's `status` (D-194), the clock and what this tab learned from an answer. */
function cardState(
  status: 'awaiting_answer' | 'accepted' | 'failed',
  leftMs: number,
  over: boolean,
  answering: boolean,
): PairingComparisonState {
  if (over) {
    return 'invalid';
  }
  if (leftMs <= 0) {
    return 'expired';
  }
  if (status === 'accepted') {
    return 'accepted';
  }
  if (status === 'failed') {
    return 'failed';
  }
  return answering ? 'answering' : 'shown';
}

/**
 * The countdown to `expiresAt`, owned here because the server sends nothing when it passes (SP-19).
 * Keyed by attempt, so each attempt starts from a fresh clock reading.
 */
function Countdown({
  expiresAt,
  children,
}: {
  readonly expiresAt: string;
  readonly children: (leftMs: number) => ReactNode;
}) {
  const end = new Date(expiresAt).getTime();
  const now = useServerNow(1000, (now) => end > now);
  return <>{children(end - now)}</>;
}
