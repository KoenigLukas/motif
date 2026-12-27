import { useCallback, useEffect, useLayoutEffect, useRef, useState, type ReactNode } from 'react';
import { useIntl, type IntlShape } from 'react-intl';
import { Heading } from 'react-aria-components';
import { useLocation, useNavigate } from 'react-router';
import {
  type ApiResult,
  callApi,
  type components,
  type EntitySymbol,
  noClient,
  type PlaybackSummary,
  type Speaker,
  type SpeakerRef,
} from '../../api';
import { useSession } from '../../session/SessionContext';
import {
  Alert,
  Button,
  coverUrl,
  DialogSurface,
  EntityIcon,
  IconButton,
  Link,
  PreStartSummary,
  CoverSkeleton,
  SkeletonList,
  SoundWave,
  SourceToggle,
  ErrorAlert,
  useToast,
} from '../../components';
import { apiErrorTexts, isMissingError } from '../../errors';
import { CloseIcon, PlayIcon, ShuffleIcon } from '../../icons';
import { useLiveRead } from '../../hooks/useLiveRead';
import { useResource } from '../../hooks/useResource';
import { mainHeading } from '../../hooks/useFocusHelpers';
import { litProps, usePlaceLight } from '../../theme';
import { joinClasses } from '../../components/classNames';
import { readPlayMemory } from './playMemory';
import { useRetryCountdown } from '../account/useRetryCountdown';
import {
  startDidNotHappen,
  speakerBusyAlert,
  startErrorAlert,
  stateReason,
  type PlayTarget,
  type StartAlert,
} from './playText';
import { filesText, limitedText } from './playFilesText';
import {
  PlayFilesChoice,
  PlayFilesPane,
  usePlayFiles,
  type PlayFiles,
} from './PlayFiles';
import overlayStyles from '../../components/Overlay.module.css';
import styles from './PlaySheet.module.css';

/** The parts of a speaker, room or speaker group the sheet uses. */
interface TargetItem {
  readonly name: string;
  readonly playback: PlaybackSummary;
  readonly rights: { readonly use: boolean; readonly manage: boolean };
  readonly online?: boolean;
  readonly members?: readonly SpeakerRef[];
  /** Rooms and speaker groups (ADR 0118). */
  readonly symbol?: EntitySymbol | null;
}

const ACTIVE: readonly PlaybackSummary['state'][] = ['starting', 'playing', 'busy'];

const SHEET_PATH = /^\/(speakers|rooms|speaker-groups)\/([^/]+)\/play\/?$/;
const KIND_OF_SEGMENT: Record<string, PlayTarget['kind']> = {
  speakers: 'speaker',
  rooms: 'room',
  'speaker-groups': 'speakerGroup',
};
const SEGMENT_OF_KIND: Record<PlayTarget['kind'], string> = {
  speaker: 'speakers',
  room: 'rooms',
  speakerGroup: 'speaker-groups',
};
/** Shown until the target's read answers (a deep link knows only the ID). */
function fallbackName(intl: IntlShape, kind: PlayTarget['kind']): string {
  switch (kind) {
    case 'speaker':
      return intl.formatMessage({ id: 'playback.sheet.fallbackSpeaker' });
    case 'room':
      return intl.formatMessage({ id: 'playback.sheet.fallbackRoom' });
    case 'speakerGroup':
      return intl.formatMessage({ id: 'playback.sheet.fallbackGroup' });
  }
}

/** Route state of a pushed sheet route: the screen the Play control was on (Back returns there, SP-12). */
interface SheetRouteState {
  readonly playSheetFrom?: string;
  /** FEAT-084.4: the sheet opens pre-filled with Start focused (a one-press replay, FEAT-084.6). */
  readonly focusStart?: boolean;
}

/** Options of `openPlaySheet`. */
export interface OpenPlaySheetOptions {
  /** Focus Start instead of the source once the remembered choice is loaded. */
  readonly focusStart?: boolean;
  /** The sheet takes the place of this page in the history: a list beside its item goes on to another one. */
  readonly replace?: boolean;
}

/** The accessible name of the Play control that opened the sheet; a list page is gone by close time. */
let openerLabel: string | null = null;

/**
 * The play sheet of one target, opened from a Play control (start-playback SP-5 to SP-14). The sheet
 * is a route (`/speakers/:id/play` and its room and group twins) over the target's detail page: a
 * Play control navigates to it, a deep link opens it. The page keeps it mounted while open, so a
 * live update never closes it (SP-8).
 */
export function usePlaySheet(): {
  readonly openPlaySheet: (target: PlayTarget, options?: OpenPlaySheetOptions) => void;
  readonly playSheet: ReactNode;
} {
  const intl = useIntl();
  const location = useLocation();
  const navigate = useNavigate();
  const opener = useRef<HTMLElement | null>(null);
  const match = SHEET_PATH.exec(location.pathname);
  const kind = match ? KIND_OF_SEGMENT[match[1]!] : undefined;
  const id = match?.[2];
  const from = (location.state as SheetRouteState | null)?.playSheetFrom;
  const canGoBack = from !== undefined && location.key !== 'default';
  const focusStart = (location.state as SheetRouteState | null)?.focusStart === true;

  const openPlaySheet = useCallback(
    (next: PlayTarget, options?: OpenPlaySheetOptions) => {
      opener.current = document.activeElement instanceof HTMLElement ? document.activeElement : null;
      openerLabel = opener.current?.getAttribute('aria-label') ?? null;
      const state: SheetRouteState = {
        playSheetFrom: location.pathname,
        ...(options?.focusStart ? { focusStart: true } : {}),
      };
      void navigate(`/${SEGMENT_OF_KIND[next.kind]}/${next.id}/play`, { state, replace: options?.replace === true });
    },
    [navigate, location.pathname],
  );

  // Leaving the sheet stays on the detail page it is drawn over (SP-10, D-221). Opened from
  // that page, history goes back to it; opened from a list row or a deep link, the sheet route is
  // replaced by the detail route, so Back then leads to the list, never into the sheet.
  const leave = useCallback(() => {
    if (kind && id) {
      const detail = `/${SEGMENT_OF_KIND[kind]}/${id}`;
      if (canGoBack && from === detail) {
        void navigate(-1);
      } else {
        void navigate(detail, { replace: true });
      }
    }
  }, [navigate, kind, id, canGoBack, from]);

  const close = useCallback(() => {
    leave();
    // SP-10: focus returns to the Play control that opened the sheet, else to the page h1.
    // A list page the sheet was opened from is read again after Back: its control is looked up for a moment.
    focusByLabelWhenSettled(openerLabel, {
      preferred: opener.current,
      tries: 20,
      interval: 50,
      wait: openerLabel !== null && canGoBack,
    });
  }, [leave, canGoBack]);

  const playSheet =
    kind && id ? (
      <PlaySheet
        key={`${kind}:${id}`}
        target={{ kind, id, name: fallbackName(intl, kind) }}
        isDeepLink={!canGoBack}
        focusStart={focusStart}
        onClose={close}
      />
    ) : null;
  return { openPlaySheet, playSheet };
}

/**
 * Moves focus to a control found by its accessible name, for the places a page is read again after
 * a route change (SP-10, D-219). The control is looked up again on every attempt, and focus is only
 * trusted once the sheet's route is gone: an early attempt may focus the old control, which the
 * route change or a live re-read then replaces (the focus would drop to the body, found once on a
 * loaded stack). It stops as soon as the user has moved focus somewhere else, so it never steals
 * it; it ends at the main heading when the control never shows. `wait: false` goes to the heading
 * at once when the control is not there at the first attempt.
 */
export function focusByLabelWhenSettled(
  label: string | null,
  options: {
    readonly preferred?: HTMLElement | null;
    readonly tries: number;
    readonly interval: number;
    readonly wait: boolean;
    /** Look in the page's main region only (the opener's own control, not the shell's bar). */
    readonly inMain?: boolean;
  },
): void {
  let attempts = 0;
  const started = document.activeElement;
  let ours: Element | null = null;
  // The user moved on: they pressed a key or a pointer since the call, or focus sits on something
  // that is none of the body, the element focused at the start or our own pick. A closing dialog
  // that is gone moves focus by itself, which is not the user, so while the element focused at the
  // start is gone only the input events count.
  let acted = false;
  const onInput = () => {
    acted = true;
  };
  const events = ['keydown', 'pointerdown', 'mousedown', 'touchstart'] as const;
  for (const name of events) document.addEventListener(name, onInput, true);
  const finish = () => {
    for (const name of events) document.removeEventListener(name, onInput, true);
  };
  const movedOn = () => {
    if (acted) return true;
    const active = document.activeElement;
    if (started !== null && !started.isConnected) return false;
    return !!active && active !== document.body && active !== started && active !== ours;
  };
  const attempt = () => {
    if (movedOn()) {
      finish();
      return;
    }
    attempts += 1;
    const scope = (options.inMain ? document.querySelector('main') : null) ?? document;
    const element =
      (options.preferred?.isConnected ? options.preferred : undefined) ??
      (label
        ? Array.from(scope.querySelectorAll<HTMLElement>('button[aria-label]')).find(
            (candidate) => candidate.getAttribute('aria-label') === label,
          )
        : undefined);
    if (element) {
      element.focus();
      ours = element;
      if (document.activeElement === element && !/\/play\/?$/.test(window.location.pathname)) {
        finish();
        return;
      }
    } else if (!options.wait) {
      finish();
      mainHeading()?.focus();
      return;
    }
    if (attempts < options.tries) {
      window.setTimeout(attempt, options.interval);
      return;
    }
    finish();
    mainHeading()?.focus();
  };
  window.setTimeout(attempt, 0);
}

function readTarget(
  api: NonNullable<ReturnType<typeof useSession>['api']>,
  target: PlayTarget,
  signal?: AbortSignal,
): Promise<ApiResult<TargetItem>> {
  switch (target.kind) {
    case 'speaker':
      return callApi(() =>
        api.client.GET('/speakers/{speakerId}', { params: { path: { speakerId: target.id } }, signal }),
      );
    case 'room':
      return callApi(() =>
        api.client.GET('/rooms/{roomId}', { params: { path: { roomId: target.id } }, signal }),
      );
    case 'speakerGroup':
      return callApi(() =>
        api.client.GET('/speaker-groups/{speakerGroupId}', {
          params: { path: { speakerGroupId: target.id } },
          signal,
        }),
      );
  }
}

function isOtherOrigin(playback: PlaybackSummary, target: PlayTarget): boolean {
  return (
    ACTIVE.includes(playback.state) &&
    !(playback.origin?.kind === target.kind && playback.origin.id === target.id)
  );
}

/** Route state of a start's session view: the session, and E13's note when it was found later. */
interface StartedRouteState {
  readonly playbackSession: components['schemas']['PlaybackSession'];
  readonly startNote?: string;
}

/**
 * E13 after the server answered again, with no session of this origin: null when the target is
 * idle, else the names of the busy speakers (empty when none can be named).
 */
function busyAfterNoAnswer(
  target: PlayTarget,
  data: TargetItem,
  speakers: readonly Speaker[] | null,
): string[] | null {
  if (target.kind === 'speaker') {
    return data.playback.state === 'idle' ? null : [data.name];
  }
  const playbackOf = new Map((speakers ?? []).map((speaker) => [speaker.id, speaker.playback]));
  const busy = (data.members ?? [])
    .filter((member) => {
      const playback = playbackOf.get(member.id);
      return playback !== undefined && ACTIVE.includes(playback.state);
    })
    .map((member) => member.name);
  if (busy.length > 0) {
    return busy;
  }
  return data.playback.state === 'idle' ? null : [];
}

/** What a start was made for: a different source or choice resets Retry. */
function choiceKey(files: PlayFiles): string {
  const { choice } = files;
  return `${files.source}|${choice?.kind ?? ''}|${choice?.libraryId ?? ''}|${choice?.itemId ?? ''}|${choice && choice.kind !== 'file' ? choice.sort : ''}`;
}

export interface PlaySheetProps {
  readonly target: PlayTarget;
  /** A deep link: a target that cannot be read leaves only the full-page Page not found (E9). */
  readonly isDeepLink?: boolean;
  /** Start takes the initial focus instead of the checked source. */
  readonly focusStart?: boolean;
  readonly onClose: () => void;
}

export function PlaySheet({
  target,
  isDeepLink = false,
  focusStart = false,
  onClose,
}: PlaySheetProps) {
  const intl = useIntl();
  const { addToast } = useToast();
  const { api, me, refreshMe, refreshSessions } = useSession();
  const navigate = useNavigate();
  const location = useLocation();
  // The route as of the latest render, for the code that runs after an await.
  const pathRef = useRef(location.pathname);
  pathRef.current = location.pathname;
  const files = usePlayFiles(target);
  // What this user last started here, read once like the Files source does (FR-PLAY-009).
  const [remembered] = useState(() => (me ? readPlayMemory(me.id, target)?.source ?? null : null));
  const [isStarting, setIsStarting] = useState(false);
  /** The start button last pressed and the choice it started (FEAT-025.9): Retry sits on that button only. */
  const [pressed, setPressed] = useState<{ readonly shuffle: boolean; readonly key: string } | null>(null);
  // Choosing something else resets Retry for good: returning to the same item does not bring it back.
  if (pressed !== null && pressed.key !== choiceKey(files)) {
    setPressed(null);
  }
  const [alert, setAlert] = useState<StartAlert | null>(null);
  const [isChecking, setIsChecking] = useState(false);
  // audio_engine_unavailable: Retry stays off for the Retry-After seconds; no automatic retry.
  const engineWait = useRetryCountdown();
  const [gone, setGone] = useState(false);
  const mounted = useRef(true);
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);
  const [firstState, setFirstState] = useState<PlaybackSummary['state'] | null>(null);
  const dialogRef = useRef<HTMLDivElement | null>(null);
  // The sheet wears the light the place will have: that of the chosen cover.
  const cover = files.source === 'files' ? files.choice : null;
  const { light } = usePlaceLight(target.id, cover?.coverItemId ? { coverUrl: coverUrl(cover.libraryId, cover.coverItemId) } : null);
  const lit = litProps(light);
  const isGroup = target.kind !== 'speaker';

  const item = useResource<TargetItem>(async (signal) =>
    api ? readTarget(api, target, signal) : noClient(),
  );
  // Rooms and speaker groups: listSpeakers for the busy members of the summary (SP-7).
  const speakers = useResource<readonly Speaker[] | null>(async (signal) => {
    if (!isGroup) {
      return { ok: true, data: null, status: 200 };
    }
    if (!api) {
      return noClient();
    }
    const result = await callApi(() => api.client.GET('/speakers', { signal }));
    return result.ok ? { ...result, data: result.data.items } : result;
  });

  const refreshAll = useCallback(async () => {
    const result = await item.refresh();
    if (isGroup) {
      void speakers.refresh();
    }
    return result;
  }, [item, speakers, isGroup]);

  // Live updates (start-playback "Live updates"): the target, its members, sessions and rights.
  // An event never closes the sheet; a 404 shows E9 in it.
  const live = useLiveRead({
    resourceTypes: ['speaker', 'room', 'speakerGroup', 'playbackSession', 'rights'],
    match: (event) => {
      if (event.resourceType === 'room' && target.kind !== 'room') return false;
      if (event.resourceType === 'speakerGroup' && target.kind !== 'speakerGroup') return false;
      if ((event.resourceType === 'room' || event.resourceType === 'speakerGroup') && event.resourceId) {
        return event.resourceId === target.id;
      }
      return true;
    },
    read: refreshAll,
    onNotFound: () => setGone(true),
  });

  const data = item.state.status === 'ready' ? item.state.data : null;
  const readNotFound =
    item.state.status === 'error' && isMissingError(item.state.error);
  const isGone = gone || readNotFound || alert?.gone === true;

  // The state at the first read: a later change disables Start (SP-8), a busy target at read time
  // is only a hint (SP-7).
  const readState = data?.playback.state ?? null;
  if (readState !== null && firstState === null) {
    setFirstState(readState);
  }

  // Initial focus: the selected source (or Start), once the data is there and the libraries have
  // settled, so the checked radio never changes under focus (SP-5, FEAT-084.4).
  const hasData = data !== null;
  const ready = hasData && files.settled;
  useEffect(() => {
    if (ready) {
      // Start only when the source in effect is the remembered one (Files with a choice set, or
      // Bluetooth). Else (the remembered file, but Files is no longer offered) the checked radio.
      const matches =
        (remembered === 'file' && files.source === 'files' && files.choice !== null) ||
        (remembered === 'bluetooth' && files.source === 'bluetooth');
      const start = focusStart && matches
        ? dialogRef.current?.querySelector<HTMLButtonElement>('button[type="submit"]')
        : null;
      (start ?? dialogRef.current?.querySelector<HTMLInputElement>('input[type="radio"]:checked'))?.focus();
    }
    // Initial focus only: it runs once the sheet is ready and never again when the source changes.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [ready, focusStart]);

  const name = data?.name ?? target.name;
  const heldTarget: PlayTarget = { ...target, name };

  // Names the sheet holds, for the alerts (never an ID, NFR-APP-001).
  const names = new Map<string, string>();
  if (data) {
    if (target.kind === 'speaker') {
      names.set(target.id, data.name);
    }
    for (const member of data.members ?? []) {
      names.set(member.id, member.name);
    }
  }

  /**
   * E13: after an unanswered start the sessions are listed until the server answers, then the
   * target is read again. A session with this target as origin means the start went through (go to
   * it, "Playback did start."); a busy target shows the E4 wording without a session link; an idle
   * target re-enables Start with "Playback did not start. You can try again."
   */
  async function checkAfterNoAnswer() {
    if (!api) return;
    for (;;) {
      const list = await callApi(() => api.client.GET('/playback/sessions'));
      if (!mounted.current) return;
      if (list.ok) {
        const found = list.data.items.find(
          (session) =>
            session.lifecycle !== 'ending' &&
            session.origin.kind === target.kind &&
            session.origin.id === target.id,
        );
        if (found) {
          await refreshSessions();
          const state: StartedRouteState = { playbackSession: found, startNote: intl.formatMessage({ id: 'playback.start.didStart' }) };
          void navigate(`/playback/${found.id}`, { replace: true, state });
          return;
        }
        const [read, members] = await Promise.all([
          readTarget(api, target),
          isGroup ? callApi(() => api.client.GET('/speakers')) : Promise.resolve(null),
        ]);
        if (!mounted.current) return;
        if (read.ok) {
          item.setData(read.data);
          if (members?.ok) {
            speakers.setData(members.data.items);
          }
          const busyNames = busyAfterNoAnswer(
            target,
            read.data,
            members?.ok ? members.data.items : null,
          );
          setIsChecking(false);
          setAlert(
            busyNames === null
              ? startDidNotHappen(intl)
              : speakerBusyAlert(
                  intl,
                  { ...target, name: read.data.name },
                  busyNames.length > 0 ? busyNames : null,
                  null,
                ),
          );
          return;
        }
        if (read.error.code === 'not_found') {
          setIsChecking(false);
          setGone(true);
          return;
        }
      }
      await new Promise<void>((resolve) => {
        window.setTimeout(resolve, 3000);
      });
      if (!mounted.current) return;
    }
  }

  async function start(shuffle = false) {
    const source = files.startSource(shuffle);
    if (!api || isStarting || isChecking || !source) return;
    setPressed({ shuffle, key: choiceKey(files) });
    setIsStarting(true);
    setAlert(null);
    engineWait.clear();
    const result = await callApi(() =>
      api.client.POST('/playback/sessions', {
        body: { target: { kind: target.kind, id: target.id }, source },
      }),
    );
    if (result.ok) {
      const sourceName = files.choice?.name;
      files.remember();
      if (result.data.file?.limited) addToast({ variant: 'info', title: limitedText(intl) });
      // SP-12: the session view; the shell's session list is read first so the view has it.
      await refreshSessions();
      const state: StartedRouteState = { playbackSession: result.data };
      // SP-12 (D-232): every start lands on the session view, which replaces the sheet's route, so
      // Back returns to the page the sheet was opened from and never into the sheet.
      if (mounted.current && SHEET_PATH.test(pathRef.current)) {
        void navigate(`/playback/${result.data.id}`, { replace: true, state });
        return;
      }
      // Back was pressed while the start was pending: the user has left the sheet, so the start is
      // only announced, with the way to its session (replacing the page they went to would lose it).
      const targetName = data?.name ?? target.name;
      const sessionId = result.data.id;
      addToast({
        variant: 'success',
        title: intl.formatMessage({ id: 'playback.start.playingIn' }, { source: sourceName ?? '', target: targetName }),
        action: {
          label: intl.formatMessage({ id: 'playback.start.openPlayback' }),
          onPress: () => void navigate(`/playback/${sessionId}`, { state }),
        },
      });
      return;
    }
    // E10: a 404 for a file start. The target is read again while Start stays pending; readable
    // means the library or file is gone. The choice is cleared either way.
    let goneAlert: StartAlert | null = null;
    if (source.kind === 'file' && result.error.code === 'not_found') {
      const read = await readTarget(api, target);
      if (!mounted.current) return;
      if (read.ok) {
        item.setData(read.data);
      }
      const cleared = files.fileGone();
      goneAlert = read.ok ? cleared : null;
    }
    setIsStarting(false);
    if (result.error.kind === 'network') {
      // E13: no instant retry; the sessions are checked first.
      setIsChecking(true);
      void checkAfterNoAnswer();
    }
    if (source.kind === 'file') {
      // BL-12: the refusals of the file source clear the choice and keep the sheet open.
      const fileAlert = goneAlert ?? files.refused(result.error);
      if (fileAlert) {
        setAlert(fileAlert);
        if (result.error.code === 'forbidden') {
          void refreshAll();
        }
        return;
      }
    }
    const next = startErrorAlert(intl, result.error, {
      target: heldTarget,
      names,
      canManage: data?.rights.manage ?? false,
    });
    setAlert(next);
    if (next.retryAfterSeconds !== undefined) engineWait.start(next.retryAfterSeconds);
    if (result.error.code === 'forbidden') {
      void refreshMe();
    }
    if (!next.gone) {
      // E4 to E7, E10: the target and the members are re-read so the summary follows.
      void refreshAll();
    }
  }

  let body: ReactNode;
  if (isGone) {
    body = (
      <Alert variant="danger" title={intl.formatMessage({ id: 'playback.start.notFound' })} />
    );
  } else if (!data) {
    body =
      item.state.status === 'error' ? (
        <ErrorAlert error={item.state.error} onRetry={item.retry} />
      ) : (
        <SkeletonList
          statusText={intl.formatMessage({ id: 'playback.sheet.loading' }, { name: target.name })}
          rows={2}
          onRetry={item.retry}
        />
      );
  } else {
    body = (
      <SheetBody
        target={heldTarget}
        data={data}
        speakers={speakers.state.status === 'ready' ? speakers.state.data : null}
        firstState={firstState}
        files={files}
        isStarting={isStarting}
        isChecking={isChecking || engineWait.secondsLeft > 0}
        alert={alert}
        liveFailure={live.failure ? { message: apiErrorTexts(intl, live.failure).message } : null}
        pressed={pressed}
        onStart={(shuffle) => void start(shuffle)}
      />
    );
  }

  // E9 on a deep link: the page under it shows the full-page Page not found; no sheet.
  if (isDeepLink && readNotFound) {
    return null;
  }

  return (
    <DialogSurface
      isOpen
      variant="sheet"
      isDismissable={false}
      isKeyboardDismissDisabled={isStarting}
      surfaceClassName={joinClasses(styles.surface, files.source === 'files' && !isGone && styles.tall)}
      className={styles.dialog ?? ''}
      onOpenChange={(open) => {
        if (!open && !isStarting) onClose();
      }}
    >
      <div ref={dialogRef} aria-busy={isStarting || undefined} {...lit} className={styles.content}>
        <div className={styles.head}>
          <EntityIcon kind={target.kind} section={target.kind === 'speaker'} entity={data ?? undefined} className={styles.symbol} />
          <Heading slot="title" level={2} className={joinClasses(overlayStyles.title, styles.title)}>
            {intl.formatMessage({ id: 'playback.sheet.title' }, { name })}
          </Heading>
          <IconButton aria-label={intl.formatMessage({ id: 'common.action.close' })} variant="quiet" isDisabled={isStarting} onPress={onClose}>
            <CloseIcon size="sm" />
          </IconButton>
        </div>
        {body}
      </div>
    </DialogSurface>
  );
}

interface SheetBodyProps {
  readonly target: PlayTarget;
  readonly data: TargetItem;
  readonly speakers: readonly Speaker[] | null;
  readonly firstState: PlaybackSummary['state'] | null;
  readonly files: PlayFiles;
  readonly isStarting: boolean;
  /** E13: the sessions are being checked after an unanswered start; Start stays off. */
  readonly isChecking: boolean;
  readonly alert: StartAlert | null;
  readonly liveFailure: { readonly message: string } | null;
  readonly pressed: { readonly shuffle: boolean; readonly key: string } | null;
  readonly onStart: (shuffle?: boolean) => void;
}

/** The reason that disables Start (SP-8) and its optional Open playback link. */
function startBlock(
  intl: IntlShape,
  target: PlayTarget,
  data: TargetItem,
  firstState: PlaybackSummary['state'] | null,
): { reason: string; sessionId: string | null } | null {
  const now = data.playback.state;
  // The target changed while the sheet was open (SP-8, E21): only a change after the first read.
  if (firstState === 'idle' && now !== 'idle') {
    return now === 'busy'
      ? { reason: intl.formatMessage({ id: 'playback.sheet.nowInUse' }, { name: target.name }), sessionId: null }
      : {
          reason: intl.formatMessage({ id: 'playback.sheet.nowPlaying' }, { name: target.name }),
          sessionId: data.playback.sessionId ?? null,
        };
  }
  const reason = stateReason(intl, target, data.online, data.members);
  return reason ? { reason, sessionId: null } : null;
}

function SheetBody({
  target,
  data,
  speakers,
  firstState,
  files,
  isStarting,
  isChecking,
  alert,
  liveFailure,
  pressed,
  onStart,
}: SheetBodyProps) {
  const intl = useIntl();
  const reasonId = `play-sheet-reason-${target.id}`;
  const bodyRef = useRef<HTMLDivElement>(null);
  const formRef = useRef<HTMLFormElement>(null);
  const { focusSource, clearFocusSource } = files;
  const focusCheckedSource = () => {
    const active = document.activeElement;
    if (!active || active === document.body) {
      bodyRef.current?.querySelector<HTMLInputElement>('input[type="radio"]:checked')?.focus();
    }
  };
  // BL-15: the covers went with a lost right. If they had the focus, the checked source takes it.
  useLayoutEffect(() => {
    if (focusSource) {
      focusCheckedSource();
      clearFocusSource();
    }
  }, [focusSource, clearFocusSource]);
  // A library that is offered only now preselects Files (BL-1): a focus on the source that was selected goes along.
  useLayoutEffect(() => {
    const active = document.activeElement;
    if (active instanceof HTMLInputElement && active.type === 'radio' && !active.checked && bodyRef.current?.contains(active)) {
      bodyRef.current.querySelector<HTMLInputElement>(`input[name="${active.name}"]:checked`)?.focus();
    }
  }, [files.source]);
  const targetBlock = startBlock(intl, target, data, firstState);
  // BL-2: Files starts only with a choice, after the state rules of SP-8.
  const needsChoice = files.source === 'files' && files.choice === null;
  const block =
    targetBlock ?? (needsChoice ? { reason: filesText(intl).CHOOSE_REASON, sessionId: null } : null);

  // SP-7: will play, skipped offline members, members already playing elsewhere (a hint).
  let willPlay: string[];
  let skipped: string[];
  let busy: string[];
  if (target.kind === 'speaker') {
    willPlay = data.online ? [data.name] : [];
    skipped = data.online ? [] : [data.name];
    busy = isOtherOrigin(data.playback, target) && block === null ? [data.name] : [];
  } else {
    const members = data.members ?? [];
    const playbackOf = new Map((speakers ?? []).map((speaker) => [speaker.id, speaker.playback]));
    const isBusy = (id: string) => {
      const playback = playbackOf.get(id);
      return playback !== undefined && isOtherOrigin(playback, target);
    };
    busy = members.filter((member) => member.online && isBusy(member.id)).map((member) => member.name);
    willPlay = members.filter((member) => member.online && !isBusy(member.id)).map((member) => member.name);
    skipped = members.filter((member) => !member.online).map((member) => member.name);
  }
  const isEmpty = target.kind !== 'speaker' && (data.members ?? []).length === 0;
  // FEAT-025.9: a folder offers Play and Shuffle; Retry sits on the pressed one while its choice stands.
  // BL-8 (D-207): a whole library offers Shuffle as a folder does.
  const isFolder = files.source === 'files' && (files.choice?.kind === 'folder' || files.choice?.kind === 'library');
  // A refusal that clears the choice removes the Shuffle button: if it had focus, the checked source takes
  // it. Only lost focus is moved, before the dialog's own focus containment can act on it.
  const wasFolder = useRef(false);
  useLayoutEffect(() => {
    if (wasFolder.current && !isFolder) focusCheckedSource();
    wasFolder.current = isFolder;
  }, [isFolder]);
  const retryOn = (shuffle: boolean): boolean =>
    alert?.retry === true && pressed !== null && pressed.shuffle === shuffle && pressed.key === choiceKey(files);

  const isFiles = files.source === 'files';
  const start = (shuffle: boolean) => {
    if (!block && !isStarting && !isChecking) onStart(shuffle);
  };
  const isShuffling = isFolder && pressed?.shuffle === true;
  const isOff = block !== null || isChecking;
  const summary = (
    <PreStartSummary
      // From a library only what differs is worth a line: who stays silent.
      willPlay={isFiles ? [] : willPlay}
      skipped={skipped}
      busy={busy}
      isSingleSpeaker={target.kind === 'speaker'}
      hideSourceLine={isFiles}
      className={styles.summary}
    />
  );

  return (
    <div ref={bodyRef} className={styles.body}>
      <SourceToggle
        value={files.source}
        onChange={files.setSource}
        isDisabled={isStarting}
        files={
          files.offered
            ? { description: filesText(intl).FILES_DESCRIPTION }
            : files.failed
              ? { description: filesText(intl).FILES_LOAD_FAILED, isDisabled: true, onRetry: files.retry }
              : undefined
        }
      />
      {files.note ? <Alert variant="info" title={files.note.title} body={files.note.body} /> : null}
      {files.isPending ? (
        <div className={styles.waiting} aria-busy="true">
          <CoverSkeleton />
        </div>
      ) : isFiles ? (
        // Nothing can be chosen while it starts: the choice is what was sent.
        <div className={styles.covers} inert={isStarting}>
          <PlayFilesPane files={files} />
        </div>
      ) : (
        <div className={styles.phone}>
          <span className={styles.way} aria-hidden="true">
            <EntityIcon kind="bluetooth" />
            <SoundWave seed={target.id} state="flat" className={styles.wave} />
            <EntityIcon kind={target.kind} section={target.kind === 'speaker'} entity={data} />
          </span>
          {/* An empty room or speaker group has no summary lines; the reason below says why (SP-2). */}
          {isEmpty ? null : summary}
        </div>
      )}
      {files.isPending ? null : (
        <form
          ref={formRef}
          className={styles.foot}
          noValidate
          onSubmit={(event) => {
            event.preventDefault();
            start(false);
          }}
        >
          {isFiles && !isEmpty && skipped.length + busy.length > 0 ? summary : null}
          {liveFailure ? <Alert variant="danger" title={liveFailure.message} /> : null}
          {isStarting ? (
            <div>
              <p role="status" className={styles.status}>
                {intl.formatMessage({ id: 'playback.sheet.preparing' })}
              </p>
              <p className={styles.note}>{intl.formatMessage({ id: 'playback.sheet.noCancel' })}</p>
            </div>
          ) : null}
          {alert ? (
            <div className={styles.alert}>
              <Alert variant={alert.variant ?? 'danger'} title={alert.title} body={alert.body} />
              {alert.link ? (
                <Link variant="inline" href={alert.link.href}>
                  {alert.link.label}
                </Link>
              ) : null}
            </div>
          ) : null}
          {block ? (
            <p id={reasonId} className={styles.reason}>
              <span>
                {block.reason}
                {block.sessionId ? (
                  <>
                    {' '}
                    <Link variant="inline" href={`/playback/${block.sessionId}`}>
                      {intl.formatMessage({ id: 'playback.control.open' })}
                    </Link>
                  </>
                ) : null}
              </span>
            </p>
          ) : null}
          <div className={styles.starts}>
            {isFiles && files.choice ? <PlayFilesChoice choice={files.choice} /> : null}
            <div className={styles.actions}>
              {isFolder ? (
                <Button
                  variant="secondary"
                  isPending={isStarting && isShuffling}
                  isDisabled={isStarting && !isShuffling}
                  aria-disabled={isOff ? true : undefined}
                  aria-describedby={block ? reasonId : undefined}
                  className={isOff ? styles.softDisabled : undefined}
                  onPress={() => start(true)}
                >
                  {isStarting && isShuffling ? null : <ShuffleIcon size="sm" />}
                  {intl.formatMessage({
                    id: isStarting && isShuffling ? 'playback.sheet.starting' : retryOn(true) ? 'common.action.retry' : 'playback.files.shuffleLabel',
                  })}
                </Button>
              ) : null}
              <Button
                type="submit"
                variant="primary"
                isPending={isStarting && !isShuffling}
                isDisabled={isStarting && isShuffling}
                aria-disabled={isOff ? true : undefined}
                aria-describedby={block ? reasonId : undefined}
                className={isOff ? styles.softDisabled : undefined}
              >
                {(isStarting && !isShuffling) || retryOn(false) ? null : <PlayIcon size="sm" className={styles.playIcon} />}
                {intl.formatMessage({
                  id:
                    isStarting && !isShuffling
                      ? 'playback.sheet.starting'
                      : retryOn(false)
                        ? 'common.action.retry'
                        : isFiles
                          ? 'common.action.play'
                          : 'playback.sheet.start',
                })}
              </Button>
            </div>
          </div>
        </form>
      )}
    </div>
  );
}
