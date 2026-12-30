import type { ReactNode } from 'react';
import { useIntl } from 'react-intl';
import type { PlaybackSession } from '../../api';
import { Button, IconButton, Link, SpotifyMark } from '../../components';
import { ChevronRightIcon, InUseIcon, OfflineIcon, PauseIcon, PlayIcon } from '../../icons';
import { originNameOf } from '../playback/originNames';
import type { PlayMemoryEntry } from '../playback/playMemory';
import type { OpenPlaySheetOptions } from '../playback/PlaySheet';
import type { PlayTarget } from '../playback/playText';
import type { FileControl } from '../playback/player/PlaybackBarFile';
import { playbackWords } from '../playback/player/PlaybackBarSong';
import type { HomePlace, PlaceState } from './usePlaceState';
import vhStyles from '../../components/visuallyHidden.module.css';

/** Opens the play sheet for this place; "Play again" lands on Start. */
export type PlayHere = (target: PlayTarget, options?: OpenPlaySheetOptions) => void;

/** Pause while it sounds, Resume while it is paused, of the place's own playback. */
export function PlayPause({
  name,
  toggle,
  control,
  className,
}: {
  readonly name: string;
  readonly toggle: 'pause' | 'resume';
  readonly control: FileControl;
  readonly className?: string | undefined;
}) {
  const intl = useIntl();
  const inert = control.waitSeconds > 0 || control.pending !== null;
  return (
    <IconButton
      variant={toggle === 'pause' ? 'primary' : 'secondary'}
      className={className}
      data-sounds={toggle === 'pause' || undefined}
      aria-label={intl.formatMessage({ id: `shell.fileControl.name.${toggle}` }, { hasOrigin: 'true', origin: name })}
      tooltip={intl.formatMessage({ id: `shell.fileControl.label.${toggle}` })}
      aria-disabled={inert || undefined}
      onPress={inert ? () => undefined : control.press}
    >
      {toggle === 'pause' ? <PauseIcon /> : <PlayIcon />}
    </IconButton>
  );
}

/** Where the music of a guest comes from: one line per playback, each opens it. */
export function GuestLinks({
  place,
  state,
  className,
}: {
  readonly place: HomePlace;
  readonly state: Extract<PlaceState, { readonly kind: 'guest' }>;
  readonly className?: string | undefined;
}) {
  const intl = useIntl();
  const { sessions, worn, held } = state;
  const text = (session: PlaybackSession) => {
    const name = originNameOf(intl, session);
    if (sessions.length > 1) {
      return intl.formatMessage({ id: 'home.card.playsIn' }, { name, title: playbackWords(intl, session).title });
    }
    return worn
      ? intl.formatMessage({ id: 'home.card.from' }, { name })
      : intl.formatMessage({ id: 'home.card.partFrom' }, { name, kind: session.origin.kind, held, total: place.members.length });
  };
  return sessions.map((session) => {
    const link = (
      <Link key={session.id} href={`/playback/${session.id}`} className={className}>
        <span>{text(session)}</span>
        <ChevronRightIcon size="sm" />
      </Link>
    );
    // Only the lines of several playbacks name a song, which then carries Spotify's mark (FR-AUDIO-004).
    return session.source.kind === 'spotify' && sessions.length > 1 ? (
      <span key={session.id}>
        {link}
        <SpotifyMark session={session} />
      </span>
    ) : (
      link
    );
  });
}

/** Why nothing can be played here, as one line; null in a state that needs no reason. */
export function PlaceNote({
  place,
  state,
  className,
}: {
  readonly place: HomePlace;
  readonly state: PlaceState;
  readonly className?: string | undefined;
}) {
  const intl = useIntl();
  let icon: ReactNode = null;
  let text: string;
  switch (state.kind) {
    case 'busy':
      icon = <InUseIcon size="sm" />;
      text = intl.formatMessage({ id: 'home.card.inUse' });
      break;
    case 'pending':
      text = intl.formatMessage({ id: `shell.playback.status.${state.status}` });
      break;
    case 'empty':
      text = intl.formatMessage({ id: 'home.card.noSpeakers' });
      break;
    case 'offline':
      icon = <OfflineIcon size="sm" />;
      text = intl.formatMessage({ id: 'home.card.off' }, { count: place.members.length });
      break;
    default:
      return null;
  }
  return (
    <p className={className}>
      {icon}
      <span>{text}</span>
    </p>
  );
}

/** What this user started here last, by its name. */
export function LastPlayed({ entry, className }: { readonly entry: PlayMemoryEntry; readonly className?: string | undefined }) {
  const intl = useIntl();
  return (
    <p className={className}>
      <span className={vhStyles.visuallyHidden}>{intl.formatMessage({ id: 'home.card.lastPlayed' })} </span>
      {entry.name}
    </p>
  );
}

/** "Play here", or "Play again" when this user has started something here before. */
export function PlayHereButton({
  place: { kind, id, name },
  again,
  onPlay,
  isMain = false,
  className,
}: {
  readonly place: HomePlace;
  readonly again: PlayMemoryEntry | null;
  readonly onPlay: PlayHere;
  /** The one main action of its surface; a card in a row of quiet ones is not. */
  readonly isMain?: boolean;
  readonly className?: string | undefined;
}) {
  const intl = useIntl();
  return (
    <Button
      variant={isMain ? 'onPaneMain' : 'onPane'}
      fullWidth={!isMain}
      className={className}
      aria-label={
        again
          ? intl.formatMessage({ id: 'rooms.list.playAgainOn' }, { room: name, name: again.name })
          : intl.formatMessage({ id: 'home.card.playHereName' }, { name })
      }
      onPress={() => onPlay({ kind, id, name }, again ? { focusStart: true } : undefined)}
    >
      <PlayIcon size="sm" /> {intl.formatMessage({ id: again ? 'playback.session.playAgain' : 'home.card.playHere' })}
    </Button>
  );
}
