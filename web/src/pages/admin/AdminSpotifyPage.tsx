import { useEffect, useRef, useState, type FormEvent } from 'react';
import { useIntl } from 'react-intl';
import {
  callApi,
  noClient,
  type ApiResult,
  type MotifApiClient,
  type Room,
  type Speaker,
  type SpotifySettings,
  type SpotifyTarget,
} from '../../api';
import {
  Button,
  ConfirmDialog,
  EntityIcon,
  FormAlert,
  SectionPane,
  SettingRow,
  SettingRows,
  SkeletonList,
  Switch,
  useToast,
} from '../../components';
import { apiErrorTexts, type NormalizedApiError } from '../../errors';
import { useLatest } from '../../hooks/useTimers';
import { useLiveRead } from '../../hooks/useLiveRead';
import { usePageTitle } from '../../hooks/usePageTitle';
import { useSession } from '../../session/SessionContext';
import { NotFoundPage } from '../NotFoundPage';
import { formatIsoDateTime } from '../shared/format';
import { AdminErrorAlert, AdminFrame, rememberSpotifyEnabled, useAdminResource, useSpotifyEnabled } from './adminShared';
import { SpotifyIntro, SpotifyKeyFields, useSpotifyKeyDraft } from './SpotifyKeyForm';
import styles from './AdminSpotify.module.css';

/** No event says that the first download ended or that a receiver started. */
const START_POLL_MS = 2000;
const FAILURE_POLL_MS = 10_000;

interface SpotifyData {
  readonly settings: SpotifySettings;
  readonly speakers: readonly Speaker[];
  readonly rooms: readonly Room[];
}

type SpotifyKind = 'speaker' | 'room';

interface SpotifyPlace {
  readonly kind: SpotifyKind;
  readonly id: string;
  readonly name: string;
  readonly symbol?: Room['symbol'];
}

/** Also of a target of the settings, whose kind the contract shares with the other targets. */
const placeKey = (place: { readonly kind: string; readonly id: string }) => `${place.kind}:${place.id}`;

/** The settings first: without the experiment nothing else is read. */
async function readSpotify(api: MotifApiClient, signal: AbortSignal): Promise<ApiResult<SpotifyData>> {
  const settings = await callApi(() => api.client.GET('/spotify', { signal }));
  if (!settings.ok) {
    return settings;
  }
  rememberSpotifyEnabled(api, settings.data.enabled);
  if (!settings.data.enabled) {
    return { ...settings, data: { settings: settings.data, speakers: [], rooms: [] } };
  }
  const [speakers, rooms] = await Promise.all([
    callApi(() => api.client.GET('/speakers', { signal })),
    callApi(() => api.client.GET('/rooms', { signal })),
  ]);
  if (!speakers.ok) {
    return speakers;
  }
  if (!rooms.ok) {
    return rooms;
  }
  return { ...settings, data: { settings: settings.data, speakers: speakers.data.items, rooms: rooms.data.items } };
}

/** The settings as the server has confirmed them after one switch. */
function withVisibility(settings: SpotifySettings, place: SpotifyPlace, visible: boolean): SpotifySettings {
  const others = settings.targets.filter((entry) => placeKey(entry.target) !== placeKey(place));
  if (!visible) {
    return { ...settings, targets: others };
  }
  const state: SpotifyTarget['state'] = settings.keySet && settings.receiver.state === 'ready' ? 'visible' : 'stopped';
  return { ...settings, targets: [...others, { target: { kind: place.kind, id: place.id }, name: place.name, state }] };
}

/** No event tells of the receiver software, so the page asks while its state is about to change by itself. */
function pollInterval({ keySet, receiver, targets }: SpotifySettings): number | null {
  switch (receiver.state) {
    case 'none':
      return null;
    case 'ready':
      return keySet && targets.some((entry) => entry.state === 'stopped') ? START_POLL_MS : null;
    case 'downloading':
      return START_POLL_MS;
    default:
      return FAILURE_POLL_MS;
  }
}

/** /admin/spotify: the Spotify Connect experiment (FR-AUDIO-004). Without it the address is Page not found. */
export function AdminSpotifyPage() {
  const { api } = useSession();
  const intl = useIntl();
  const hadExperiment = useSpotifyEnabled();
  const page = useAdminResource<SpotifyData>(async (signal) => (api ? readSpotify(api, signal) : noClient()));
  const live = useLiveRead({ resourceTypes: ['speaker', 'room', 'playbackSession', 'rights'], read: page.refresh });
  const data = page.data;
  const enabled = data?.settings.enabled;

  usePageTitle(
    enabled === undefined
      ? null
      : intl.formatMessage(
          { id: 'shell.title.format' },
          { screen: intl.formatMessage({ id: enabled ? 'admin.spotify.title' : 'errors.unknownRoute.heading' }) },
        ),
  );

  const { refresh } = page;
  const pollMs = data?.settings.enabled ? pollInterval(data.settings) : null;
  useEffect(() => {
    if (pollMs === null) {
      return;
    }
    const timer = window.setInterval(() => void refresh(), pollMs);
    return () => window.clearInterval(timer);
  }, [pollMs, refresh]);

  if (enabled === false) {
    return <NotFoundPage />;
  }
  const loading = (
    <SkeletonList
      statusText={intl.formatMessage({ id: 'admin.spotify.loading' })}
      onRetry={() => void page.reload()}
    />
  );
  const failure = page.error ? <AdminErrorAlert error={page.error} onRetry={() => void page.reload()} fills /> : null;
  // Until the server has said that the experiment exists, the page shows nothing of the administration.
  if (!data && !hadExperiment) {
    return failure ?? loading;
  }
  return (
    <AdminFrame current="spotify">
      {data ? (
        <>
          {live.failure ? <AdminErrorAlert error={live.failure} onRetry={live.retry} /> : null}
          <SpotifyContent data={data} setData={page.setData} refresh={page.refresh} />
        </>
      ) : (
        (failure ?? loading)
      )}
    </AdminFrame>
  );
}

interface ContentProps {
  readonly data: SpotifyData;
  readonly setData: (data: SpotifyData) => void;
  readonly refresh: () => Promise<unknown>;
}

function SpotifyContent({ data, setData, refresh }: ContentProps) {
  const intl = useIntl();
  const { settings } = data;
  const latest = useLatest(data);
  /** Whether a key is stored is known only once the service has answered the server. */
  const isUnknown = !settings.keySet && settings.receiver.state === 'unavailable';
  const keyHeading = useRef<HTMLHeadingElement>(null);
  /** Set when the form or the button the focus was on goes away with the key's state. */
  const focusHeading = useRef(false);
  useEffect(() => {
    if (focusHeading.current) {
      focusHeading.current = false;
      keyHeading.current?.focus();
    }
  }, [settings.keySet]);
  const setSettings = (next: SpotifySettings) => {
    focusHeading.current = next.keySet !== latest.current.settings.keySet;
    setData({ ...latest.current, settings: next });
    void refresh();
  };
  return (
    <>
      <SectionPane title={intl.formatMessage({ id: 'admin.spotify.keyHeading' })} headingRef={keyHeading}>
        {settings.keySet ? <SavedKey settings={settings} onSettings={setSettings} /> : null}
        {settings.keySet || isUnknown ? null : <FirstKey onSettings={setSettings} />}
        {isUnknown ? <p className={styles.text}>{intl.formatMessage({ id: 'admin.spotify.state.unavailable' })}</p> : null}
      </SectionPane>
      {settings.keySet ? <Receiver receiver={settings.receiver} /> : null}
      <SpotifyPlaceLists data={data} setData={setData} refresh={refresh} />
    </>
  );
}

/** Sends the key; the answer is the settings. */
function useSaveKey(onSettings: (settings: SpotifySettings) => void) {
  const { api } = useSession();
  const intl = useIntl();
  const { addToast } = useToast();
  const [isSaving, setSaving] = useState(false);
  const [error, setError] = useState<NormalizedApiError | null>(null);
  const save = async (key: string): Promise<boolean> => {
    if (!api) {
      return false;
    }
    setSaving(true);
    setError(null);
    const result = await callApi(() => api.client.PUT('/spotify/key', { body: { key, acceptTerms: true } }));
    setSaving(false);
    if (!result.ok) {
      setError(result.error);
      return false;
    }
    addToast({ variant: 'success', title: intl.formatMessage({ id: 'admin.spotify.saved' }) });
    onSettings(result.data);
    return true;
  };
  return { isSaving, error, save, clearError: () => setError(null) };
}

function FirstKey({ onSettings }: { readonly onSettings: (settings: SpotifySettings) => void }) {
  const intl = useIntl();
  const draft = useSpotifyKeyDraft();
  const { isSaving, error, save } = useSaveKey(onSettings);
  const texts = error ? apiErrorTexts(intl, error) : null;
  const submit = (event: FormEvent) => {
    event.preventDefault();
    const key = isSaving ? null : draft.take();
    if (key !== null) {
      void save(key);
    }
  };
  return (
    <form className={styles.form} onSubmit={submit} noValidate>
      <SpotifyIntro />
      {texts ? (
        <FormAlert
          count={1}
          body={[texts.message, texts.recovery].filter(Boolean).join(' ')}
          details={texts.detailsText ?? undefined}
        />
      ) : null}
      <SpotifyKeyFields draft={draft} />
      <div className={styles.submit}>
        <Button type="submit" variant="primary" isPending={isSaving}>
          {intl.formatMessage({ id: 'admin.spotify.save' })}
        </Button>
      </div>
    </form>
  );
}

function SavedKey({
  settings,
  onSettings,
}: {
  readonly settings: SpotifySettings;
  readonly onSettings: (settings: SpotifySettings) => void;
}) {
  const { api } = useSession();
  const intl = useIntl();
  const { addToast } = useToast();
  const [dialog, setDialog] = useState<'replace' | 'remove' | null>(null);
  const [isRemoving, setRemoving] = useState(false);
  const [removeError, setRemoveError] = useState<NormalizedApiError | null>(null);
  const draft = useSpotifyKeyDraft();
  const replacing = useSaveKey((next) => {
    setDialog(null);
    onSettings(next);
  });

  const close = () => {
    draft.clear();
    replacing.clearError();
    setRemoveError(null);
    setDialog(null);
  };

  const remove = async () => {
    if (!api) {
      return;
    }
    setRemoving(true);
    setRemoveError(null);
    const result = await callApi(() => api.client.DELETE('/spotify/key'));
    setRemoving(false);
    if (!result.ok) {
      setRemoveError(result.error);
      return;
    }
    setDialog(null);
    addToast({ variant: 'success', title: intl.formatMessage({ id: 'admin.spotify.removed' }) });
    onSettings({ ...settings, keySet: false, receiver: { state: 'none' } });
  };

  const dialogError = (error: NormalizedApiError | null) => {
    if (!error) {
      return null;
    }
    const texts = apiErrorTexts(intl, error);
    return { message: texts.message, details: texts.detailsText ?? undefined };
  };

  return (
    <>
      <SettingRows label={intl.formatMessage({ id: 'admin.spotify.keyHeading' })}>
        <SettingRow
          title={intl.formatMessage({ id: 'admin.spotify.keyRow' })}
          note={intl.formatMessage({ id: 'admin.spotify.keySaved' })}
          end={
            <span className={styles.keyActions}>
              <Button variant="secondary" onPress={() => setDialog('replace')}>
                {intl.formatMessage({ id: 'admin.spotify.replace' })}
              </Button>
              <Button variant="destructive" onPress={() => setDialog('remove')}>
                {intl.formatMessage({ id: 'admin.spotify.remove' })}
              </Button>
            </span>
          }
        />
      </SettingRows>
      <ConfirmDialog
        isOpen={dialog === 'replace'}
        title={intl.formatMessage({ id: 'admin.spotify.replaceTitle' })}
        description={intl.formatMessage({ id: 'admin.spotify.replaceBody' })}
        confirmLabel={intl.formatMessage({ id: 'admin.spotify.save' })}
        confirmVariant="primary"
        isConfirming={replacing.isSaving}
        error={dialogError(replacing.error)}
        onCancel={close}
        onConfirm={() => {
          const key = draft.take();
          if (key !== null) {
            void replacing.save(key).then((saved) => {
              if (saved) {
                draft.clear();
              }
            });
          }
        }}
      >
        <SpotifyKeyFields draft={draft} />
      </ConfirmDialog>
      <ConfirmDialog
        isOpen={dialog === 'remove'}
        title={intl.formatMessage({ id: 'admin.spotify.removeTitle' })}
        description={intl.formatMessage({ id: 'admin.spotify.removeBody' })}
        confirmLabel={intl.formatMessage({ id: 'admin.spotify.remove' })}
        isConfirming={isRemoving}
        error={dialogError(removeError)}
        onCancel={close}
        onConfirm={() => void remove()}
      />
    </>
  );
}

function Receiver({ receiver }: { readonly receiver: SpotifySettings['receiver'] }) {
  const intl = useIntl();
  const bad = receiver.state === 'error' || receiver.state === 'expired' || receiver.state === 'unavailable';
  const title = intl.formatMessage({ id: 'admin.spotify.receiverHeading' });
  return (
    <SectionPane title={title}>
      <p className={styles.text}>{intl.formatMessage({ id: 'admin.spotify.receiverIntro' })}</p>
      <SettingRows label={title}>
        <SettingRow
          title={intl.formatMessage({ id: 'admin.spotify.status' })}
          tone={bad ? 'bad' : undefined}
          note={<span role="status">{intl.formatMessage({ id: `admin.spotify.state.${receiver.state}` as const })}</span>}
        />
        {receiver.version ? (
          <SettingRow title={intl.formatMessage({ id: 'admin.spotify.version' })} end={<span>{receiver.version}</span>} />
        ) : null}
        {receiver.expiresAt ? (
          <SettingRow
            title={intl.formatMessage({ id: 'admin.spotify.expires' })}
            end={<span>{formatIsoDateTime(intl, receiver.expiresAt)}</span>}
          />
        ) : null}
      </SettingRows>
    </SectionPane>
  );
}

interface SwitchFailure {
  readonly error: NormalizedApiError;
  /** The switch value that was refused, so Retry repeats it. */
  readonly visible: boolean;
}

function without<T>(record: Readonly<Record<string, T>>, key: string): Record<string, T> {
  const next = { ...record };
  delete next[key];
  return next;
}

function SpotifyPlaceLists({ data, setData, refresh }: ContentProps) {
  const { api } = useSession();
  const intl = useIntl();
  const { settings } = data;
  const latest = useLatest(data);
  /** What the switches were set to and the server has not confirmed yet (ADR 0145). */
  const [wanted, setWanted] = useState<ReadonlyMap<string, boolean>>(new Map());
  const wantedNow = useRef(new Map<string, boolean>());
  const [failures, setFailures] = useState<Readonly<Record<string, SwitchFailure>>>({});
  /** The place whose hiding stops music, while the question is open. */
  const [asking, setAsking] = useState<SpotifyPlace | null>(null);
  const targets = new Map(settings.targets.map((entry) => [placeKey(entry.target), entry]));

  /** The switch turns at once. One request per place runs at a time, and the last press wins. */
  const toggle = async (place: SpotifyPlace, visible: boolean) => {
    if (!api) {
      return;
    }
    const key = placeKey(place);
    const isRunning = wantedNow.current.has(key);
    wantedNow.current.set(key, visible);
    setWanted(new Map(wantedNow.current));
    setFailures((current) => without(current, key));
    if (isRunning) {
      return;
    }
    const send = (value: boolean) =>
      callApi(() =>
        place.kind === 'speaker'
          ? api.client.PUT('/speakers/{speakerId}/spotify-visibility', {
              params: { path: { speakerId: place.id } },
              body: { visible: value },
            })
          : api.client.PUT('/rooms/{roomId}/spotify-visibility', {
              params: { path: { roomId: place.id } },
              body: { visible: value },
            }),
      );
    let sent = visible;
    let stored: boolean | null = null;
    let result = await send(sent);
    for (let next = wantedNow.current.get(key); result.ok && next !== undefined && next !== sent; ) {
      stored = result.data.visible;
      sent = next;
      result = await send(sent);
      next = wantedNow.current.get(key);
    }
    wantedNow.current.delete(key);
    setWanted(new Map(wantedNow.current));
    // What the server took last is what a refusal goes back to.
    const confirmed = result.ok ? result.data.visible : stored;
    if (confirmed !== null) {
      setData({ ...latest.current, settings: withVisibility(latest.current.settings, place, confirmed) });
    }
    if (!result.ok) {
      const { error } = result;
      setFailures((current) => ({ ...current, [key]: { error, visible: sent } }));
    }
    void refresh();
  };

  const change = (place: SpotifyPlace, visible: boolean) => {
    if (!visible && targets.get(placeKey(place))?.state === 'playing') {
      setAsking(place);
      return;
    }
    void toggle(place, visible);
  };

  const row = (place: SpotifyPlace) => {
    const key = placeKey(place);
    const target = targets.get(key);
    const failure = failures[key];
    const isVisible = wanted.get(key) ?? target !== undefined;
    return (
      <SettingRow
        key={key}
        lead={
          place.kind === 'room' ? (
            <EntityIcon kind="room" entity={{ name: place.name, symbol: place.symbol }} />
          ) : (
            <EntityIcon kind="speaker" />
          )
        }
        leadTile
        title={place.name}
        // Without a key nothing runs, which the line above the lists says once.
        note={
          settings.keySet && isVisible && target
            ? intl.formatMessage({ id: `admin.spotify.target.${target.state}` as const })
            : undefined
        }
        end={
          <Switch
            label={intl.formatMessage(
              { id: place.kind === 'room' ? 'admin.spotify.showRoom' : 'admin.spotify.showSpeaker' },
              { name: place.name },
            )}
            hideLabel
            isSelected={isVisible}
            onChange={(next) => change(place, next)}
          />
        }
        below={
          failure ? (
            <AdminErrorAlert
              error={failure.error}
              onRetry={() => change(place, failure.visible)}
              onDismiss={() => setFailures((current) => without(current, key))}
            />
          ) : null
        }
      />
    );
  };

  const pane = (title: string, empty: string, places: readonly SpotifyPlace[]) => (
    <SectionPane title={title}>
      {places.length === 0 ? (
        <p className={styles.text}>{empty}</p>
      ) : (
        <SettingRows label={title}>{places.map(row)}</SettingRows>
      )}
    </SectionPane>
  );

  return (
    <>
      {settings.keySet || settings.receiver.state === 'unavailable' ? null : <p className={styles.text}>{intl.formatMessage({ id: 'admin.spotify.later' })}</p>}
      {pane(
        intl.formatMessage({ id: 'admin.spotify.speakers' }),
        intl.formatMessage({ id: 'admin.spotify.noSpeakers' }),
        data.speakers.map((speaker) => ({ kind: 'speaker', id: speaker.id, name: speaker.name })),
      )}
      {pane(
        intl.formatMessage({ id: 'admin.spotify.rooms' }),
        intl.formatMessage({ id: 'admin.spotify.noRooms' }),
        data.rooms.map((room) => ({ kind: 'room', id: room.id, name: room.name, symbol: room.symbol })),
      )}
      <ConfirmDialog
        isOpen={asking !== null}
        title={intl.formatMessage({ id: 'admin.spotify.hideTitle' }, { name: asking?.name ?? '' })}
        description={intl.formatMessage({ id: 'admin.spotify.hideBody' }, { name: asking?.name ?? '' })}
        confirmLabel={intl.formatMessage({ id: 'admin.spotify.hide' })}
        onCancel={() => setAsking(null)}
        onConfirm={() => {
          if (asking) {
            setAsking(null);
            void toggle(asking, false);
          }
        }}
      />
    </>
  );
}
