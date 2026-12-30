import { useEffect, useId, useState } from 'react';
import { useIntl } from 'react-intl';
import { Navigate } from 'react-router';
import { callApi, noClient, searchText, type Room, type Speaker } from '../../api';
import { useSession } from '../../session/SessionContext';
import {
  ErrorAlert,
  Link,
  Orb,
  PageHeader,
  Plate,
  SearchField,
  Segments,
  SkeletonList,
  SpeakerCabinet,
  StateScene,
  type SceneTiles,
  useKeptQuery,
} from '../../components';
import { ChevronRightIcon } from '../../icons';
import vhStyles from '../../components/visuallyHidden.module.css';
import { useLiveRead } from '../../hooks/useLiveRead';
import { useResource } from '../../hooks/useResource';
import { usePageTitle } from '../../hooks/usePageTitle';
import { usePlaySheet } from '../playback/PlaySheet';
import type { PlayTarget } from '../playback/playText';
import { RoomPane, type SpeakerBeside, type SpeakerGroupOfRoom } from './SpeakerListPanes';
import styles from './SpeakersPages.module.css';
import splitStyles from './SpeakersSplitPage.module.css';

type ConnectionFilter = 'all' | 'online' | 'offline';

const filters = {
  all: 'speakers.list.filterAll',
  online: 'speakers.list.filterOn',
  offline: 'speakers.list.filterOff',
} as const;

const cabinet = <SpeakerCabinet size="lg" />;
const CABINET_TILES: SceneTiles = [cabinet, cabinet, cabinet];

/** The panes: visible rooms by name, then the speakers of no room the user is shown. */
function groupSpeakers(speakers: readonly Speaker[]): SpeakerGroupOfRoom[] {
  const groups = new Map<string, { key: string; room: SpeakerGroupOfRoom['room']; speakers: Speaker[] }>();
  for (const speaker of speakers) {
    const room = speaker.roomAssignment.state === 'assigned' ? speaker.roomAssignment.room : null;
    const key = room?.id ?? 'none';
    const group = groups.get(key) ?? { key, room, speakers: [] };
    group.speakers.push(speaker);
    groups.set(key, group);
  }
  return Array.from(groups.values()).sort((a, b) =>
    a.room && b.room ? a.room.name.localeCompare(b.room.name) : Number(!a.room) - Number(!b.room),
  );
}

/** Case-insensitive substring match on name and description (SK-6). */
export function speakerMatches(speaker: Speaker, query: string): boolean {
  const needle = searchText(query.trim());
  return (
    needle === '' ||
    searchText(speaker.name).includes(needle) ||
    searchText(speaker.description ?? '').includes(needle)
  );
}

/**
 * /speakers: every speaker the caller may see, in one pane per visible room (CD3 SK-1 to SK-7).
 * Search filters the loaded rows in the browser; rows are links and send nothing.
 * `beside`: the list is the left part of a wide window, with the chosen speaker on the right (SK-32).
 */
export function SpeakersPage({ beside }: { readonly beside?: SpeakerBeside | undefined }) {
  const { api, me, pendingCount } = useSession();
  const intl = useIntl();
  const countId = useId();
  const [query, setQuery] = useKeptQuery();
  const [filter, setFilter] = useState<ConnectionFilter>('all');
  const { openPlaySheet, playSheet } = usePlaySheet();
  const [announcement, setAnnouncement] = useState('');

  const speakers = useResource<readonly Speaker[]>(async (signal) => {
    if (!api) {
      return noClient();
    }
    const result = await callApi(() => api.client.GET('/speakers', { signal }));
    return result.ok ? { ...result, data: result.data.items } : result;
  });
  // Only for the chosen symbol of each room (ADR 0118); without it the name suggests one.
  const rooms = useResource<readonly Room[]>(async (signal) => {
    if (!api) {
      return noClient();
    }
    const result = await callApi(() => api.client.GET('/rooms', { signal }));
    return result.ok ? { ...result, data: result.data.items } : result;
  });
  // Live updates (CD3 routing rows): speaker, playbackSession, room; rights and resync are
  // always part of a registered read.
  const live = useLiveRead({
    resourceTypes: ['speaker', 'playbackSession', 'room', 'rights'],
    read: speakers.refresh,
  });
  useLiveRead({ resourceTypes: ['room', 'rights'], read: rooms.refresh });

  const isChosen = beside?.speakerId !== undefined;
  usePageTitle(isChosen ? null : intl.formatMessage({ id: 'speakers.detail.listDocTitle' }));
  // Nothing is chosen any more: the speaker may be removed, so the first one opens from a newer list than this. Any
  // newer read will do: one that waits for its own would compete with the live updates.
  const [wasChosen, setWasChosen] = useState(isChosen);
  const [leftList, setLeftList] = useState<readonly Speaker[] | null>(null);
  // The first speaker opens by itself while the user may already scroll or press: that must not move the list (BUG-104).
  const [openedOnArrival, setOpenedOnArrival] = useState<string>();
  if (wasChosen !== isChosen) {
    setWasChosen(isChosen);
    setOpenedOnArrival(leftList ? undefined : beside?.speakerId);
    setLeftList(!isChosen && speakers.state.status === 'ready' ? speakers.state.data : null);
  }
  const { refresh } = speakers;
  useEffect(() => {
    if (!leftList) return;
    void refresh().then((result) => {
      if (!result.ok && !result.superseded) setLeftList(null);
    });
  }, [leftList, refresh]);

  if (!me) {
    return null;
  }

  const { state } = speakers;
  const all = state.status === 'ready' ? state.data : [];
  const matches = (speaker: Speaker) =>
    speakerMatches(speaker, query) && (filter === 'all' || speaker.online === (filter === 'online'));
  const shownCount = all.filter(matches).length;
  const allGroups = groupSpeakers(all);
  const groups = allGroups.filter((group) => group.speakers.some(matches));
  const first = beside && !isChosen && all !== leftList ? allGroups[0]?.speakers[0] : undefined;
  // The sheet of another speaker comes with its page: a switch, so it takes the place of this one.
  const play = (target: PlayTarget) => openPlaySheet(target, { replace: isChosen && target.id !== beside.speakerId });
  // A hidden room must not read as "no room" (FR-SPKR-001).
  const elsewhere = all.some((speaker) => speaker.roomAssignment.state === 'hidden')
    ? 'speakers.list.otherSpeakers'
    : 'speakers.list.withoutRoom';
  const symbolOf = (roomId: string) =>
    rooms.state.status === 'ready' ? rooms.state.data.find((room) => room.id === roomId)?.symbol : undefined;

  const found =
    me.isAdmin && pendingCount > 0 ? (
      <Plate className={styles.found}>
        <Link href="/admin/pending-speakers" className={styles.foundLink}>
          <Orb size="sm" state="beat" />
          <span className={styles.foundText}>
            {intl.formatMessage({ id: 'speakers.list.found' }, { count: pendingCount })}
          </span>
          <ChevronRightIcon size="sm" />
        </Link>
      </Plate>
    ) : null;

  const announce = (speaker: Speaker) =>
    setAnnouncement(intl.formatMessage({ id: 'speakers.list.opened' }, { name: speaker.name }));

  let body;
  if (state.status === 'loading') {
    body = (
      <SkeletonList
        shape="tiles"
        rows={4}
        statusText={intl.formatMessage({ id: 'speakers.list.loadingStatus' })}
        slowMessage={intl.formatMessage({ id: 'speakers.list.slowLoad' })}
        onRetry={speakers.retry}
      />
    );
  } else if (state.status === 'error') {
    body = <ErrorAlert error={state.error} onRetry={speakers.retry} fills />;
  } else if (all.length === 0) {
    body = (
      <StateScene
        art="tiles"
        tiles={CABINET_TILES}
        title={intl.formatMessage({ id: 'speakers.list.emptyTitle' })}
        text={intl.formatMessage({ id: me.isAdmin ? 'speakers.list.emptyBody' : 'speakers.list.emptyUserBody' })}
        {...(me.isAdmin
          ? { action: { label: intl.formatMessage({ id: 'speakers.list.emptyAction' }), href: '/admin/pending-speakers' } }
          : {})}
      />
    );
  } else {
    const online = all.filter((speaker) => speaker.online).length;
    body = (
      <>
        <p id={countId} className={vhStyles.visuallyHidden}>
          <span>{intl.formatMessage({ id: 'speakers.list.count' }, { count: all.length })}</span>
          <span aria-hidden="true"> · </span>
          {intl.formatMessage({ id: 'speakers.list.connections' }, { online, offline: all.length - online })}
        </p>
        {groups.length === 0 ? (
          <StateScene
            art="tiles"
            tiles={CABINET_TILES}
            title={
              filter === 'all'
                ? intl.formatMessage({ id: 'speakers.list.noMatch' }, { query: query.trim() })
                : intl.formatMessage({ id: 'speakers.list.noConnectionMatch' })
            }
            action={{
              label: intl.formatMessage({ id: filter === 'all' ? 'speakers.list.clearSearch' : 'speakers.list.clearFilters' }),
              onPress: () => {
                setQuery('');
                setFilter('all');
              },
            }}
          />
        ) : (
          // eslint-disable-next-line jsx-a11y/no-redundant-roles -- Safari forgets a list without bullets.
          <ul
            role="list"
            className={styles.grid}
            aria-label={intl.formatMessage({ id: 'speakers.list.listLabel' })}
            aria-describedby={countId}
          >
            {groups.map((group) => (
              <li key={group.key} className={styles.cell}>
                <RoomPane
                  group={group}
                  shown={group.speakers.filter(matches)}
                  symbol={group.room ? symbolOf(group.room.id) : undefined}
                  title={group.room?.name ?? intl.formatMessage({ id: elsewhere })}
                  onPlay={play}
                  beside={beside && { ...beside, onChoose: announce, openedOnArrival }}
                />
              </li>
            ))}
          </ul>
        )}
      </>
    );
  }

  return (
    <div className={splitStyles.list} data-alone={(state.status !== 'loading' && all.length === 0) || undefined}>
      <div className={styles.top}>
        <PageHeader title={intl.formatMessage({ id: 'speakers.list.title' })} level={isChosen ? 2 : 1} />
        {all.length > 0 ? (
          <div className={styles.toolbar}>
            <SearchField
              className={styles.search}
              label={intl.formatMessage({ id: 'speakers.list.searchLabel' })}
              value={query}
              onChange={setQuery}
              status={
                query.trim() || filter !== 'all'
                  ? intl.formatMessage({ id: 'speakers.list.searchStatus' }, { shown: shownCount, total: all.length })
                  : undefined
              }
              statusDelay={500}
            />
            <Segments
              label={intl.formatMessage({ id: 'speakers.list.filterLabel' })}
              value={filter}
              options={(Object.keys(filters) as ConnectionFilter[]).map((value) => ({
                value,
                label: intl.formatMessage({ id: filters[value] }),
              }))}
              onChange={setFilter}
            />
          </div>
        ) : null}
      </div>
      {live.failure ? <ErrorAlert error={live.failure} onRetry={live.retry} /> : null}
      {found}
      {body}
      {beside ? (
        <p role="status" className={vhStyles.visuallyHidden}>
          {announcement}
        </p>
      ) : null}
      {first ? <Navigate to={`/speakers/${first.id}`} replace /> : null}
      {/* Beside the list the speaker's own page holds its sheet. */}
      {isChosen ? null : playSheet}
    </div>
  );
}
