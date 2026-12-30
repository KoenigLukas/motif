import { useId, useLayoutEffect, useRef } from 'react';
import { useIntl } from 'react-intl';
import { Heading } from 'react-aria-components';
import type { PlaybackSession } from '../../../api';
import { Button, DialogSurface, EntityIcon, Pane, sessionCoverUrl, SpotifyMark } from '../../../components';
import overlay from '../../../components/Overlay.module.css';
import { LoaderIcon, PlayIcon } from '../../../icons';
import { useOriginEntity, usePlaceLight } from '../../../theme';
import { sessionWave } from '../../playback/playbackPresentation';
import { PlaybackLevelMark } from '../../playback/player/PlaybackBarSong';
import { sessionTrack } from '../../playback/sessionText';
import { joinNames } from '../../shared/format';
import { SessionCover } from '../../shared/SessionCover';
import type { LibraryItem } from './libraryItem';
import type { Place } from './readPlaces';
import styles from './LibraryPlayDialog.module.css';

/** A playback that "Play now" ends, and everywhere it plays. */
export interface EndingPlayback {
  readonly session: PlaybackSession;
  readonly places: readonly string[];
}

export interface LibraryPlayQuestion {
  readonly kind: 'question';
  readonly item: LibraryItem;
  readonly place: Place;
  readonly ending: readonly EndingPlayback[];
  readonly canAppend: boolean;
}

export type LibraryPlayView =
  | LibraryPlayQuestion
  | {
      readonly kind: 'message';
      readonly title: string;
      readonly body?: string | undefined;
      readonly action?: { readonly label: string; readonly onPress: () => void } | undefined;
      /** The server is asked again and again until it answers. */
      readonly isWaiting?: boolean;
    };

export interface LibraryPlayDialogProps {
  readonly view: LibraryPlayView | null;
  /** The request that runs for what is shown. */
  readonly pending: 'play' | 'append' | null;
  /** The server asked to wait before another try. */
  readonly isActionPaused: boolean;
  readonly onPlayNow: (question: LibraryPlayQuestion) => void;
  readonly onAppend: (question: LibraryPlayQuestion) => void;
  readonly onClose: () => void;
}

/** The question on a place that plays (D-244), and the truth about a start that went wrong. */
export function LibraryPlayDialog({ view, pending, isActionPaused, onPlayNow, onAppend, onClose }: LibraryPlayDialogProps) {
  const intl = useIntl();
  const textId = useId();
  const heading = useRef<HTMLHeadingElement>(null);
  const shown = useRef<LibraryPlayView | null>(null);
  // Another text in the open dialog: the button that was pressed is gone, so the focus goes to the title.
  useLayoutEffect(() => {
    if (view !== null && shown.current !== null && shown.current !== view) heading.current?.focus();
    shown.current = view;
  }, [view]);
  if (view === null) return null;
  const isPending = pending !== null;
  const title =
    view.kind === 'question'
      ? intl.formatMessage({ id: 'libraryPlay.play' }, { name: view.item.name, place: view.place.name })
      : view.title;
  const ends = view.kind === 'question' ? [...new Set(view.ending.flatMap(({ places }) => places))] : [];
  return (
    <DialogSurface
      isOpen
      role="alertdialog"
      aria-describedby={textId}
      isDismissable={false}
      isKeyboardDismissDisabled={isPending}
      onOpenChange={(open) => {
        if (!open && !isPending) onClose();
      }}
    >
      <Heading ref={heading} tabIndex={-1} slot="title" level={2} className={overlay.title}>
        {title}
      </Heading>
      {view.kind === 'question' ? (
        <>
          {view.ending.map((ending) => (
            <Ending key={ending.session.id} ending={ending} />
          ))}
          <p id={textId} className={styles.text}>
            {intl.formatMessage({ id: 'libraryPlay.ask' }, { places: joinNames(intl, ends) })}
          </p>
        </>
      ) : (
        <p id={textId} role={view.isWaiting ? 'status' : undefined} className={styles.text}>
          {view.isWaiting ? (
            <span className={styles.waiting}>
              <LoaderIcon size="sm" className={styles.spinner} />
              {intl.formatMessage({ id: 'libraryPlay.checking' })}
            </span>
          ) : null}
          {view.body}
        </p>
      )}
      <div className={styles.actions}>
        <Button variant="quiet" isDisabled={isPending} onPress={onClose}>
          {intl.formatMessage({ id: view.kind === 'question' ? 'common.action.cancel' : 'common.action.close' })}
        </Button>
        {view.kind === 'question' ? (
          <>
            {view.canAppend ? (
              <Button variant="secondary" isPending={pending === 'append'} isDisabled={pending === 'play'} onPress={() => onAppend(view)}>
                {intl.formatMessage({ id: 'libraryPlay.addToQueue' })}
              </Button>
            ) : null}
            <Button variant="primary" isPending={pending === 'play'} isDisabled={pending === 'append'} onPress={() => onPlayNow(view)}>
              {pending === 'play' ? null : <PlayIcon size="sm" className={styles.icon} />}
              {intl.formatMessage({ id: 'libraryPlay.playNow' })}
            </Button>
          </>
        ) : view.action ? (
          <Button variant="primary" isPending={isPending} isDisabled={isActionPaused} onPress={view.action.onPress}>
            {view.action.label}
          </Button>
        ) : null}
      </div>
    </DialogSurface>
  );
}

/** What plays now, lit by its cover: the playback by the place it was started on, its song, and where else it plays. */
function Ending({ ending: { session, places } }: { readonly ending: EndingPlayback }) {
  const intl = useIntl();
  const { origin, originName } = session;
  const entity = useOriginEntity(origin, originName);
  const { light } = usePlaceLight(origin.id, { coverUrl: sessionCoverUrl(session) });
  const track = sessionTrack(session);
  const wave = sessionWave(session);
  const isElsewhere = places.length !== 1 || places[0] !== originName;
  return (
    <Pane light={light} low={wave !== 'moving'} className={styles.ending}>
      <SessionCover session={session} moving={wave === 'moving'} className={styles.cover} />
      <div className={styles.words}>
        <p className={styles.where}>
          <EntityIcon kind={origin.kind} section={origin.kind === 'speaker'} entity={entity} size="sm" />
          <span>{originName}</span>
          <PlaybackLevelMark session={session} />
        </p>
        {track?.title ? <p className={styles.song}>{track.title}</p> : null}
        {track?.artist ? <p className={styles.quiet}>{track.artist}</p> : null}
        {isElsewhere ? <p className={styles.quiet}>{joinNames(intl, places)}</p> : null}
        <SpotifyMark session={session} full />
      </div>
    </Pane>
  );
}
