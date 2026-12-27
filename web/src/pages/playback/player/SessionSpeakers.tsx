import { useLayoutEffect, useRef, useState, type ReactNode } from 'react';
import { useIntl } from 'react-intl';
import type { MemberStopResult, SessionMember } from '../../../api';
import { ConfirmDialog, ErrorAlert, Message, SkeletonList, useToast } from '../../../components';
import { OfflineIcon } from '../../../icons';
import { joinNames } from '../../shared/format';
import { originNameOf } from '../originNames';
import type { SessionSlotContext } from '../PlaybackSessionSlots';
import { memberCountLine, skippedLines } from '../sessionText';
import { SessionPlaceRow } from './SessionPlaceRow';
import { usePlaybackPlaces, type TakeoverQuestion } from './usePlaybackPlaces';
import vhStyles from '../../../components/visuallyHidden.module.css';
import styles from './SessionSpeakers.module.css';

/** Where the focus last was in the list: a row's key, the focused element and the row's place. */
interface Focused {
  readonly key: string;
  readonly element: Element;
  readonly index: number;
}

/** A change of the rows can remove the focused button or row: the focus stays on the row, else its neighbour. */
function useRowFocus() {
  const list = useRef<HTMLUListElement>(null);
  const last = useRef<Focused | null>(null);
  useLayoutEffect(() => {
    const focused = last.current;
    if (!focused || focused.element.isConnected) return;
    last.current = null;
    if (document.activeElement && document.activeElement !== document.body) return;
    const rows = [...(list.current?.children ?? [])] as HTMLElement[];
    const same = rows.find((row) => row.dataset.place === focused.key);
    const next = same ?? rows[Math.min(focused.index, rows.length - 1)];
    (same ?? next?.querySelector<HTMLElement>('button, a[href]') ?? next)?.focus();
  });
  const onFocus = ({ target }: { readonly target: Element }) => {
    const row = target.closest<HTMLElement>('li[data-place]');
    if (!row) return;
    const index = [...(list.current?.children ?? [])].indexOf(row);
    last.current = { key: row.dataset.place!, element: target, index };
  };
  return { list, onFocus };
}

/** What adding the place does to the other playbacks, as the question says it. */
function TakeoverText({ question }: { readonly question: TakeoverQuestion }) {
  const intl = useIntl();
  if (question.playbacks.length === 0) {
    return <p>{intl.formatMessage({ id: 'playback.places.askUnknown' }, { name: question.row.name })}</p>;
  }
  return question.playbacks.map((taken) => {
    const playback = originNameOf(intl, taken.session);
    return (
      <p key={taken.session.id}>
        {taken.outcome === 'ends'
          ? intl.formatMessage({ id: 'playback.places.askEnds' }, { playback })
          : intl.formatMessage({ id: 'playback.places.askPlaysOn' }, { playback, places: joinNames(intl, taken.places) })}
      </p>
    );
  });
}

/**
 * The places of a playback (PB-10, PB-12): every room, speaker group and speaker the user may use, each
 * with a button that adds it or takes it out (FR-PLAY-013). A room with several speakers is closed at first and
 * opens to them; what is wrong with a hidden one stands at its room. A speaker that is in has its level. A speaker
 * that does what the playback does only says so to a screen reader; any other state is drawn.
 */
export function SessionSpeakers({
  context,
  reread,
  skippedNames,
  unconfirmedIds,
  levelOf,
  children,
}: {
  readonly context: SessionSlotContext;
  /** Reads the playback again, after a change of its places. */
  readonly reread: () => Promise<unknown>;
  readonly skippedNames: ReadonlyMap<string, string>;
  /** Speakers that did not confirm the last control (file controls E1). */
  readonly unconfirmedIds: readonly string[];
  readonly levelOf: (member: SessionMember) => ReactNode;
  /** The quiet line at the end. */
  readonly children: ReactNode;
}) {
  const intl = useIntl();
  const { addToast } = useToast();
  const { session } = context;
  const { lifecycle, sourceStatus } = session;
  const places = usePlaybackPlaces({
    session,
    onChanged: reread,
    onSessionGone: context.markGone,
    onHandedOver: () => {
      const name = originNameOf(intl, session);
      addToast({ variant: 'info', title: intl.formatMessage({ id: 'playback.places.handedOver' }, { name }) });
      context.markGone();
    },
    onUnreleased: (members: readonly MemberStopResult[]) => {
      const names = members.map(
        ({ speakerId }) =>
          session.members.find(({ speaker }) => speaker.id === speakerId)?.speaker.name ??
          intl.formatMessage({ id: 'playback.file.aSpeaker' }),
      );
      addToast({
        variant: 'warning',
        title: intl.formatMessage({ id: 'shell.stop.unconfirmed' }, { names: joinNames(intl, names), count: names.length }),
      });
    },
  });
  const { rows, errors, pending, question } = places;
  const [openRooms, setOpenRooms] = useState<ReadonlySet<string>>(new Set());
  const [explained, setExplained] = useState<string | null>(null);
  const { list, onFocus } = useRowFocus();
  // ADR 0119: without a connected phone nothing sounds, so a reserved speaker is "Ready", not "Playing".
  const does =
    lifecycle !== 'active' || sourceStatus === 'connected' || sourceStatus === 'source_error'
      ? 'playing'
      : sourceStatus === 'paused'
        ? 'paused'
        : 'ready';
  const heading = intl.formatMessage({ id: 'playback.session.members' });
  const firstAlso = rows.find(({ section }) => section === 'also')?.key;
  const isClosed = (key: string | null) => key !== null && !openRooms.has(key);
  const setOpen = (key: string, isOpen: boolean) =>
    setOpenRooms((open) => new Set(isOpen ? [...open, key] : [...open].filter((other) => other !== key)));
  const orphans = [...errors].filter(([key]) => !rows.some((row) => row.key === key));
  return (
    <section className={styles.section} aria-label={heading} data-region="speakers">
      <h2 className={styles.heading}>{heading}</h2>
      <p className={vhStyles.visuallyHidden}>{memberCountLine(intl, session.members, does)}</p>
      {places.status === 'loading' ? (
        <SkeletonList
          statusText={intl.formatMessage({ id: 'playback.places.loading' })}
          slowMessage={intl.formatMessage({ id: 'playback.places.slow' })}
          rows={3}
          onRetry={places.retry}
        />
      ) : null}
      {places.error ? <ErrorAlert error={places.error} onRetry={places.retry} fills /> : null}
      {orphans.map(([key, error]) => (
        <Message
          key={key}
          variant="danger"
          title={error.kind === 'inUse' ? intl.formatMessage({ id: 'playback.places.inUse' }) : error.texts.message}
          body={(error.kind === 'failed' ? error.texts.recovery : null) ?? undefined}
        />
      ))}
      {places.status === 'ready' ? (
        <ul ref={list} className={styles.list} aria-label={heading} onFocus={onFocus}>
          {rows
            .filter(({ room }) => !isClosed(room))
            .map((row) => {
              const closed = row.opens && isClosed(row.key) ? rows.filter(({ room }) => room === row.key) : null;
              const told = [row, ...(closed ?? [])];
              return (
                <SessionPlaceRow
                  key={row.key}
                  row={row}
                  caption={row.key === firstAlso ? intl.formatMessage({ id: 'playback.places.also' }) : null}
                  does={does}
                  level={row.member ? levelOf(row.member) : null}
                  isUnconfirmed={told.some(({ member }) => member !== null && unconfirmedIds.includes(member.speaker.id))}
                  isPending={pending === row.key}
                  isWaiting={pending !== null && pending !== row.key}
                  errors={told.flatMap(({ key }) => errors.get(key) ?? [])}
                  isExplained={explained === row.key && row.blocked !== null}
                  closed={closed}
                  onOpenChange={(isOpen) => setOpen(row.key, isOpen)}
                  onPress={(reason) => {
                    setExplained(reason ? row.key : null);
                    if (reason) context.announce(reason);
                    else places.toggle(row);
                  }}
                />
              );
            })}
        </ul>
      ) : null}
      {skippedLines(intl, session.skippedSpeakerIds, skippedNames).map((line) => (
        <p key={line} className={styles.skipped}>
          <OfflineIcon size="sm" aria-hidden="true" />
          <span>{line}</span>
        </p>
      ))}
      {children}
      {question ? (
        <ConfirmDialog
          isOpen
          title={intl.formatMessage({ id: 'playback.places.askTitle' }, { name: question.row.name })}
          description={<TakeoverText question={question} />}
          confirmLabel={intl.formatMessage({ id: 'playback.places.add' }, { kind: question.row.kind, name: question.row.name })}
          confirmVariant={question.playbacks.some(({ outcome }) => outcome === 'ends') ? 'destructive' : 'primary'}
          onConfirm={places.confirm}
          onCancel={places.cancel}
        />
      ) : null}
    </section>
  );
}
