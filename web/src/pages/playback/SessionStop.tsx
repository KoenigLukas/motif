import { mainHeading, scheduleFocus, useFocusHelpers } from '../../hooks/useFocusHelpers';
import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { useIntl, type IntlShape } from 'react-intl';
import { callApi, type PlaybackSession, type SessionMember, type StopResult } from '../../api';
import { useSession } from '../../session/SessionContext';
import { createPortal } from 'react-dom';
import { Alert, Button, StopResultPanel, type StopResultMember } from '../../components';
import { apiErrorTexts } from '../../errors';
import { StopIcon } from '../../icons';
import { StopKey } from './StopKey';
import {
  removesStop,
  StopOutcomeAlert,
  stopOutcomeText,
  stopUnconfirmedText,
  useSessionStop,
  useStoppingElapsed,
} from './PlaybackBarStop';
import { useLateNotice } from '../shared/useLateNotice';
import { originNameOf } from './originNames';
import type { SessionSlotContext, StopResultSlotContext } from './PlaybackSessionSlots';
import styles from './SessionStop.module.css';

/** The result of a Stop as the panel's lines, naming speakers from the members the screen holds. */
function resultMembers(
  intl: IntlShape,
  result: StopResult,
  members: readonly SessionMember[],
): StopResultMember[] {
  return result.members.map((member) => ({
    name: members.find((m) => m.speaker.id === member.speakerId)?.speaker.name ?? intl.formatMessage({ id: 'shell.stop.otherSpeakers' }, { count: 1 }),
    result: member.result,
  }));
}

const namesOf = (
  intl: IntlShape,
  result: StopResult,
  members: readonly SessionMember[],
  wanted: StopResultMember['result'],
): string[] => resultMembers(intl, result, members).flatMap((member) => (member.result === wanted ? [member.name] : []));

type StopNotice =
  | { readonly kind: 'refused'; readonly result: StopResult }
  | { readonly kind: 'no_answer'; readonly detail: string | null }
  | { readonly kind: 'error'; readonly message: string };

/**
 * The Stop at the end of the volume row of the session view (stop-playback ST-1 to ST-6, E1 to E3, E7; playback-sessions
 * PB-14, PB-15). No confirmation. A `200` turns the view to its ended state with the result
 * (confirmed, unconfirmed); a refusal keeps the session, so the panel stays here with Try stop
 * again. Nothing is claimed before the server answered.
 */
export function SessionStop({
  context,
  noticeHost,
}: {
  readonly context: SessionSlotContext;
  /** Where what Stop has to say is drawn; null until it is mounted. */
  readonly noticeHost: HTMLElement | null;
}) {
  const intl = useIntl();
  const { focusMainHeading } = useFocusHelpers();
  const { api, refreshMe } = useSession();
  const { session, originName } = context;
  const [isPending, setIsPending] = useState(false);
  const [notice, setNotice] = useState<StopNotice | null>(null);
  const late = useLateNotice();
  const pendingRef = useRef(false);
  const latest = useRef(context);
  useEffect(() => {
    latest.current = context;
  });

  const isStopping = session.lifecycle === 'stopping';
  const elapsed = useStoppingElapsed(isStopping);
  const waiting = isPending || (isStopping && !elapsed);
  // PB-3: `PlaybackSession.originName` (D-206), never a member name.
  const name = originName;

  /** What Stop has to say, here or, once the user has switched to another playback, as a toast. */
  const say = useCallback(
    (next: StopNotice) => {
      const { session: about } = latest.current;
      const { variant, title, body } =
        next.kind === 'refused'
          ? { variant: 'danger' as const, title: stopOutcomeText(intl, { kind: 'refused', names: namesOf(intl, next.result, about.members, 'refused') }), body: undefined }
          : next.kind === 'no_answer'
            ? { variant: 'warning' as const, title: stopOutcomeText(intl, { kind: 'no_answer' }), body: next.detail ?? undefined }
            : { variant: 'danger' as const, title: next.message, body: undefined };
      late.report(about, { variant, title, ...(body ? { body } : {}) }, () => setNotice(next));
    },
    [intl, late],
  );

  /**
   * E7 and E1: re-read before claiming anything. After E7 (no answer) a session found gone shows
   * "stopped" without per-speaker detail; after E1 (409) it was not this stop that ended it, so
   * the view ends with the wording of the read (PB-16, E18) and no result panel.
   */
  const reread = useCallback(
    async (sessionId: string, detail: string | null, from: 'e1' | 'e7') => {
      if (api === null) {
        return;
      }
      const read = await callApi(() =>
        api.client.GET('/playback/sessions/{sessionId}', { params: { path: { sessionId } } }),
      );
      const ctx = latest.current;
      if (read.ok && read.data.lifecycle !== 'ending') {
        ctx.setSession(read.data);
        if (detail !== null) say({ kind: 'no_answer', detail });
        return;
      }
      if (read.ok || (read.error.kind !== 'network' && read.error.status === 404)) {
        if (from === 'e1') {
          if (read.ok) {
            ctx.markEnded();
          } else {
            ctx.markGone();
          }
        } else {
          ctx.endAfterStop({ sessionId, members: [] });
        }
        return;
      }
      say({ kind: 'no_answer', detail });
    },
    [api, say],
  );

  const stop = useCallback(async () => {
    if (api === null || pendingRef.current) {
      return;
    }
    pendingRef.current = true;
    setIsPending(true);
    setNotice(null);
    const sessionId = latest.current.session.id;
    const result = await callApi(() =>
      api.client.POST('/playback/sessions/{sessionId}/stop', { params: { path: { sessionId } } }),
    );
    pendingRef.current = false;
    setIsPending(false);
    const ctx = latest.current;
    if (result.ok) {
      if (result.data.members.some((member) => member.result === 'refused')) {
        // ST-5: the session stays; the view re-reads and shows `stopping`.
        say({ kind: 'refused', result: result.data });
        ctx.markStopRefused();
        ctx.refresh();
      } else {
        ctx.endAfterStop(result.data);
        const unconfirmed = namesOf(intl, result.data, ctx.session.members, 'unconfirmed');
        if (unconfirmed.length > 0 && !late.isHere()) {
          // The result panel of the ended view is out of sight; the playback itself is over.
          late.tell({
            variant: 'warning',
            persistent: true,
            title: `${originNameOf(intl, ctx.session)}: ${stopUnconfirmedText(intl, unconfirmed)}`,
          });
        }
      }
      return;
    }
    const { error } = result;
    if (error.kind === 'network' || error.status >= 500) {
      await reread(sessionId, apiErrorTexts(intl, error).message, 'e7');
    } else if (error.status === 404) {
      // E2: ended, or Use is gone; who I am is read again first.
      await refreshMe();
      ctx.markGone();
    } else if (error.status === 403) {
      // E3: the right is gone; the session and who I am are read again.
      await refreshMe();
      ctx.refresh();
      say({ kind: 'error', message: apiErrorTexts(intl, error).message });
    } else {
      // E1 (409 session_not_active) and the rest: the re-read tells the real state.
      await reread(sessionId, null, 'e1');
    }
  }, [api, intl, late, say, reread, refreshMe]);

  const key = waiting ? 'stopping' : isStopping && elapsed ? 'again' : 'stop';
  return (
    <>
      <StopKey kind={key} originName={name} onPress={() => void stop()} />
      {notice && noticeHost ? createPortal(
        <div className={styles.notices} data-stop-notice={notice.kind}>
          {notice.kind === 'refused' ? (
            <StopResultPanel
              targetName={name ?? intl.formatMessage({ id: 'playback.stop.theSpeakers' })}
              members={resultMembers(intl, notice.result, session.members)}
              onRetry={() => void stop()}
              isRetrying={isPending}
              onDismiss={() => {
                setNotice(null);
                focusMainHeading();
              }}
            />
          ) : notice.kind === 'no_answer' ? (
            <Alert
              variant="warning"
              title={intl.formatMessage({ id: 'shell.stop.noAnswer' })}
              body={notice.detail ?? undefined}
            />
          ) : (
            <Alert variant="danger" title={notice.message} />
          )}
        </div>,
        noticeHost,
      ) : null}
    </>
  );
}

/** The result panel above the ended banner (ST-3, ST-4; PB-16), until dismissed. */
export function SessionStopResult({ result, originName, members, dismiss }: StopResultSlotContext) {
  const intl = useIntl();
  return (
    <StopResultPanel
      targetName={originName ?? intl.formatMessage({ id: 'playback.stop.theSpeakers' })}
      members={resultMembers(intl, result, members)}
      onDismiss={() => {
        dismiss();
        // D-6: the panel that held focus is gone after Dismiss (this slot unmounts); focus goes to the page heading (N6).
        scheduleFocus(mainHeading);
      }}
    />
  );
}

export interface OriginStopProps {
  /** The item the row or header is about; its name labels the control. */
  readonly targetName: string;
  readonly sessionId: string;
  /** A list row or a detail header (play-entry.html); Stop is quiet in both (ADR 0124). */
  readonly layout: 'row' | 'header';
  /** Rendered on a Pane: the Stop button uses the on-pane variant. */
  readonly onPane?: boolean;
  /** Rendered right after the Stop button and before its notices (the header's Open playback link). */
  readonly trailing?: ReactNode;
}

const NO_MEMBERS: PlaybackSession['members'] = [];

/**
 * Stop in place of Play on a row or header whose item is the session origin (start-playback SP-2;
 * stop-playback ST-1 to ST-5). A row shows the result as a toast, or an alert with Try stop again,
 * as in the bar; a detail header shows a refusal as the result panel at the top of the page (the
 * header action wraps, so the panel takes its own line). Stop is removed after E2 and E3.
 */
export function OriginStop({ targetName, sessionId, layout, onPane = false, trailing }: OriginStopProps) {
  const intl = useIntl();
  const subject = useMemo(() => ({ id: sessionId, members: NO_MEMBERS }), [sessionId]);
  const state = useSessionStop(subject, targetName);
  const { outcome } = state;
  const panel = layout === 'header' && outcome?.kind === 'refused';
  return (
    <>
      {removesStop(outcome) ? null : (
        <Button
          variant={onPane ? 'onPane' : 'secondary'}
          aria-label={intl.formatMessage({ id: 'shell.stop.name.stop' }, { hasOrigin: 'true', origin: targetName })}
          isPending={state.isPending}
          onPress={state.stop}
        >
          {state.isPending ? null : <StopIcon size="sm" />}
          {intl.formatMessage({ id: state.isPending ? 'shell.stop.label.stopping' : 'shell.stop.label.stop' })}
        </Button>
      )}
      {trailing}
      {panel ? (
        <div className={styles.notices}>
          <StopResultPanel
            targetName={targetName}
            members={outcome.names.map((name) => ({ name, result: 'refused' as const }))}
            onRetry={state.stop}
            isRetrying={state.isPending}
          />
        </div>
      ) : (
        <StopOutcomeAlert session={{ id: sessionId }} state={state} showOpenLink={false} />
      )}
    </>
  );
}

