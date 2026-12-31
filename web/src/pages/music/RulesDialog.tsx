import { useDeferredValue, useEffect, useState } from 'react';
import { Label, ToggleButton, ToggleButtonGroup } from 'react-aria-components';
import { useIntl } from 'react-intl';
import { type ApiResult, callApi, type MusicGenres, type MusicSongPage, noClient, type Playlist, type PlaylistRules } from '../../api';
import { Alert, Button, CoverImage, DialogFoot, DialogHead, DialogSurface, Select, Switch, TextField } from '../../components';
import { apiErrorTexts } from '../../errors';
import { useSession } from '../../session/SessionContext';
import styles from './Music.module.css';
import { lengthText, songKey, songLine } from './musicText';
import { useMusicRead } from './useMusicData';

const DAYS = [7, 30, 90, 180, 365] as const;
const MOST = [25, 50, 100, 200, 500] as const;
const ORDERS = ['mixed', 'added', 'mostPlayed', 'longestUnheard', 'artist'] as const satisfies readonly PlaylistRules['order'][];
const START: PlaylistRules = { order: 'mixed', most: 50 };
/** The genres with the most songs; the others are rare enough to be found by their page. */
const GENRES = 14;

/** What the user sees now, for rules not yet stored; null until the first answer. */
function usePreview(rules: PlaylistRules): MusicSongPage | null {
  const { api } = useSession();
  const [found, setFound] = useState<MusicSongPage | null>(null);
  const asked = useDeferredValue(JSON.stringify(rules));
  useEffect(() => {
    if (!api) return undefined;
    const abort = new AbortController();
    void callApi(() => api.client.POST('/music/playlists/preview', { body: JSON.parse(asked) as PlaylistRules, signal: abort.signal })).then((result) => {
      if (!abort.signal.aborted && result.ok) setFound(result.data);
    });
    return () => abort.abort();
  }, [api, asked]);
  return found;
}

/** The year in a field: nothing while it is empty or not yet a year. */
const yearOf = (text: string) => (/^\d{4}$/.test(text.trim()) ? Number(text) : undefined);

/** A rule without a value is no rule. */
function withRule<K extends keyof PlaylistRules>(rules: PlaylistRules, rule: K, value: PlaylistRules[K] | undefined): PlaylistRules {
  const next = { ...rules };
  if (value === undefined) delete next[rule];
  else next[rule] = value;
  return next;
}

export interface RulesDialogProps {
  /** The playlist to change; without it a new one is made. */
  readonly playlist?: Playlist;
  readonly onClose: () => void;
  readonly onSaved: (playlist: Playlist) => void;
}

/** A playlist that fills itself: its rules, and at once what they find. */
export function RulesDialog({ playlist, onClose, onSaved }: RulesDialogProps) {
  const intl = useIntl();
  const { api } = useSession();
  const genres = useMusicRead<MusicGenres>('genres', async (signal) => (api ? callApi(() => api.client.GET('/music/genres', { signal })) : noClient()));
  const [name, setName] = useState(playlist?.name ?? '');
  const [shared, setShared] = useState(playlist?.shared ?? false);
  const [held, setHeld] = useState(playlist?.rules ?? START);
  const [from, setFrom] = useState(String(held.yearFrom ?? ''));
  const [to, setTo] = useState(String(held.yearTo ?? ''));
  const [error, setError] = useState<string | null>(null);
  const [isBusy, setIsBusy] = useState(false);

  const rules = withRule(withRule(held, 'yearFrom', yearOf(from)), 'yearTo', yearOf(to));
  const found = usePreview(rules);
  const set = <K extends keyof PlaylistRules>(rule: K, value: PlaylistRules[K] | undefined) => setHeld((before) => withRule(before, rule, value));

  const save = async () => {
    if (!api || isBusy) return;
    setIsBusy(true);
    setError(null);
    const body = { name: name.trim(), shared, rules };
    const result: ApiResult<Playlist> = await (playlist
      ? callApi(() => api.client.PUT('/music/playlists/{playlistId}', { params: { path: { playlistId: playlist.id } }, body }))
      : callApi(() => api.client.POST('/music/playlists', { body })));
    setIsBusy(false);
    if (result.ok) onSaved(result.data);
    else setError(apiErrorTexts(intl, result.error).message);
  };

  const chosen = held.genres ?? [];
  const common = genres.state.status === 'ready' ? genres.state.data.genres.slice(0, GENRES).map((genre) => genre.name) : [];
  const isSame = (a: string) => (b: string) => a.toLowerCase() === b.toLowerCase();
  const offered = [...common, ...chosen.filter((genre) => !common.some(isSame(genre)))];

  const days = (rule: 'addedDays' | 'unheardDays') => (
    <Select
      label={intl.formatMessage({ id: `music.rules.${rule}` })}
      value={String(held[rule] ?? 0)}
      onChange={(value) => set(rule, Number(value) || undefined)}
      options={[...new Set([0, ...DAYS, held[rule] ?? 0])].map((count) => ({
        id: String(count),
        label: intl.formatMessage({ id: count === 0 ? 'music.rules.any' : `music.rules.${rule}.days` }, { count }),
      }))}
    />
  );
  const year = (label: string, value: string, onChange: (value: string) => void) => (
    <TextField label={label} value={value} onChange={onChange} inputMode="numeric" maxLength={4} />
  );
  return (
    <DialogSurface isOpen isDismissable onOpenChange={(isOpen) => !isOpen && onClose()} surfaceClassName={styles.rulesSurface ?? ''}>
      <DialogHead title={intl.formatMessage({ id: playlist ? 'music.playlist.edit' : 'music.rules.new' })} onClose={onClose} />
      {error ? <Alert variant="danger" title={error} /> : null}
      <form
        className={styles.rules}
        onSubmit={(event) => {
          event.preventDefault();
          if (name.trim() !== '') void save();
        }}
      >
        <div className={styles.fields}>
          <TextField label={intl.formatMessage({ id: 'music.playlist.name' })} value={name} onChange={setName} maxLength={100} />
          {offered.length > 0 ? (
            <div className={styles.genres}>
              <Label id="rules-genres">{intl.formatMessage({ id: 'music.tab.genres' })}</Label>
              <ToggleButtonGroup
                aria-labelledby="rules-genres"
                selectionMode="multiple"
                className={styles.genreChips ?? ''}
                selectedKeys={offered.filter((genre) => chosen.some(isSame(genre)))}
                onSelectionChange={(keys) => {
                  set('genres', keys.size === 0 ? undefined : [...keys].map(String));
                  if (keys.size === 0) set('exceptGenres', undefined);
                }}
              >
                {offered.map((genre) => (
                  <ToggleButton key={genre} id={genre} className={styles.genreChip ?? ''}>
                    {genre}
                  </ToggleButton>
                ))}
              </ToggleButtonGroup>
              {chosen.length > 0 ? <Switch isSelected={held.exceptGenres ?? false} onChange={(value) => set('exceptGenres', value || undefined)} label={intl.formatMessage({ id: 'music.rules.exceptGenres' })} /> : null}
            </div>
          ) : null}
          <TextField label={intl.formatMessage({ id: 'music.rules.words' })} value={held.words ?? ''} onChange={(value) => set('words', value === '' ? undefined : value)} maxLength={100} />
          <div className={styles.pair}>
            {year(intl.formatMessage({ id: 'music.rules.yearFrom' }), from, setFrom)}
            {year(intl.formatMessage({ id: 'music.rules.yearTo' }), to, setTo)}
          </div>
          <div className={styles.pair}>
            {days('addedDays')}
            {days('unheardDays')}
          </div>
          <Switch isSelected={held.favourites ?? false} onChange={(value) => set('favourites', value || undefined)} label={intl.formatMessage({ id: 'music.rules.favourites' })} />
          <div className={styles.pair}>
            <Select
              label={intl.formatMessage({ id: 'music.rules.order' })}
              value={held.order}
              onChange={(value) => set('order', value as PlaylistRules['order'])}
              options={ORDERS.map((order) => ({ id: order, label: intl.formatMessage({ id: `music.rules.order.${order}` }) }))}
            />
            <Select
              label={intl.formatMessage({ id: 'music.rules.most' })}
              value={String(held.most)}
              onChange={(value) => set('most', Number(value))}
              options={[...new Set([...MOST, held.most])].map((most) => ({ id: String(most), label: intl.formatMessage({ id: 'music.rules.songs' }, { count: most }) }))}
            />
          </div>
          <Switch isSelected={shared} onChange={setShared} label={intl.formatMessage({ id: 'music.playlist.share' })} />
        </div>
        <section className={styles.preview} aria-label={intl.formatMessage({ id: 'music.rules.found' })}>
          <p role="status" className={styles.count}>
            {found === null
              ? ''
              : found.total === 0
                ? intl.formatMessage({ id: 'music.rules.none' })
                : intl.formatMessage({ id: 'music.count' }, { count: found.total, length: lengthText(intl, found.durationMs) })}
          </p>
          <ul className={styles.previewSongs}>
            {(found?.items ?? []).map((song) => (
              <li key={songKey(song)} className={styles.tidyRow}>
                <CoverImage libraryId={song.libraryId} itemId={song.coverItemId} size={40} />
                <span className={styles.tidyWords}>
                  <span className={styles.tidyTitle}>{song.title}</span>
                  <span className={styles.tidyLine}>{songLine(song)}</span>
                </span>
              </li>
            ))}
          </ul>
        </section>
        <DialogFoot>
          <Button variant="primary" type="submit" isDisabled={name.trim() === ''} isPending={isBusy}>
            {intl.formatMessage({ id: playlist ? 'common.action.save' : 'music.playlist.create' })}
          </Button>
        </DialogFoot>
      </form>
    </DialogSurface>
  );
}
