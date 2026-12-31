import { useIntl } from 'react-intl';
import { useId, useMemo, useState } from 'react';
import { useLocation, useNavigate } from 'react-router';
import { searchText } from '../../api';
import { useSession } from '../../session/SessionContext';
import { Button, EmptyState, EntityIcon, ErrorAlert, Link, Message, PageHeader, Pane, SearchField, SkeletonBlock, SkeletonList, useKeptQuery } from '../../components';
import { ModelIcon } from '../../icons';
import { usePlaySheet } from '../playback/PlaySheet';
import { NowPane } from '../shared/NowPane';
import { PlaceCard, type HomePlace } from '../shared/PlaceCard';
import { useEntityDeck } from '../shared/useEntityDeck';
import type { SpeakerGroupDeletedWarning } from '../speaker-groups/SpeakerGroupDelete';
import { saveSpeakerGroupMembers } from '../speaker-groups/speakerGroupMembers';
import { HomeCreate } from './HomeCreate';
import type { RoomDeletedWarning } from './RoomDelete';
import { saveRoomMembers } from './roomMembers';
import { useHomePlaces } from './useHomePlaces';
import vhStyles from '../../components/visuallyHidden.module.css';
import styles from './Home.module.css';

const placeKind = ({ kind }: HomePlace) => kind;

/** Case-insensitive substring match on name and description (RM-3, SG-1). */
function placeMatches({ name, description }: HomePlace, needle: string): boolean {
  return [name, description ?? ''].some((text) => searchText(text).includes(needle));
}

/** Glass in the shape of the cards to come. */
function SkeletonCards({ count }: { readonly count: number }) {
  return Array.from({ length: count }, (_, index) => (
    <li key={`skeleton-${index}`} aria-hidden="true">
      <Pane className={styles.skeleton}>
        <SkeletonBlock ball={{ at: index, of: count }} className={styles.skeletonCover} />
        <span>
          <SkeletonBlock width="medium" />
          <SkeletonBlock width="long" />
        </span>
        <SkeletonBlock className={styles.skeletonFoot} />
      </Pane>
    </li>
  ));
}

/**
 * Home (`/rooms`, D-242): everything that can play in one list, rooms, speaker groups and speakers without
 * a room, what plays first. The search filters the loaded places in the browser.
 */
export function RoomsPage() {
  const { api, me, sessions, pendingCount } = useSession();
  const intl = useIntl();
  const navigate = useNavigate();
  const countId = useId();
  const { state } = useLocation() as {
    state: { roomDeletedWarning?: RoomDeletedWarning; speakerGroupDeletedWarning?: SpeakerGroupDeletedWarning } | null;
  };
  // The warning of a deletion whose stop is unconfirmed (RM-11, SG-8) stays until dismissed.
  const [warning, setWarning] = useState(() => state?.roomDeletedWarning ?? state?.speakerGroupDeletedWarning ?? null);
  const [query, setQuery] = useKeptQuery();
  const { openPlaySheet, playSheet } = usePlaySheet();
  const { places, loading, failed, stale, retry, refresh, speakers } = useHomePlaces();

  const needle = searchText(query.trim());
  const shown = useMemo(() => (needle ? places.filter((place) => placeMatches(place, needle)) : places), [places, needle]);
  const { sessionItems, otherItems, memory } = useEntityDeck(shown, sessions, placeKind, me?.id, places);
  if (!me) {
    return null;
  }

  const total = places.length;
  const isWaiting = loading.length === 3;
  const card = (place: HomePlace) => (
    <li key={place.id}>
      <PlaceCard
        place={place}
        lastPlayed={memory.get(place.id)}
        onPlay={openPlaySheet}
        saveMembers={(change) =>
          place.kind === 'speakerGroup' ? saveSpeakerGroupMembers(api, place.id, change) : saveRoomMembers(api, place.id, change)
        }
        onChanged={() => refresh(place.kind)}
      />
    </li>
  );

  let body = null;
  if (needle && shown.length === 0 && total > 0) {
    body = (
      <EmptyState
        icon={<EntityIcon kind="room" size="lg" />}
        title={intl.formatMessage({ id: 'home.list.noMatch' }, { query: query.trim() })}
        action={<Button onPress={() => setQuery('')}>{intl.formatMessage({ id: 'rooms.list.clearSearch' })}</Button>}
      />
    );
  } else if (total > 0 || loading.length > 0) {
    body = (
      <>
        {isWaiting ? (
          <SkeletonList
            rows={0}
            statusText={intl.formatMessage({ id: 'home.list.loading' })}
            slowMessage={intl.formatMessage({ id: 'home.list.slowLoading' })}
            onRetry={retry}
          />
        ) : null}
        {/* eslint-disable-next-line jsx-a11y/no-redundant-roles -- Safari drops the role of a list without markers. */}
        <ul role="list" className={styles.grid} aria-label={intl.formatMessage({ id: 'home.list.label' })}
          aria-describedby={total > 0 ? countId : undefined} aria-busy={loading.length > 0 || undefined}>
          {/* One array: a card that moves when its music starts or ends stays the same card. */}
          {[...sessionItems.map(({ item }) => item), ...otherItems].map(card)}
          <SkeletonCards count={isWaiting ? 6 : loading.length} />
        </ul>
      </>
    );
  } else if (failed.length === 0) {
    body = (
      <EmptyState
        icon={<EntityIcon kind="room" size="lg" />}
        title={intl.formatMessage({ id: 'home.list.empty' })}
        body={intl.formatMessage({ id: me.isAdmin ? 'rooms.list.emptyAdminBody' : 'home.list.emptyUserBody' })}
      />
    );
  }

  return (
    <div className={styles.columns}>
      <div className={styles.page}>
        <div className={styles.header}>
          <PageHeader className={styles.heading} title={intl.formatMessage({ id: 'shell.nav.rooms' })} />
          {total > 0 ? (
            <>
              {/* The cards show the places; the count describes the list for screen readers. */}
              <p id={countId} className={vhStyles.visuallyHidden}>
                {intl.formatMessage({ id: 'home.list.count' }, { count: total })}
              </p>
              <SearchField
                className={styles.search}
                label={intl.formatMessage({ id: 'home.list.search' })}
                value={query}
                onChange={setQuery}
                status={needle ? intl.formatMessage({ id: 'home.list.searchStatus' }, { shown: shown.length, total }) : undefined}
                statusDelay={500}
              />
            </>
          ) : null}
          {total > 0 ? (
            <Link variant="nav" href="/house" className={styles.house}>
              <ModelIcon size="sm" />
              {intl.formatMessage({ id: 'house.title' })}
            </Link>
          ) : null}
          <HomeCreate speakers={speakers} />
          {/* FEAT-088: speakers waiting for approval, beside the navigation badge, for administrators. */}
          {me.isAdmin && pendingCount > 0 ? (
            <p className={styles.note}>
              {intl.formatMessage({ id: 'rooms.list.pendingSpeakers' }, { count: pendingCount })}
              {' · '}
              <Link href="/admin/pending-speakers">{intl.formatMessage({ id: 'rooms.list.reviewPending' })}</Link>
            </p>
          ) : null}
        </div>
        {warning ? (
          <Message
            variant="warning"
            title={warning.title}
            body={warning.lines.join(' ')}
            onDismiss={() => {
              setWarning(null);
              void navigate('/rooms', { replace: true, state: null });
            }}
          />
        ) : null}
        {failed.length === 3 ? (
          <ErrorAlert error={failed[0]!.error} onRetry={retry} fills />
        ) : (
          failed.map(({ kind, error, retry: retryList }) => (
            <ErrorAlert key={kind} error={error} missing={intl.formatMessage({ id: `home.error.${kind}` })} onRetry={retryList} fills />
          ))
        )}
        {stale?.failure ? <ErrorAlert error={stale.failure} onRetry={stale.retry} /> : null}
        {body}
      </div>
      <NowPane />
      {playSheet}
    </div>
  );
}
