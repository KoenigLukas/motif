import { useMemo } from 'react';
import { useIntl } from 'react-intl';
import { Button, EntityIcon, Link, Pane } from '../../../components';
import { PlayIcon } from '../../../icons';
import { useSession } from '../../../session/SessionContext';
import { usePlaceLight } from '../../../theme';
import { usePlaces, type Place } from '../../libraries/play';
import { SessionCover } from '../../shared/SessionCover';
import { readPlayMemory, type PlayMemoryEntry } from '../playMemory';
import { usePlaySheet } from '../PlaySheet';
import { useSeesLibrary } from './SeesLibrary';
import vhStyles from '../../../components/visuallyHidden.module.css';
import styles from './QuietPlaying.module.css';

const SHOWN = 3;

/** One place in its own light, with what it played last. */
function LastPlace({ place, last, onPlay }: { readonly place: Place; readonly last: PlayMemoryEntry; readonly onPlay: () => void }) {
  const intl = useIntl();
  const { light } = usePlaceLight(place.id, { coverUrl: null });
  return (
    <Pane as="li" light={light} low className={styles.last}>
      <span className={styles.symbol} aria-hidden="true">
        <EntityIcon kind={place.kind} entity={place.entity} />
      </span>
      <div className={styles.words}>
        <p className={styles.place}>{place.name}</p>
        <p className={styles.name}>
          <span className={vhStyles.visuallyHidden}>{intl.formatMessage({ id: 'home.card.lastPlayed' })} </span>
          {last.name}
        </p>
      </div>
      <Button
        variant="primary"
        className={styles.again}
        aria-label={intl.formatMessage({ id: 'rooms.list.playAgainOn' }, { room: place.name, name: last.name })}
        onPress={onPlay}
      >
        <PlayIcon size="sm" />
        <span className={styles.againText}>{intl.formatMessage({ id: 'playback.session.playAgain' })}</span>
      </Button>
    </Pane>
  );
}

/**
 * Playing while nothing plays: a quiet cover and the way back to the music. The places this user played in
 * last on this browser start again from the play sheet, as their cards on Home do (FR-PLAY-009).
 */
export function QuietPlaying() {
  const intl = useIntl();
  const { me } = useSession();
  const seesLibrary = useSeesLibrary() === true;
  const { places } = usePlaces(null);
  const { openPlaySheet, playSheet } = usePlaySheet();
  const userId = me?.id;
  const lasts = useMemo(
    () =>
      (userId === undefined ? [] : places)
        // Only where it can start now, as on Home.
        .filter(({ playback, speakers }) => playback.state === 'idle' && speakers.some(({ online }) => online))
        .flatMap((place) => {
          const last = readPlayMemory(userId!, place);
          return last ? [{ place, last }] : [];
        })
        .sort((a, b) => b.last.savedAt.localeCompare(a.last.savedAt))
        .slice(0, SHOWN),
    [places, userId],
  );
  return (
    <div className={styles.quiet} data-lasts={lasts.length > 0 || undefined}>
      <SessionCover session={undefined} symbol={<EntityIcon kind="room" entity={{ name: '', symbol: 'music' }} />} className={styles.cover} />
      <h2 className={styles.title}>{intl.formatMessage({ id: 'playback.list.emptyTitle' })}</h2>
      {lasts.length > 0 ? (
        // eslint-disable-next-line jsx-a11y/no-redundant-roles -- Safari drops the role of a list without markers.
        <ul role="list" className={styles.lasts} aria-label={intl.formatMessage({ id: 'player.empty.lasts' })}>
          {lasts.map(({ place, last }) => (
            <LastPlace
              key={`${place.kind}:${place.id}`}
              place={place}
              last={last}
              onPlay={() => openPlaySheet({ kind: place.kind, id: place.id, name: place.name }, { focusStart: true })}
            />
          ))}
        </ul>
      ) : null}
      <div className={styles.links}>
        <Link variant="button" href="/rooms">
          {intl.formatMessage({ id: 'playback.list.goRooms' })}
        </Link>
        {seesLibrary ? (
          <Link variant="button" href="/libraries">
            {intl.formatMessage({ id: 'player.empty.library' })}
          </Link>
        ) : null}
      </div>
      {playSheet}
    </div>
  );
}
