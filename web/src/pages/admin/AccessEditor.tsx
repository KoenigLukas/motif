import { useFocusHelpers } from '../../hooks/useFocusHelpers';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useIntl, type IntlShape } from 'react-intl';
import {
  type ApiResult,
  callApi,
  type EntitySymbol,
  type Grant,
  type GrantsByKind,
  noClient,
  type Speaker,
  type UserRights,
} from '../../api';
import { useSession } from '../../session/SessionContext';
import {
  Alert,
  Button,
  Checkbox,
  ConfirmDialog,
  EntityIcon,
  SearchField,
  Segments,
  SkeletonList,
  useToast,
  type AccessChange,
  type AccessValue,
  type EntityKind,
} from '../../components';
import {
  apiErrorTexts,
  catalogueMessage,
  normalizeNetworkError,
  type NormalizedApiError,
} from '../../errors';
import type { ResourceType } from '../../live';
import { errorTextFor } from '../shared/errorText';
import { viaRightsText, viaSource } from '../shared/rights';
import { useLiveRead } from '../../hooks/useLiveRead';
import { useResource, type RefreshResult } from '../../hooks/useResource';
import hidden from '../../components/visuallyHidden.module.css';
import styles from './AccessEditor.module.css';
import { AccessTable, AccessTableRow, type AccessSource } from './AccessTable';
import {
  ACCESS_KINDS,
  KIND_TEXT,
  kindText,
  NO_ACCESS,
  accessChangedMeanwhileText,
  accessUnsavedStatus,
  confirmationParagraphs,
  goneItemsText,
  grantMap,
  hintText,
  sameAccess,
  saveTitle,
  notSavedToast,
  savedToast,
  speakerCountText,
  type AccessKind,
  type AccessOwner,
  type LostAccess,
} from './accessText';
import { AdminErrorAlert, adminText } from './adminShared';
import { useLateNotice } from '../shared/useLateNotice';

/** The entity icon that leads a row of each kind (FEAT-105). */
const ROW_ICON: Record<AccessKind, EntityKind> = {
  speakers: 'speaker',
  rooms: 'room',
  'speaker-groups': 'speakerGroup',
  libraries: 'library',
};

/** The page of an item; a library has none that belongs here. */
const ROW_PATH: Record<AccessKind, string | null> = {
  speakers: '/speakers',
  rooms: '/rooms',
  'speaker-groups': '/speaker-groups',
  libraries: null,
};

/** More rows than this get a search field and the filter; fewer are seen at once. */
const TOOLS_FROM = 6;

export interface AccessEditorProps {
  /** The user (direct grants) or user group whose grants are edited. */
  readonly owner: AccessOwner;
  /** The stored grants as last read: the baseline. A live re-read moves only the baseline (P1). */
  readonly grants: GrantsByKind;
  /** A user's effective rights and groups: the rows then also show what comes from elsewhere (ER-2), and link to the item. */
  readonly origins?: AccessOrigins;
  /** Silent re-read of the owner (after a refusal, so the screen shows the truth). */
  readonly reload: () => Promise<RefreshResult<unknown>>;
  /** The server-confirmed set of one kind returned by a save: the owner shows it. */
  readonly onSaved: (kind: AccessKind, grants: Grant[]) => void;
  /** The owner is gone (404): the page turns into "Page not found". */
  readonly onGone: () => void;
  /** True while any section holds unsaved edits (for a leave guard). */
  readonly onDirtyChange?: (dirty: boolean) => void;
}

export interface AccessOrigins {
  readonly rights: UserRights;
  /** Names of the user's groups by ID. */
  readonly userGroupNames: ReadonlyMap<string, string>;
}

/**
 * The shared access editor (CD4 GE-1 to GE-8), the content of the pane "May use": a segment per kind (Speakers,
 * Rooms, Speaker groups, Libraries), each a replace-all grant set with its own search, edits and Save. Every kind
 * stays mounted, so its edits survive a look at another one; its segment carries a mark then.
 * GE-9 (no editor for an administrator account) is the owner page's choice.
 */
export function AccessEditor({ owner, grants, origins, reload, onSaved, onGone, onDirtyChange }: AccessEditorProps) {
  const intl = useIntl();
  const [dirtyKinds, setDirtyKinds] = useState<ReadonlySet<AccessKind>>(new Set());
  const anyDirty = dirtyKinds.size > 0;
  const [chosen, setChosen] = useState<AccessKind>('speakers');
  const onDirtyRef = useRef(onDirtyChange);
  useEffect(() => {
    onDirtyRef.current = onDirtyChange;
  });
  useEffect(() => {
    onDirtyRef.current?.(anyDirty);
    // An unmounted editor (the page turned into "Page not found") holds no edits.
    return () => onDirtyRef.current?.(false);
  }, [anyDirty]);

  const setKindDirty = useCallback((kind: AccessKind, dirty: boolean) => {
    setDirtyKinds((current) => {
      if (current.has(kind) === dirty) {
        return current;
      }
      const next = new Set(current);
      if (dirty) {
        next.add(kind);
      } else {
        next.delete(kind);
      }
      return next;
    });
  }, []);

  // E9: an unknown-item refusal in one section re-reads the item lists of all three sections.
  const listReaders = useRef(new Map<AccessKind, () => Promise<unknown>>());
  const registerListReader = useCallback((kind: AccessKind, read: () => Promise<unknown>) => {
    listReaders.current.set(kind, read);
    return () => {
      listReaders.current.delete(kind);
    };
  }, []);
  const reloadAllLists = useCallback(async () => {
    await Promise.all([...listReaders.current.values()].map((read) => read()));
  }, []);

  return (
    <div className={styles.editor}>
      <Segments
        wraps
        label={intl.formatMessage({ id: 'admin.access.kindLabel' })}
        value={chosen}
        onChange={setChosen}
        options={ACCESS_KINDS.map((kind) => ({
          value: kind,
          label: (
            <>
              {kindText(intl, kind, 'title')}
              {dirtyKinds.has(kind) ? (
                <>
                  <span className={hidden.visuallyHidden}>{`, ${intl.formatMessage({ id: 'admin.access.kindUnsaved' })}`}</span>
                  <span className={styles.dot} aria-hidden="true" />
                </>
              ) : null}
            </>
          ),
        }))}
      />
      {ACCESS_KINDS.map((kind) => (
        <AccessSection
          key={kind}
          kind={kind}
          isShown={kind === chosen}
          owner={owner}
          stored={grants[KIND_TEXT[kind].key]}
          origins={origins}
          reload={reload}
          onSaved={onSaved}
          onGone={onGone}
          onDirtyChange={setKindDirty}
          registerListReader={registerListReader}
          reloadAllLists={reloadAllLists}
        />
      ))}
    </div>
  );
}

interface Item {
  readonly id: string;
  readonly name: string;
  readonly secondary?: string;
  /** A listed room's or group's symbol (ADR 0118); `undefined` for every other row. */
  readonly symbol?: EntitySymbol | null;
}

const LIVE_TYPE: Record<AccessKind, ResourceType> = {
  speakers: 'speaker',
  rooms: 'room',
  'speaker-groups': 'speakerGroup',
  libraries: 'library',
};

function speakerSecondary(intl: IntlShape, speaker: Speaker): string | undefined {
  const assignment = speaker.roomAssignment;
  if (assignment.state === 'assigned') {
    return intl.formatMessage({ id: 'admin.access.speakerRoom' }, { name: assignment.room.name });
  }
  return assignment.state === 'none'
    ? intl.formatMessage({ id: 'admin.access.speakerNoRoom' })
    : undefined;
}

interface SavePlan {
  readonly grants: Grant[];
  readonly paragraphs: string[];
}

interface Failure {
  readonly title: string;
  readonly body?: string;
  readonly details?: string;
  readonly kind: 'gone' | 'retry' | 'plain';
}

interface AccessSectionProps {
  readonly kind: AccessKind;
  /** Its segment is chosen. */
  readonly isShown: boolean;
  readonly owner: AccessOwner;
  readonly stored: readonly Grant[];
  readonly origins?: AccessOrigins;
  readonly reload: () => Promise<RefreshResult<unknown>>;
  readonly onSaved: (kind: AccessKind, grants: Grant[]) => void;
  readonly onGone: () => void;
  readonly onDirtyChange: (kind: AccessKind, dirty: boolean) => void;
  /** Makes this section's item list readable by `reloadAllLists`; returns the unregister. */
  readonly registerListReader: (kind: AccessKind, read: () => Promise<unknown>) => () => void;
  /** Re-reads the item lists of every section (E9). */
  readonly reloadAllLists: () => Promise<void>;
}

function AccessSection({
  kind,
  isShown,
  owner,
  stored,
  origins,
  reload,
  onSaved,
  onGone,
  onDirtyChange,
  registerListReader,
  reloadAllLists,
}: AccessSectionProps) {
  const { api, refreshMe } = useSession();
  const intl = useIntl();
  const { addToast, dismissToast } = useToast();
  const late = useLateNotice();
  const text = KIND_TEXT[kind];
  const kinds = kindText(intl, kind, 'plural');
  const headingRef = useRef<HTMLHeadingElement>(null);
  const { focusSoon } = useFocusHelpers();
  const headingId = `access-${owner.type}-${kind}-heading`;

  const list = useResource<readonly Item[]>(async (signal) => {
    if (!api) {
      return noClient();
    }
    if (kind === 'speakers') {
      const result = await callApi(() => api.client.GET('/speakers', { signal }));
      return result.ok
        ? {
            ok: true,
            status: result.status,
            data: result.data.items.map((speaker) => ({
              id: speaker.id,
              name: speaker.name,
              secondary: speakerSecondary(intl, speaker),
            })),
          }
        : result;
    }
    if (kind === 'libraries') {
      const result = await callApi(() => api.client.GET('/libraries', { signal }));
      return result.ok
        ? {
            ok: true,
            status: result.status,
            data: result.data.items.map((library) => ({
              id: library.id,
              name: library.name,
              secondary: intl.formatMessage(
                { id: 'admin.access.libraryMeta' },
                {
                  kind: intl.formatMessage({
                    id: library.kind === 'nas_mount' ? 'admin.libraries.kindNas' : 'admin.libraries.kindFolder',
                  }),
                  state: intl.formatMessage({
                    id: library.published ? 'admin.libraries.published' : 'admin.libraries.unpublished',
                  }),
                },
              ),
            })),
          }
        : result;
    }
    const result =
      kind === 'rooms'
        ? await callApi(() => api.client.GET('/rooms', { signal }))
        : await callApi(() => api.client.GET('/speaker-groups', { signal }));
    return result.ok
      ? {
          ok: true,
          status: result.status,
          data: result.data.items.map((item) => ({
            id: item.id,
            name: item.name,
            secondary: speakerCountText(intl, item.members.length),
            symbol: item.symbol ?? null,
          })),
        }
      : result;
  });
  // Live updates: renamed items change in the rows, deleted ones drop out (CD4 "Live updates").
  useLiveRead({ resourceTypes: [LIVE_TYPE[kind]], read: list.refresh });
  useEffect(() => registerListReader(kind, list.refresh), [registerListReader, kind, list.refresh]);

  const items = list.state.status === 'ready' ? list.state.data : null;
  const itemIds = useMemo(() => new Set((items ?? []).map((item) => item.id)), [items]);
  const baseline = useMemo(() => grantMap(stored), [stored]);

  const [edits, setEdits] = useState<ReadonlyMap<string, AccessValue>>(new Map());
  // The stored set when the edits began: "changed meanwhile" is measured against it (E12, GE-7).
  const [snapshot, setSnapshot] = useState<ReadonlyMap<string, AccessValue> | null>(null);
  const [note, setNote] = useState('');
  const [isSaving, setIsSaving] = useState(false);
  const [plan, setPlan] = useState<SavePlan | null>(null);
  const [isDiscarding, setIsDiscarding] = useState(false);
  const [failure, setFailure] = useState<Failure | null>(null);
  const failureToastId = `access-failed-${owner.type}-${owner.id}-${kind}`;
  const isShownRef = useRef(isShown);
  useEffect(() => {
    isShownRef.current = isShown;
  }, [isShown]);
  const [search, setSearch] = useState('');
  const [onlyGranted, setOnlyGranted] = useState(false);
  // Rows shown when the filter was turned on stay visible until it is toggled (GE-4).
  const [pinned, setPinned] = useState<ReadonlySet<string>>(new Set());

  // Edits that still differ from the stored set and name an item that still exists (or a stored
  // one drawn as "Unknown item"). Edits of items deleted meanwhile drop out (live updates, E9).
  const effective = useMemo(() => {
    const kept = new Map<string, AccessValue>();
    let dropped = 0;
    for (const [id, value] of edits) {
      if (items !== null && !itemIds.has(id) && !baseline.has(id)) {
        dropped += 1;
        continue;
      }
      if (!sameAccess(value, baseline.get(id) ?? NO_ACCESS)) {
        kept.set(id, value);
      }
    }
    return { kept, dropped };
  }, [edits, items, itemIds, baseline]);
  const effEdits = effective.kept;
  const dirty = effEdits.size > 0;

  useEffect(() => {
    onDirtyChange(kind, dirty);
  }, [kind, dirty, onDirtyChange]);

  const valueOf = (id: string): AccessValue => effEdits.get(id) ?? baseline.get(id) ?? NO_ACCESS;

  const changedByOthers = dirty && snapshot !== null && !sameMap(snapshot, baseline);

  let added = 0;
  let changed = 0;
  let removed = 0;
  for (const [id, value] of effEdits) {
    const before = baseline.get(id) ?? NO_ACCESS;
    if (!before.play) {
      added += 1;
    } else if (!value.play) {
      removed += 1;
    } else {
      changed += 1;
    }
  }

  const nameOf = (id: string) => (items ?? []).find((item) => item.id === id)?.name ?? intl.formatMessage({ id: 'admin.access.unknownItem' });

  const clearEdits = () => {
    setEdits(new Map());
    setSnapshot(null);
    setNote('');
    setFailure(null);
  };

  const changeRow = (item: Item, change: AccessChange) => {
    if (!dirty) {
      setSnapshot(baseline);
    }
    setEdits((current) => {
      const next = new Map(current);
      next.set(item.id, change.value);
      return next;
    });
    setNote(
      change.manageCleared
        ? intl.formatMessage({ id: 'admin.access.manageCleared' }, { name: item.name })
        : '',
    );
  };

  /** What every refusal does: the owner is read again, the edits stay (E7). True when it is gone. */
  async function refused(error: NormalizedApiError): Promise<boolean> {
    if (error.kind !== 'network' && error.code === 'forbidden') {
      void refreshMe();
    }
    const again = await reload();
    return !again.ok && again.error.code === 'not_found';
  }

  function goneFailure(details?: string): Failure {
    return owner.type === 'user'
      ? { title: adminText(intl, 'userGone'), details, kind: 'gone' }
      : {
          title: catalogueMessage(intl, 'not_found'),
          body: intl.formatMessage({ id: 'admin.access.goToUserGroups' }),
          details,
          kind: 'gone',
        };
  }

  /**
   * The failure stands in this section. While another kind is shown, or the page is gone, nobody sees it there:
   * a toast that names the kind tells it too, so nobody believes a right was taken away when it was not.
   */
  function showFailure(next: Failure) {
    setFailure(next);
    if (!isShownRef.current || !late.isHere()) {
      late.tell({ id: failureToastId, variant: 'danger', title: notSavedToast(intl, kind, owner), body: next.title });
    }
  }

  async function handleFailure(error: NormalizedApiError) {
    const code = error.kind === 'network' ? null : error.code;
    const details = apiErrorTexts(intl, error).detailsText ?? undefined;
    if (code === 'not_found') {
      showFailure(goneFailure(details));
      return;
    }
    if (code === 'validation_failed') {
      // E9: an item no longer exists. The three item lists and the owner are read again; edits of
      // items that are gone drop out, the rest stays. Nothing was changed.
      await reloadAllLists();
      const isGone = await refused(error);
      showFailure(
        isGone
          ? goneFailure()
          : {
              title:
                intl.formatMessage({ id: 'admin.access.itemGone' }),
              details,
              kind: 'plain',
            },
      );
      return;
    }
    const isGone = await refused(error);
    // E3: a refused save stays a permission refusal whatever the re-read answers (a demoted
    // administrator's getUserRights re-read answers 404).
    if (code === 'forbidden') {
      showFailure({ title: errorTextFor(intl, error), details, kind: 'plain' });
      return;
    }
    if (isGone) {
      showFailure(goneFailure());
      return;
    }
    // E7: the "shown as it was last read" line belongs in the Details, after the error's own text.
    showFailure({
      title: errorTextFor(intl, error),
      details: [details, intl.formatMessage({ id: 'admin.access.lastRead' }, { name: owner.name })]
        .filter((part) => part !== undefined && part !== '')
        .join(' '),
      kind: 'retry',
    });
  }

  async function readFresh(): Promise<ApiResult<{ grants: readonly Grant[]; isAdmin: boolean }>> {
    if (!api) {
      return noClient();
    }
    if (owner.type === 'user') {
      const result = await callApi(() =>
        api.client.GET('/users/{userId}/rights', { params: { path: { userId: owner.id } } }),
      );
      return result.ok
        ? { ok: true, status: result.status, data: { grants: result.data.direct[text.key], isAdmin: result.data.isAdmin } }
        : result;
    }
    const result = await callApi(() =>
      api.client.GET('/user-groups/{userGroupId}', { params: { path: { userGroupId: owner.id } } }),
    );
    return result.ok ? { ok: true, status: result.status, data: { grants: result.data.grants[text.key], isAdmin: false } } : result;
  }

  async function send(body: Grant[]) {
    if (!api) {
      await handleFailure(normalizeNetworkError());
      return;
    }
    setIsSaving(true);
    const result =
      owner.type === 'user'
        ? await callApi(() =>
            api.client.PUT('/users/{userId}/grants/{itemKind}', {
              params: { path: { userId: owner.id, itemKind: kind } },
              body: { grants: body },
            }),
          )
        : await callApi(() =>
            api.client.PUT('/user-groups/{userGroupId}/grants/{itemKind}', {
              params: { path: { userGroupId: owner.id, itemKind: kind } },
              body: { grants: body },
            }),
          );
    setPlan(null);
    if (result.ok) {
      setIsSaving(false);
      clearEdits();
      onSaved(kind, result.data.grants);
      addToast({ variant: 'success', title: savedToast(intl, kind, owner) });
      focusSoon(() => headingRef.current);
      return;
    }
    await handleFailure(result.error);
    setIsSaving(false);
  }

  /** GE-7: a fresh read first; the edits are applied on top of the fresh set of this kind. */
  async function save() {
    if (!api || isSaving || !dirty) {
      return;
    }
    setIsSaving(true);
    setFailure(null);
    dismissToast(failureToastId);
    const fresh = await readFresh();
    if (!fresh.ok) {
      await handleFailure(fresh.error);
      setIsSaving(false);
      return;
    }
    if (fresh.data.isAdmin) {
      // E14: the account became an administrator; the page swaps the editor for GE-9.
      await reload();
      setIsSaving(false);
      return;
    }
    const freshMap = grantMap(fresh.data.grants);
    const result = new Map(freshMap);
    for (const [id, value] of effEdits) {
      if (value.play) {
        result.set(id, value);
      } else {
        result.delete(id);
      }
    }
    // One entry per item: the list's order first, then stored items the list does not hold.
    const order = [...(items ?? []).map((item) => item.id), ...freshMap.keys(), ...result.keys()];
    const seen = new Set<string>();
    const body: Grant[] = [];
    for (const id of order) {
      const value = result.get(id);
      if (value && !seen.has(id)) {
        seen.add(id);
        body.push({ itemId: id, manage: value.manage });
      }
    }

    const lost: LostAccess[] = [];
    for (const [id, before] of freshMap) {
      const after = result.get(id) ?? NO_ACCESS;
      if (!after.play) {
        lost.push({ name: nameOf(id), lost: before.manage ? 'both' : 'play' });
      } else if (before.manage && !after.manage) {
        lost.push({ name: nameOf(id), lost: 'manage' });
      }
    }

    const before = snapshot ?? baseline;
    const addedByOthers: string[] = [];
    const changedByOthersNames: string[] = [];
    const removedByOthers: string[] = [];
    for (const [id, value] of freshMap) {
      const was = before.get(id);
      if (!was) {
        addedByOthers.push(nameOf(id));
      } else if (!sameAccess(was, value)) {
        changedByOthersNames.push(nameOf(id));
      }
    }
    for (const id of before.keys()) {
      if (!freshMap.has(id)) {
        removedByOthers.push(nameOf(id));
      }
    }
    const changedText = accessChangedMeanwhileText(intl, addedByOthers, changedByOthersNames, removedByOthers);
    const resultIsEmpty = body.length === 0;

    if (lost.length > 0 || changedText !== null || resultIsEmpty) {
      setIsSaving(false);
      setPlan({
        grants: body,
        paragraphs: confirmationParagraphs(intl, kind, owner, lost, resultIsEmpty, changedText),
      });
      return;
    }
    await send(body);
  }

  // Rows: the list in the server's order, then stored grants of items the list does not hold (GE-2, E11).
  const listRows: readonly Item[] = items ?? [];
  const unknownRows: Item[] =
    items === null
      ? []
      : [...baseline.keys()]
          .filter((id) => !itemIds.has(id))
          .map((id) => ({ id, name: intl.formatMessage({ id: 'admin.access.unknownItem' }),
            secondary: intl.formatMessage({ id: 'admin.access.notInList' }),
          }));
  const allRows = [...listRows, ...unknownRows];
  const query = search.trim().toLowerCase();
  // Where the saved access to each item comes from, the direct grant among it (ER-2).
  const sources = useMemo(() => {
    const byItem = new Map<string, readonly AccessSource[]>();
    for (const right of origins?.rights.effective[text.key] ?? []) {
      byItem.set(
        right.itemId,
        right.via.map((via) => ({
          ...viaSource(via, origins!.rights, origins!.userGroupNames),
          rights: viaRightsText(intl, via),
          play: via.use,
          manage: via.manage,
        })),
      );
    }
    return byItem;
  }, [origins, text.key, intl]);
  const hasAccess = (id: string) => valueOf(id).play || (sources.get(id)?.some((source) => source.kind !== 'direct') ?? false);
  const visibleRows = allRows.filter(
    (row) =>
      (!onlyGranted || hasAccess(row.id) || pinned.has(row.id)) &&
      (query === '' || row.name.toLowerCase().includes(query)),
  );
  const grantedCount = listRows.filter((row) => hasAccess(row.id)).length;
  const kindTitle = kindText(intl, kind, 'title');
  const title =
    items === null
      ? kindTitle
      : intl.formatMessage(
          { id: 'admin.access.sectionCount' },
          { title: kindTitle, granted: grantedCount, total: listRows.length },
        );
  const hasNoItems = items !== null && allRows.length === 0;
  const hasTools = allRows.length >= TOOLS_FROM || onlyGranted || query !== '';

  const statusParts: string[] = [];
  if (dirty) {
    statusParts.push(accessUnsavedStatus(intl, added, changed, removed));
  }
  if (note) {
    statusParts.push(note);
  }
  if (effective.dropped > 0) {
    statusParts.push(goneItemsText(intl, effective.dropped));
  }

  const toggleFilter = (checked: boolean) => {
    setOnlyGranted(checked);
    setPinned(checked ? new Set(allRows.filter((row) => hasAccess(row.id)).map((row) => row.id)) : new Set());
  };

  return (
    <section className={styles.section} aria-labelledby={headingId} hidden={!isShown}>
      <h3 id={headingId} ref={headingRef} tabIndex={-1} className={styles.sectionTitle}>
        {title}
      </h3>
      {failure ? (
        <Alert
          variant="danger"
          title={failure.title}
          body={failure.body}
          details={failure.details}
          action={
            failure.kind === 'gone'
              ? { label: intl.formatMessage({ id: 'common.action.close' }), onPress: onGone }
              : failure.kind === 'retry'
                ? { label: intl.formatMessage({ id: 'common.action.retry' }), onPress: () => void save() }
                : undefined
          }
        />
      ) : null}
      {changedByOthers ? (
        <Alert
          variant="warning"
          title={intl.formatMessage({ id: 'admin.access.changedByOthers' })}
          action={{ label: intl.formatMessage({ id: 'admin.access.showNew' }), onPress: clearEdits }}
        />
      ) : null}

      {list.state.status === 'error' ? (
        <AdminErrorAlert error={list.state.error} onRetry={list.retry} />
      ) : items === null ? (
        <SkeletonList
          statusText={intl.formatMessage({ id: 'admin.access.loading' }, { kinds })}
          slowMessage={intl.formatMessage({ id: 'admin.access.slow' }, { kinds })}
          rows={1}
          onRetry={list.retry}
        />
      ) : hasNoItems ? (
        <p className={styles.muted}>{intl.formatMessage({ id: 'admin.access.noItems' }, { kinds })}</p>
      ) : (
        <>
          {hasTools ? (
          <div className={styles.tools}>
            <SearchField
              label={intl.formatMessage({ id: 'admin.access.search' }, { kinds })}
              value={search}
              onChange={setSearch}
              status={
                query === ''
                  ? undefined
                  : intl.formatMessage(
                      { id: 'admin.access.searchStatus' },
                      { shown: visibleRows.length, total: allRows.length, kind: text.key },
                    )
              }
            />
            <Checkbox className={styles.check} isSelected={onlyGranted} onChange={toggleFilter}>
              {intl.formatMessage({ id: 'admin.access.onlyGranted' })}
            </Checkbox>
          </div>
          ) : null}
          {visibleRows.length === 0 ? (
            query !== '' ? (
              <div className={styles.actions}>
                <p className={styles.muted}>
                  {intl.formatMessage(
                    { id: 'admin.access.noMatch' },
                    { kind: text.key, query: search.trim() },
                  )}
                </p>
                <Button variant="secondary" onPress={() => setSearch('')}>
                  {intl.formatMessage({ id: 'admin.access.clearSearch' })}
                </Button>
              </div>
            ) : (
              <p className={styles.muted}>{intl.formatMessage({ id: 'admin.access.noneGranted' })}</p>
            )
          ) : (
            <AccessTable
              caption={intl.formatMessage({ id: 'admin.access.caption' }, { kinds })}
              itemHeader={kindText(intl, kind, 'itemHeader')}
            >
              {visibleRows.map((row) => (
                <AccessTableRow
                  key={row.id}
                  name={row.name}
                  href={origins && ROW_PATH[kind] && itemIds.has(row.id) ? `${ROW_PATH[kind]}/${row.id}` : undefined}
                  secondary={row.secondary}
                  leading={<EntityIcon kind={ROW_ICON[kind]} size="sm" entity={row.symbol === undefined ? undefined : row} />}
                  value={valueOf(row.id)}
                  isUnsaved={effEdits.has(row.id)}
                  isDisabled={isSaving}
                  onChange={(change) => changeRow(row, change)}
                  sources={sources.get(row.id)}
                />
              ))}
            </AccessTable>
          )}
          <p className={styles.hint}>{hintText(intl, kind, owner)}</p>
        </>
      )}

      <p role="status" className={styles.status}>
        {isSaving ? intl.formatMessage({ id: 'admin.access.saving' }) : statusParts.join(' ')}
      </p>
      {dirty ? (
        <div className={styles.actions}>
          <Button variant="primary" isPending={isSaving} isDisabled={isSaving} onPress={() => void save()}>
            {isSaving ? intl.formatMessage({ id: 'admin.access.saving' }) : kindText(intl, kind, 'save')}
          </Button>
          <Button variant="secondary" isDisabled={isSaving} onPress={() => setIsDiscarding(true)}>
            {intl.formatMessage({ id: 'admin.access.discard' })}
          </Button>
        </div>
      ) : null}

      {plan ? (
        <ConfirmDialog
          isOpen
          title={saveTitle(intl, kind, owner)}
          description={
            <>
              {plan.paragraphs.map((paragraph) => (
                <p key={paragraph}>{paragraph}</p>
              ))}
            </>
          }
          confirmLabel={kindText(intl, kind, 'save')}
          confirmVariant="primary"
          isConfirming={isSaving}
          onConfirm={() => void send(plan.grants)}
          onCancel={() => setPlan(null)}
        />
      ) : null}
      {isDiscarding ? (
        <ConfirmDialog
          isOpen
          title={intl.formatMessage({ id: 'admin.access.discardTitle' })}
          description={intl.formatMessage({ id: 'admin.access.discardBody' }, { name: owner.name, kinds })}
          confirmLabel={intl.formatMessage({ id: 'admin.access.discard' })}
          cancelLabel={intl.formatMessage({ id: 'admin.access.keepEditing' })}
          onConfirm={() => {
            setIsDiscarding(false);
            clearEdits();
          }}
          onCancel={() => setIsDiscarding(false)}
        />
      ) : null}
    </section>
  );
}

function sameMap(a: ReadonlyMap<string, AccessValue>, b: ReadonlyMap<string, AccessValue>): boolean {
  if (a.size !== b.size) {
    return false;
  }
  for (const [id, value] of a) {
    const other = b.get(id);
    if (!other || !sameAccess(value, other)) {
      return false;
    }
  }
  return true;
}
