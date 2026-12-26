import { useCallback, useEffect, useRef, useState } from 'react';
import { useIntl, type IntlShape } from 'react-intl';
import { callApi, type PlaybackSession } from '../../api';
import { useSession } from '../../session/SessionContext';
import { Alert, Link } from '../../components';
import { catalogueMessage } from '../../errors';
import { useLateNotice } from '../shared/useLateNotice';
import { StopKey } from './StopKey';

/** PB-15: after this long of `stopping` seen by this tab, Stop reads "Stop again" (stop-playback ST-6). */
export const STOP_AGAIN_AFTER_MS = 10_000;

export function stopUnconfirmedText(intl: IntlShape, names: readonly string[]): string {
  return intl.formatMessage(
    { id: 'shell.stop.unconfirmed' },
    { names: intl.formatList(names, { type: 'conjunction' }), count: names.length },
  );
}

/** The one line that says an outcome, for an alert, a notice or a toast. */
export function stopOutcomeText(intl: IntlShape, outcome: StopOutcome): string {
  switch (outcome.kind) {
    case 'ended':
      return intl.formatMessage({ id: 'shell.stop.ended' });
    case 'forbidden':
      return catalogueMessage(intl, 'forbidden');
    case 'no_answer':
      return intl.formatMessage({ id: 'shell.stop.noAnswer' });
    case 'refused':
      return intl.formatMessage(
        { id: 'shell.stop.refused' },
        { names: intl.formatList(outcome.names, { type: 'conjunction' }), count: outcome.names.length },
      );
  }
}

export type StopOutcome =
  | { readonly kind: 'refused'; readonly names: readonly string[] }
  | { readonly kind: 'no_answer' }
  /** E2 (404) while the session is still listed: Stop is removed. */
  | { readonly kind: 'ended' }
  /** E3 (403) while the session is still listed: Stop is removed. */
  | { readonly kind: 'forbidden' };

/** True for the outcomes that remove Stop (E2, E3). */
export function removesStop(outcome: StopOutcome | null): boolean {
  return outcome?.kind === 'ended' || outcome?.kind === 'forbidden';
}

/** What a Stop needs of a session: the ID, and the members to name speakers in the result. A row or header only knows the ID. */
export interface StopSubject {
  readonly id: string;
  readonly members: PlaybackSession['members'];
}

export interface SessionStopState {
  readonly isPending: boolean;
  readonly outcome: StopOutcome | null;
  readonly stop: () => void;
}

/**
 * Stop from the bar or a card (playback-sessions PB-5; stop-playback ST-2 to ST-6): no
 * confirmation, no body. The result shows by the answer: a success toast, a persistent warning
 * toast, or an `outcome` for the inline alert (a toast once the row or card is gone from the page).
 * Nothing is claimed before the server answered.
 */
export function useSessionStop(session: StopSubject, originLabel?: string | null): SessionStopState {
  const intl = useIntl();
  const { api, shellReads, refreshMe } = useSession();
  const late = useLateNotice();
  const [isPending, setIsPending] = useState(false);
  const [outcome, setOutcome] = useState<StopOutcome | null>(null);
  const pendingRef = useRef(false);
  const latest = useRef(session);
  const labelRef = useRef(originLabel);
  useEffect(() => {
    latest.current = session;
    labelRef.current = originLabel;
  });

  const stop = useCallback(() => {
    if (api === null || pendingRef.current) {
      return;
    }
    pendingRef.current = true;
    setIsPending(true);
    setOutcome(null);
    const current = latest.current;
    // PB-3: no member names in place of the origin name; without a name the toast names none.
    const target = labelRef.current ?? null;
    const stoppedTitle = intl.formatMessage(
      { id: 'shell.stop.stopped' },
      { hasTarget: String(target !== null), target: target ?? '' },
    );
    void (async () => {
      const result = await callApi(() =>
        api.client.POST('/playback/sessions/{sessionId}/stop', {
          params: { path: { sessionId: current.id } },
        }),
      );
      pendingRef.current = false;
      setIsPending(false);
      let answer: StopOutcome | null = null;
      if (result.ok) {
        const labelsOf = (wanted: 'refused' | 'unconfirmed'): string[] => {
          const ids = result.data.members
            .filter((member) => member.result === wanted)
            .map((member) => member.speakerId);
          const known = ids.flatMap((id) => {
            const name = current.members.find((member) => member.speaker.id === id)?.speaker.name;
            return name ? [name] : [];
          });
          const unknown = ids.length - known.length;
          // Unknown speakers are counted, not repeated: "2 other speakers".
          return unknown > 0
            ? [...known, intl.formatMessage({ id: 'shell.stop.otherSpeakers' }, { count: unknown })]
            : known;
        };
        const refused = labelsOf('refused');
        const unconfirmed = labelsOf('unconfirmed');
        if (refused.length > 0) {
          answer = { kind: 'refused', names: refused };
          setOutcome(answer);
        } else if (unconfirmed.length > 0) {
          late.tell({ variant: 'warning', persistent: true, title: stopUnconfirmedText(intl, unconfirmed) });
        } else {
          late.tell({ variant: 'success', title: stoppedTitle });
        }
      }
      const denied =
        !result.ok &&
        result.error.kind !== 'network' &&
        (result.error.status === 403 || result.error.status === 404)
          ? result.error.status
          : null;
      if (denied !== null) {
        // E2, E3: the right is gone or the session no longer exists; re-read who I am first.
        await refreshMe();
      }
      // 409 needs no message of its own: the re-read updates the session.
      let reread = await shellReads.sessions();
      for (let again = 0; reread === true && again < 2; again += 1) {
        // A newer read took over (`true`): it says nothing about this session, so read again.
        reread = await shellReads.sessions();
      }
      // Only a list without the session proves that it is gone, never a failed read.
      const gone =
        typeof reread !== 'boolean' && reread.ok && !reread.data.items.some((item) => item.id === current.id);
      if (denied !== null) {
        // E2 (404) and E3 (403): the text stays in the card or bar while the session is listed
        // (Stop removed); a session the re-read dropped takes its bar or card along, so a toast says it.
        const title =
          denied === 404 ? intl.formatMessage({ id: 'shell.stop.ended' }) : catalogueMessage(intl, 'forbidden');
        if (gone) {
          late.tell({ variant: denied === 404 ? 'info' : 'danger', title });
        } else {
          answer = { kind: denied === 404 ? 'ended' : 'forbidden' };
          setOutcome(answer);
        }
      } else if (!result.ok && (result.error.kind === 'network' || result.error.status >= 500)) {
        // E7: the answer never came; do not claim it stopped, unless the re-read shows it gone.
        if (gone) {
          late.tell({ variant: 'success', title: stoppedTitle });
        } else {
          answer = { kind: 'no_answer' };
          setOutcome(answer);
        }
      }
      // The row or card was left meanwhile. Without any read (`true`) the user has signed out.
      if (answer !== null && !gone && !late.isHere() && typeof reread !== 'boolean') {
        const text = stopOutcomeText(intl, answer);
        late.tell({ variant: 'danger', title: target ?? text, body: target === null ? undefined : text });
      }
    })();
  }, [late, api, intl, refreshMe, shellReads]);

  return { isPending, outcome, stop };
}

/** True once this tab has seen `stopping` for STOP_AGAIN_AFTER_MS (PB-15). */
export function useStoppingElapsed(isStopping: boolean): boolean {
  const [elapsed, setElapsed] = useState(false);
  useEffect(() => {
    if (!isStopping) {
      return undefined;
    }
    const timer = window.setTimeout(() => setElapsed(true), STOP_AGAIN_AFTER_MS);
    return () => {
      window.clearTimeout(timer);
      setElapsed(false);
    };
  }, [isStopping]);
  return isStopping && elapsed;
}

export interface StopButtonProps {
  readonly session: PlaybackSession;
  readonly state: SessionStopState;
  /** The origin's name for the accessible name; null while the origin read is pending (PB-3). */
  readonly originLabel?: string | null;
  readonly hasWord?: boolean;
  readonly className?: string;
}

/**
 * The Stop control of the bar and of a card (`StopKey`); accessible name "Stop playback on
 * <name>" ("Stop playback" until the name is known). Removed after E2 or E3 while the session stays listed.
 */
export function StopButton({ session, state, originLabel, hasWord, className }: StopButtonProps) {
  const isStopping = session.lifecycle === 'stopping';
  const elapsed = useStoppingElapsed(isStopping);
  if (removesStop(state.outcome)) {
    return null;
  }
  const waiting = state.isPending || (isStopping && !elapsed);
  const kind = waiting ? 'stopping' : isStopping && elapsed ? 'again' : 'stop';
  return <StopKey kind={kind} originName={originLabel} hasWord={hasWord} onPress={state.stop} className={className} />;
}

export interface StopOutcomeAlertProps {
  readonly session: Pick<PlaybackSession, 'id'>;
  readonly state: SessionStopState;
  readonly className?: string;
  /** False where an "Open playback" link already sits next to the control (rows and headers). */
  readonly showOpenLink?: boolean;
}

/** What Stop has to say inside the bar or card (PB-5); once that is gone, `useSessionStop` tells it as a toast. */
export function StopOutcomeAlert({
  session,
  state,
  className,
  showOpenLink = true,
}: StopOutcomeAlertProps) {
  const intl = useIntl();
  const { outcome } = state;
  if (outcome === null) {
    return null;
  }
  const title = stopOutcomeText(intl, outcome);
  if (removesStop(outcome)) {
    return (
      <div className={className}>
        <Alert variant={outcome.kind === 'ended' ? 'info' : 'danger'} title={title} />
      </div>
    );
  }
  if (outcome.kind === 'no_answer') {
    return (
      <div className={className}>
        <Alert
          variant="danger"
          title={title}
          action={{ label: intl.formatMessage({ id: 'shell.stop.label.again' }), onPress: state.stop }}
        />
      </div>
    );
  }
  return (
    <div className={className}>
      <Alert
        variant="danger"
        title={title}
        body={intl.formatMessage({ id: 'shell.stop.refusedBody' })}
        action={{
          label: intl.formatMessage({ id: state.isPending ? 'shell.stop.label.stopping' : 'shell.stop.tryAgain' }),
          onPress: state.stop,
        }}
      />
      {showOpenLink ? (
        <Link variant="button" href={`/playback/${session.id}`}>
          {intl.formatMessage({ id: 'shell.playbackBar.openPlayback' })}
        </Link>
      ) : null}
    </div>
  );
}
