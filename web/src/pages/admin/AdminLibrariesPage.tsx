import { useCallback, useEffect, useRef, useState, type ReactNode } from 'react';
import { useIntl } from 'react-intl';
import { callApi, type Library, noClient } from '../../api';
import { useSession } from '../../session/SessionContext';
import {
  Alert,
  EntityIcon,
  ErrorAlert,
  Button,
  EmptyState,
  LibraryTile,
  SectionPane,
  SettingRow,
  SettingRows,
  SkeletonList,
  Switch,
} from '../../components';
import { useLatest } from '../../hooks/useTimers';
import { useLiveRead } from '../../hooks/useLiveRead';
import { AlertWarningIcon, PlusIcon, TrashIcon } from '../../icons';
import hidden from '../../components/visuallyHidden.module.css';
import libraryStyles from './AdminLibraries.module.css';
import {
  AdminErrorAlert,
  AdminFrame,
  useAdminResource,
} from './adminShared';
import {
  enabledStatusText,
  libraryBlockedTexts,
  libraryInUseText,
  libraryStateText,
  splitPathEnd,
} from './libraryText';
import type { NormalizedApiError } from '../../errors';
import { blockingSessionIds, LibraryInUseSessions } from './LibraryInUseSessions';

/**
 * The seam for C6.7: what the row buttons and the header action do. Each handler receives the
 * library of the row. The page itself only wires them; the dialogs, confirmations and the
 * browse preview are built by C6.7 and passed in through `actions` and `renderDialogs`.
 */
export interface LibraryActionHandlers {
  readonly onCreate: () => void;
  readonly onEdit: (library: Library) => void;
  readonly onBrowse: (library: Library) => void;
  readonly onPublish: (library: Library) => void;
  readonly onUnpublish: (library: Library) => void;
  readonly onDelete: (library: Library) => void;
}

/** What a dialog needs from the list: a re-read, and a server-confirmed row to show at once. */
export interface LibraryListApi {
  readonly refresh: () => Promise<unknown>;
  readonly replace: (library: Library) => void;
  /** The libraries as loaded (empty before the first read). */
  readonly libraries: readonly Library[];
  /** Adds a server-confirmed new library; the re-read puts it in server order. */
  readonly add: (library: Library) => void;
  readonly remove: (libraryId: string) => void;
}

export interface AdminLibrariesPageProps {
  readonly actions?: Partial<LibraryActionHandlers>;
  /** Rendered after the list; C6.7 puts its dialogs here. */
  readonly renderDialogs?: (list: LibraryListApi) => ReactNode;
}

function withoutKey<T>(record: Readonly<Record<string, T>>, key: string): Record<string, T> {
  const next = { ...record };
  delete next[key];
  return next;
}

/** Spaces become no-break spaces, so a shortened line breaks only where it must (see .pathStart). */
const noBreak = (text: string): string => text.replace(/ /g, '\u00a0');

/**
 * The folder, the last line of a row (LB-2). Too long, it is shortened in the middle, so the start and the last
 * folder stay readable; the whole path is the title and what assistive technology reads.
 */
function PathLine({ path }: { readonly path: string }) {
  const { start, end } = splitPathEnd(path);
  return (
    <span className={libraryStyles.pathLine} title={path}>
      <span className={hidden.visuallyHidden}>{`, ${path}`}</span>
      <span className={libraryStyles.pathShown} aria-hidden="true">
        {start ? <code className={libraryStyles.pathStart}>{noBreak(start)}</code> : null}
        <code className={libraryStyles.pathEnd}>{end}</code>
      </span>
    </span>
  );
}

/** The covers or records of a library; a library the server can't read has none to show, only the warning. */
function LibraryLead({ library }: { readonly library: Library }) {
  return library.availability === 'unavailable' ? (
    <span className={libraryStyles.brokenTile} aria-hidden="true">
      <AlertWarningIcon />
    </span>
  ) : (
    <LibraryTile libraryId={library.id} covers={library.newestCovers} className={libraryStyles.tile} />
  );
}

interface RowFailure {
  readonly error: NormalizedApiError;
  /** The switch value that was refused, so Try again repeats it. */
  readonly enabled: boolean;
}

function RowFailureAlert({
  library,
  failure,
  onToggle,
  onClose,
}: {
  readonly library: Library;
  readonly failure: RowFailure;
  readonly onToggle: (library: Library, enabled: boolean) => void;
  readonly onClose: () => void;
}) {
  const intl = useIntl();
  const { error } = failure;
  const code = error.kind === 'network' ? undefined : error.code;
  const blocked = libraryBlockedTexts(intl);
  if (code === 'library_in_use') {
    const text = libraryInUseText(intl, library.name);
    return (
      <div className={libraryStyles.rowAlert}>
        <Alert
          variant="danger"
          title={text.title}
          body={text.body}
          action={{
            label: intl.formatMessage({ id: 'common.action.tryAgain' }),
            onPress: () => onToggle(library, failure.enabled),
          }}
        />
        <LibraryInUseSessions
          key={blockingSessionIds(error).join()}
          name={library.name}
          sessionIds={blockingSessionIds(error)}
        />
      </div>
    );
  }
  if (code === 'not_found') {
    return (
      <div className={libraryStyles.rowAlert}>
        <Alert
          variant="danger"
          title={blocked.gone}
          action={{ label: intl.formatMessage({ id: 'common.action.close' }), onPress: onClose }}
        />
      </div>
    );
  }
  if (code === 'forbidden') {
    return (
      <div className={libraryStyles.rowAlert}>
        <ErrorAlert error={error} title={blocked.forbidden} body={blocked.forbiddenAction} />
      </div>
    );
  }
  return (
    <div className={libraryStyles.rowAlert}>
      <AdminErrorAlert
        error={error}
        onRetry={() => onToggle(library, failure.enabled)}
        onDismiss={onClose}
      />
    </div>
  );
}

/**
 * /admin/libraries: every library with its state, the Enabled switch and the row controls
 * (CD6 LB-1 to LB-3, LB-10, LB-14). The list is not searched or paged (LB-4). A standard user
 * never reaches it: the router shows Page not found without a request (FR-PERM-004).
 */
export function AdminLibrariesPage({ actions = {}, renderDialogs }: AdminLibrariesPageProps = {}) {
  const { api, refreshMe } = useSession();
  const intl = useIntl();
  /** What the switches were set to and the server has not confirmed yet (ADR 0145). */
  const [wanted, setWanted] = useState<ReadonlyMap<string, boolean>>(new Map());
  const wantedNow = useRef(new Map<string, boolean>());
  const [failures, setFailures] = useState<Readonly<Record<string, RowFailure>>>({});
  const [statuses, setStatuses] = useState<Readonly<Record<string, string>>>({});

  const libraries = useAdminResource<readonly Library[]>(async (signal) => {
    if (!api) {
      return noClient();
    }
    const result = await callApi(() => api.client.GET('/libraries', { signal }));
    return result.ok ? { ...result, data: result.data.items } : result;
  });
  // `rights`: a demoted administrator gets Page not found after the getMe re-read (E12).
  const live = useLiveRead({ resourceTypes: ['library', 'rights'], read: libraries.refresh });

  const items = libraries.data;
  // LB-14: the reader projection has no `kind`. Never render it; decide from a fresh getMe.
  const isReaderProjection = items?.some((library) => library.kind === undefined) ?? false;
  useEffect(() => {
    if (isReaderProjection) {
      void refreshMe();
    }
  }, [isReaderProjection, refreshMe]);

  const { setData } = libraries;
  // Two switches can wait for their answers at once; each answer goes into the newest list.
  const latestItems = useLatest(items);
  const replace = useCallback(
    (library: Library) => {
      setData((latestItems.current ?? []).map((entry) => (entry.id === library.id ? library : entry)));
    },
    [latestItems, setData],
  );

  const add = useCallback(
    (library: Library) => {
      setData([...(items ?? []).filter((entry) => entry.id !== library.id), library]);
    },
    [items, setData],
  );
  const remove = useCallback(
    (libraryId: string) => {
      setData((items ?? []).filter((entry) => entry.id !== libraryId));
    },
    [items, setData],
  );

  /** The switch turns at once. One request per library runs at a time, and the last press wins. */
  const toggle = useCallback(
    async (library: Library, enabled: boolean) => {
      if (!api) {
        return;
      }
      const isRunning = wantedNow.current.has(library.id);
      wantedNow.current.set(library.id, enabled);
      setWanted(new Map(wantedNow.current));
      setFailures((current) => withoutKey(current, library.id));
      setStatuses((current) => withoutKey(current, library.id));
      if (isRunning) {
        return;
      }
      const send = (value: boolean) =>
        callApi(() =>
          api.client.PATCH('/libraries/{libraryId}', {
            params: { path: { libraryId: library.id } },
            body: { enabled: value },
          }),
        );
      let sent = enabled;
      let result = await send(sent);
      for (let next = wantedNow.current.get(library.id); result.ok && next !== undefined && next !== sent; ) {
        // What the server took so far is what a refusal of the next one goes back to.
        replace(result.data);
        sent = next;
        result = await send(sent);
        next = wantedNow.current.get(library.id);
      }
      wantedNow.current.delete(library.id);
      setWanted(new Map(wantedNow.current));
      if (result.ok) {
        const { name } = result.data;
        replace(result.data);
        setStatuses((current) => ({
          ...current,
          [library.id]: enabledStatusText(intl, name, sent),
        }));
        return;
      }
      const failure = result.error;
      setFailures((current) => ({ ...current, [library.id]: { error: failure, enabled: sent } }));
      if (result.error.kind !== 'network' && result.error.code === 'not_found') {
        void libraries.refresh();
      }
    },
    [api, intl, libraries, replace],
  );

  const closeFailure = useCallback((library: Library) => {
    setFailures((current) => withoutKey(current, library.id));
  }, []);

  const createButton = (
    <Button variant="primary" onPress={() => actions.onCreate?.()}>
      <PlusIcon />
      {intl.formatMessage({ id: 'admin.libraries.create' })}
    </Button>
  );

  const rowDetail = (library: Library): ReactNode => {
    const failure = failures[library.id];
    return failure ? (
      <RowFailureAlert
        library={library}
        failure={failure}
        onToggle={(target, enabled) => void toggle(target, enabled)}
        onClose={() => closeFailure(library)}
      />
    ) : null;
  };

  const rowAction = (id: string, library: Library) => {
    if (id === 'edit') actions.onEdit?.(library);
    else if (id === 'browse') actions.onBrowse?.(library);
    else if (id === 'publish') actions.onPublish?.(library);
    else if (id === 'unpublish') actions.onUnpublish?.(library);
    else if (id === 'delete') actions.onDelete?.(library);
  };

  const rowSetting = (read: Library): ReactNode => {
    const library = { ...read, enabled: wanted.get(read.id) ?? read.enabled };
    const isUnreadable = library.availability === 'unavailable' && library.enabled !== false;
    return (
      <SettingRow
        key={library.id}
        lead={<LibraryLead library={library} />}
        title={
          <span data-library-id={library.id} data-focus-target tabIndex={-1} className={libraryStyles.name}>
            {library.name}
          </span>
        }
        to={`/libraries/${library.id}`}
        tone={library.enabled === false ? 'quiet' : undefined}
        note={
          <>
            <span className={libraryStyles.state} data-bad={isUnreadable ? '' : undefined}>
              {libraryStateText(intl, library)}
            </span>
            {library.rootPath && !library.serverCreated ? <PathLine path={library.rootPath} /> : null}
          </>
        }
        end={
          <span className={libraryStyles.enabledCell}>
            <Switch
              label={intl.formatMessage({ id: 'admin.libraries.enabledSwitch' }, { name: library.name })}
              hideLabel
              isSelected={library.enabled !== false}
              onChange={(next) => void toggle(library, next)}
            />
            <span className={hidden.visuallyHidden} role="status" data-testid="enabled-status">
              {statuses[library.id]}
            </span>
          </span>
        }
        menu={{
          label: intl.formatMessage({ id: 'admin.libraries.moreActions' }, { name: library.name }),
          triggerProps: { 'data-library-actions': true },
          items: [
            { id: 'edit', label: intl.formatMessage({ id: 'common.action.edit' }) },
            { id: 'browse', label: intl.formatMessage({ id: 'admin.libraries.browse' }) },
            library.published
              ? { id: 'unpublish', label: intl.formatMessage({ id: 'admin.libraries.unpublish' }) }
              : { id: 'publish', label: intl.formatMessage({ id: 'admin.libraries.publish' }) },
            {
              id: 'delete',
              label: intl.formatMessage({ id: 'common.action.delete' }),
              icon: <TrashIcon size="sm" aria-hidden="true" />,
              destructive: true,
              separatorBefore: true,
            },
          ],
          onAction: (id) => rowAction(id, library),
        }}
        below={rowDetail(library)}
      />
    );
  };

  let body: ReactNode = null;
  if (items && !isReaderProjection) {
    body =
      items.length === 0 ? (
        <EmptyState
          icon={<EntityIcon kind="library" size="lg" />}
          title={intl.formatMessage({ id: 'admin.libraries.emptyTitle' })}
          body={intl.formatMessage({ id: 'admin.libraries.emptyBody' })}
          action={{
            label: intl.formatMessage({ id: 'admin.libraries.create' }),
            onPress: () => actions.onCreate?.(),
          }}
        />
      ) : (
        <>
          <p className={hidden.visuallyHidden}>
            {intl.formatMessage({ id: 'admin.libraries.count' }, { count: items.length })}
          </p>
          <SectionPane aria-label={intl.formatMessage({ id: 'admin.libraries.listLabel' })}>
            <SettingRows label={intl.formatMessage({ id: 'admin.libraries.listLabel' })}>
              {items.map(rowSetting)}
            </SettingRows>
          </SectionPane>
        </>
      );
  }

  return (
    <AdminFrame current="libraries" action={createButton}>
      {libraries.isLoading || isReaderProjection ? (
        <SkeletonList
          statusText={intl.formatMessage({ id: 'admin.libraries.loading' })}
          slowMessage={intl.formatMessage({ id: 'admin.libraries.slow' })}
          onRetry={() => void libraries.reload()}
        />
      ) : libraries.error ? (
        <AdminErrorAlert error={libraries.error} onRetry={() => void libraries.reload()} />
      ) : (
        <>
          {live.failure ? <AdminErrorAlert error={live.failure} onRetry={live.retry} /> : null}
          {body}
        </>
      )}
      {renderDialogs ? renderDialogs({ refresh: libraries.refresh, replace, libraries: items ?? [], add, remove }) : null}
    </AdminFrame>
  );
}
