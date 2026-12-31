import { useState } from 'react';
import { useIntl } from 'react-intl';
import { callApi, noClient, type MusicListening, type MusicPeriod } from '../../api';
import { EmptyState, Pane, Segments } from '../../components';
import { usePageTitle } from '../../hooks/usePageTitle';
import { HistoryIcon } from '../../icons/library';
import { useSession } from '../../session/SessionContext';
import { FolderHeader } from '../library-files/FolderHeader';
import type { DetailProps } from './Details';
import styles from './Listening.module.css';
import musicStyles from './Music.module.css';
import { MusicSongs } from './MusicSongs';
import { lengthText, refOf } from './musicText';
import { MusicTile, Shelf, useTileModels } from './Tiles';
import { useMusicRead } from './useMusicData';
import { LoadedMusic } from './Views';

const PERIODS = ['last30Days', 'last12Months'] as const satisfies readonly MusicPeriod[];

/** What the reader listened to: how much and when, and the artists, albums and songs heard most. */
export function ListeningPage({ headingRef, children }: DetailProps) {
  const intl = useIntl();
  const [period, setPeriod] = useState<MusicPeriod>('last30Days');
  const title = intl.formatMessage({ id: 'music.listening' });
  usePageTitle(intl.formatMessage({ id: 'shell.title.format' }, { screen: title }));
  return (
    <>
      <FolderHeader headingRef={headingRef} title={title} above={[{ name: intl.formatMessage({ id: 'shell.nav.library' }), href: '/music' }]} />
      <Segments
        className={styles.periods ?? ''}
        label={intl.formatMessage({ id: 'music.listening.period' })}
        value={period}
        onChange={setPeriod}
        options={PERIODS.map((value) => ({ value, label: intl.formatMessage({ id: `music.listening.period.${value}` }) }))}
      />
      {children}
      <Listening key={period} period={period} />
    </>
  );
}

function Listening({ period }: { readonly period: MusicPeriod }) {
  const intl = useIntl();
  const { api } = useSession();
  const models = useTileModels();
  const { state, retry } = useMusicRead<MusicListening>(`listening:${period}`, async (signal) =>
    api
      ? callApi(() => api.client.GET('/music/listening', { params: { query: { period, zone: Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC' } }, signal }))
      : noClient(),
  );
  const times = (count: number) => intl.formatMessage({ id: 'music.listening.times' }, { count });
  const stepName = (day: string) => {
    // A day without a time is the day itself, not its midnight in London.
    const date = new Date(`${day}T00:00`);
    if (period === 'last30Days') return intl.formatDate(date, { weekday: 'short', day: 'numeric', month: 'short' });
    return intl.formatDate(date, { month: 'long', year: 'numeric' });
  };
  const stepMark = (day: string) => {
    const date = new Date(`${day}T00:00`);
    if (period === 'last30Days') return intl.formatDate(date, { day: 'numeric', month: 'short' });
    return intl.formatDate(date, { month: 'short' });
  };
  const hourName = (hour: number) => intl.formatMessage({ id: 'music.listening.hour' }, { from: hour, to: (hour + 1) % 24 });
  return (
    <LoadedMusic
      state={state}
      retry={retry}
      isEmpty={({ plays }) => plays === 0}
      empty={<EmptyState icon={<HistoryIcon />} title={intl.formatMessage({ id: 'music.listening.none' })} />}
    >
      {({ plays, durationMs, steps, hours, artists, albums, songs }) => (
        <>
          <p className={styles.sum}>{intl.formatMessage({ id: 'music.listening.sum' }, { count: plays, length: lengthText(intl, durationMs) })}</p>
          <div className={styles.charts}>
            <Bars
              title={intl.formatMessage({ id: `music.listening.by.${period}` })}
              every={period === 'last30Days' ? 7 : 1}
              bars={steps.map(({ day, durationMs: value }) => ({ name: stepName(day), mark: stepMark(day), value }))}
            />
            <Bars title={intl.formatMessage({ id: 'music.listening.by.hour' })} every={6} bars={hours.map((value, hour) => ({ name: hourName(hour), mark: String(hour), value }))} />
          </div>
          {artists.length > 0 ? (
            <Shelf title={intl.formatMessage({ id: 'music.tab.artists' })}>
              {artists.map(({ artist, plays: count }) => <MusicTile key={artist.id} model={{ ...models.artist(artist), second: times(count) }} />)}
            </Shelf>
          ) : null}
          {albums.length > 0 ? (
            <Shelf title={intl.formatMessage({ id: 'music.tab.albums' })}>
              {albums.map(({ album, plays: count }) => <MusicTile key={album.id} model={{ ...models.album(album), second: times(count) }} />)}
            </Shelf>
          ) : null}
          {songs.length > 0 ? (
            <section>
              <h2 className={musicStyles.heading}>{intl.formatMessage({ id: 'music.tab.songs' })}</h2>
              <Pane className={musicStyles.songsPane}>
                <MusicSongs aria-label={intl.formatMessage({ id: 'music.tab.songs' })} songs={songs} selection={{ view: 'songs', songs: songs.map(refOf) }} />
              </Pane>
            </section>
          ) : null}
        </>
      )}
    </LoadedMusic>
  );
}

interface Bar {
  readonly name: string;
  /** What stands below it, where there is room. */
  readonly mark: string;
  readonly value: number;
}

/** Times as bars. The line above says the one under the pointer or finger, else the highest. */
function Bars({ title, bars, every }: { readonly title: string; readonly bars: readonly Bar[]; readonly every: number }) {
  const intl = useIntl();
  const [pointed, setPointed] = useState<Bar | null>(null);
  const highest = bars.reduce<Bar | undefined>((best, bar) => (best && best.value >= bar.value ? best : bar), undefined);
  const said = (bar: Bar) => (bar.value > 0 ? `${bar.name}: ${lengthText(intl, bar.value)}` : `${bar.name}: –`);
  const shown = pointed ?? highest;
  if (!highest) return null;
  // The last one would run over the edge.
  const hasMark = (index: number) => index % every === 0 && index <= bars.length - every / 2;
  return (
    <Pane className={styles.chart}>
      <h2 className={styles.title}>{title}</h2>
      <p className={styles.said}>{shown ? said(shown) : ''}</p>
      <div className={styles.bars} role="img" aria-label={bars.filter(({ value }) => value > 0).map(said).join(', ')} onPointerLeave={() => setPointed(null)}>
        {bars.map((bar, index) => (
          <span key={bar.name} className={styles.bar} data-shown={bar === shown || undefined} onPointerEnter={() => setPointed(bar)} onPointerDown={() => setPointed(bar)}>
            <span className={styles.fill} style={{ blockSize: `${highest.value > 0 ? (bar.value / highest.value) * 100 : 0}%` }} />
            <span className={styles.mark}>{hasMark(index) ? bar.mark : ''}</span>
          </span>
        ))}
      </div>
    </Pane>
  );
}
