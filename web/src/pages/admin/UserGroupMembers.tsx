import { useFocusHelpers } from '../../hooks/useFocusHelpers';
import { useEffect, useMemo, useRef, useState } from 'react';
import { useIntl, type IntlShape } from 'react-intl';
import { type ApiResult, callApi, type UserGroupDetail, type UserRef } from '../../api';
import { useSession } from '../../session/SessionContext';
import {
  Alert,
  Avatar,
  Button,
  ConfirmDialog,
  EmptyState,
  EntityIcon,
  Link,
  RowMark,
  rowMarkClassName,
  rowMarkStrikeClassName,
  SectionPane,
  SettingRow,
  SettingRows,
  useToast,
} from '../../components';
import {
  apiErrorTexts,
  catalogueMessage,
  catalogueRecovery,
  normalizeNetworkError,
  type NormalizedApiError,
} from '../../errors';
import { errorTextFor } from '../shared/errorText';
import type { RefreshResult } from '../../hooks/useResource';
import { UserGroupMemberPicker } from './UserGroupMemberPicker';
import styles from './UserGroups.module.css';
import { changedMeanwhileText, removalText, unsavedStatus } from './userGroupText';

export interface UserGroupMembersProps {
  /** The group as last read (the baseline of the editor); a live re-read moves only the baseline. */
  readonly group: UserGroupDetail;
  /** Silent re-read of the group (after a refusal, so the screen shows the truth). */
  readonly reloadGroup: () => Promise<RefreshResult<UserGroupDetail>>;
  /** The server-confirmed group returned by the save: the owner shows it. */
  readonly onSaved: (group: UserGroupDetail) => void;
  /** The group is gone (404): the owner turns the page into "Page not found". */
  readonly onGone: () => void;
  /** True while the editor holds unsaved edits (for a leave guard). */
  readonly onDirtyChange?: (dirty: boolean) => void;
}

const HEADING_ID = 'user-group-members-heading';

interface MembersSavePlan {
  readonly userIds: readonly string[];
  readonly removedNames: readonly string[];
  readonly changedText: string | null;
}

interface MemberRow {
  readonly user: UserRef;
  readonly mark?: 'added' | 'removed';
}

interface MembersFailure {
  readonly title: string;
  readonly body?: string;
  readonly details?: string;
  readonly kind: 'gone' | 'retry' | 'plain';
}

function unknownUsersLine(intl: IntlShape, count: number): string {
  if (count === 0) {
    return intl.formatMessage({ id: 'admin.userGroups.members.checkAgain' });
  }
  return intl.formatMessage({ id: 'admin.userGroups.members.usersDropped' }, { count });
}

/**
 * Members of a user group as a replace-all editor (CD4 UD-4 to UD-8). It keeps the members as
 * read (the baseline) and a list of local edits, marks them "Added, not saved" and "Will be
 * removed, not saved", and sends baseline-plus-edits only after a fresh read of the group.
 */
export function UserGroupMembers({ group, reloadGroup, onSaved, onGone, onDirtyChange }: UserGroupMembersProps) {
  const { api, refreshMe } = useSession();
  const { addToast } = useToast();
  const intl = useIntl();
  const addButtonRef = useRef<HTMLButtonElement>(null);
  const [added, setAdded] = useState<readonly UserRef[]>([]);
  const [removed, setRemoved] = useState<readonly string[]>([]);
  // The members when the edits began: "changed meanwhile" is measured against it (E12, UD-7).
  const [snapshot, setSnapshot] = useState<readonly UserRef[] | null>(null);
  const [isPicking, setIsPicking] = useState(false);
  const [isSaving, setIsSaving] = useState(false);
  const [plan, setPlan] = useState<MembersSavePlan | null>(null);
  const [isDiscarding, setIsDiscarding] = useState(false);
  const [failure, setFailure] = useState<MembersFailure | null>(null);

  const members = group.members;
  const baselineIds = useMemo(() => new Set(members.map((member) => member.id)), [members]);
  // An edit that the stored set already satisfies (someone else did it) drops out.
  const effAdded = useMemo(() => added.filter((user) => !baselineIds.has(user.id)), [added, baselineIds]);
  const effRemoved = useMemo(
    () => removed.filter((id) => baselineIds.has(id)),
    [removed, baselineIds],
  );
  const dirty = effAdded.length > 0 || effRemoved.length > 0;
  const removedSet = new Set(effRemoved);
  const rowCount = members.length + effAdded.length;
  const onDirtyRef = useRef(onDirtyChange);
  useEffect(() => {
    onDirtyRef.current = onDirtyChange;
  });
  useEffect(() => {
    onDirtyRef.current?.(dirty);
    // An unmounted editor (the page turned into "Page not found") holds no edits.
    return () => onDirtyRef.current?.(false);
  }, [dirty]);

  const changedByOthers =
    dirty &&
    snapshot !== null &&
    (snapshot.length !== members.length || snapshot.some((user) => !baselineIds.has(user.id)));

  const excludedIds = useMemo(
    () => new Set([...baselineIds, ...effAdded.map((user) => user.id)]),
    [baselineIds, effAdded],
  );

  const begin = () => {
    if (!dirty) {
      setSnapshot(members);
    }
  };
  const clearEdits = () => {
    setAdded([]);
    setRemoved([]);
    setSnapshot(null);
    setFailure(null);
  };
  const { focusSoon } = useFocusHelpers();
  const focusAdd = () => focusSoon(() => addButtonRef.current);

  function fail(error: NormalizedApiError, retryable: boolean): MembersFailure {
    return {
      title: errorTextFor(intl, error),
      details: apiErrorTexts(intl, error).detailsText ?? undefined,
      kind: retryable ? 'retry' : 'plain',
    };
  }

  /** What every refusal does: the group is read again, the edits stay (E7). */
  async function refused(error: NormalizedApiError) {
    if (error.kind !== 'network' && error.code === 'forbidden') {
      void refreshMe();
    }
    const again = await reloadGroup();
    return !again.ok && again.error.code === 'not_found';
  }

  async function handleFailure(error: NormalizedApiError) {
    const code = error.kind === 'network' ? null : error.code;
    if (code === 'not_found') {
      setFailure({
        title: catalogueMessage(intl, 'not_found'),
        body: catalogueRecovery(intl, 'not_found') ?? undefined,
        details: apiErrorTexts(intl, error).detailsText ?? undefined,
        kind: 'gone',
      });
      return;
    }
    if (code === 'validation_failed') {
      // E6: a chosen user no longer exists. Read the users again; the unknown user leaves the edits.
      const users = api ? await callApi(() => api.client.GET('/users')) : null;
      let dropped = 0;
      if (users?.ok) {
        const known = new Set(users.data.items.map((user) => user.id));
        const gone = effAdded.filter((user) => !known.has(user.id));
        dropped = gone.length;
        if (dropped > 0) {
          setAdded((current) => current.filter((user) => known.has(user.id)));
        }
      }
      const goneGroup = await refused(error);
      setFailure(
        goneGroup
          ? {
              title: catalogueMessage(intl, 'not_found'),
              body: catalogueRecovery(intl, 'not_found') ?? undefined,
              kind: 'gone',
            }
          : {
              title: intl.formatMessage({ id: 'admin.userGroups.members.unknownUser' }),
              body: unknownUsersLine(intl, dropped),
              details: apiErrorTexts(intl, error).detailsText ?? undefined,
              kind: 'plain',
            },
      );
      return;
    }
    const goneGroup = await refused(error);
    if (goneGroup) {
      setFailure({
        title: catalogueMessage(intl, 'not_found'),
        body: catalogueRecovery(intl, 'not_found') ?? undefined,
        kind: 'gone',
      });
      return;
    }
    setFailure(fail(error, code !== 'forbidden'));
  }

  async function send(userIds: readonly string[]) {
    if (!api) {
      setFailure(fail(normalizeNetworkError(), true));
      return;
    }
    setIsSaving(true);
    const result: ApiResult<UserGroupDetail> = await callApi(() =>
      api.client.PUT('/user-groups/{userGroupId}/members', {
        params: { path: { userGroupId: group.id } },
        body: { userIds: [...userIds] },
      }),
    );
    if (result.ok) {
      setIsSaving(false);
      setPlan(null);
      clearEdits();
      onSaved(result.data);
      addToast({ variant: 'success', title: intl.formatMessage({ id: 'admin.userGroups.members.savedToast' }, { name: result.data.name }) });
      focusAdd();
      return;
    }
    setPlan(null);
    await handleFailure(result.error);
    setIsSaving(false);
  }

  /** UD-7: a fresh read first; the set sent is fresh members, minus the removed, plus the added. */
  async function save() {
    if (!api || isSaving || !dirty) {
      return;
    }
    setIsSaving(true);
    setFailure(null);
    const fresh = await callApi(() =>
      api.client.GET('/user-groups/{userGroupId}', { params: { path: { userGroupId: group.id } } }),
    );
    if (!fresh.ok) {
      await handleFailure(fresh.error);
      setIsSaving(false);
      return;
    }
    const freshMembers = fresh.data.members;
    const removing = new Set(effRemoved);
    const kept = freshMembers.filter((member) => !removing.has(member.id)).map((member) => member.id);
    const userIds = [...kept, ...effAdded.map((user) => user.id).filter((id) => !kept.includes(id))];
    const removedNames = freshMembers
      .filter((member) => removing.has(member.id))
      .map((member) => member.username);

    const before = snapshot ?? members;
    const beforeIds = new Set(before.map((user) => user.id));
    const freshIds = new Set(freshMembers.map((user) => user.id));
    const mine = new Set(effAdded.map((user) => user.id));
    const addedByOthers = freshMembers
      .filter((user) => !beforeIds.has(user.id) && !mine.has(user.id))
      .map((user) => user.username);
    const removedByOthers = before
      .filter((user) => !freshIds.has(user.id) && !removing.has(user.id))
      .map((user) => user.username);
    const changedText = changedMeanwhileText(intl, addedByOthers, removedByOthers);

    if (removedNames.length > 0 || changedText !== null) {
      setIsSaving(false);
      setPlan({ userIds, removedNames, changedText });
      return;
    }
    await send(userIds);
  }

  const removeRow = (user: UserRef) => {
    begin();
    if (baselineIds.has(user.id)) {
      setRemoved((current) => [...current, user.id]);
    } else {
      setAdded((current) => current.filter((entry) => entry.id !== user.id));
    }
  };

  const rows: MemberRow[] = [
    ...members.map((user) => ({ user, mark: removedSet.has(user.id) ? ('removed' as const) : undefined })),
    ...effAdded.map((user) => ({ user, mark: 'added' as const })),
  ];

  const addButton = (
    <Button
      ref={addButtonRef}
      variant="secondary"
      isDisabled={isSaving}
      onPress={() => setIsPicking(true)}
    >
      {intl.formatMessage({ id: 'admin.userGroups.members.add' })}
    </Button>
  );

  return (
    <SectionPane
      title={intl.formatMessage({ id: 'admin.userGroups.members.heading' }, { count: members.length })}
      headingId={HEADING_ID}
      tool={rowCount > 0 ? addButton : undefined}
    >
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
          title={intl.formatMessage({ id: 'admin.userGroups.members.changedByOthers' })}
          action={{ label: intl.formatMessage({ id: 'admin.userGroups.members.showNew' }), onPress: clearEdits }}
        />
      ) : null}

      {rowCount === 0 ? (
        <EmptyState
          icon={<EntityIcon kind="user" size="lg" />}
          title={intl.formatMessage({ id: 'admin.userGroups.members.empty' })}
          action={{ label: intl.formatMessage({ id: 'admin.userGroups.members.add' }), onPress: () => setIsPicking(true) }}
        />
      ) : (
        <SettingRows labelledBy={HEADING_ID}>
          {rows.map(({ user, mark }) => (
            <SettingRow
              key={user.id}
              className={rowMarkClassName(mark)}
              lead={<Avatar avatarKey={null} name={user.username} />}
              title={
                <Link variant="inline" href={`/admin/users/${user.id}`} className={styles.memberName}>
                  <span className={mark === 'removed' ? rowMarkStrikeClassName : undefined}>{user.username}</span>
                </Link>
              }
              note={mark ? <RowMark kind={mark} /> : undefined}
              end={
                mark === 'removed' ? (
                  <Button
                    variant="secondary"
                    aria-label={intl.formatMessage(
                      { id: 'admin.userGroups.members.undoAria' },
                      { user: user.username, group: group.name },
                    )}
                    isDisabled={isSaving}
                    onPress={() => setRemoved((current) => current.filter((id) => id !== user.id))}
                  >
                    {intl.formatMessage({ id: 'admin.userGroups.members.undo' })}
                  </Button>
                ) : (
                  <Button
                    variant="secondary"
                    aria-label={intl.formatMessage(
                      { id: 'admin.userGroups.members.removeAria' },
                      { user: user.username, group: group.name },
                    )}
                    isDisabled={isSaving}
                    onPress={() => removeRow(user)}
                  >
                    {intl.formatMessage({ id: 'common.action.remove' })}
                  </Button>
                )
              }
            />
          ))}
        </SettingRows>
      )}

      <p role="status" className={styles.status}>
        {isSaving
          ? intl.formatMessage({ id: 'admin.userGroups.members.saving' })
          : dirty
            ? unsavedStatus(intl, effAdded.length, effRemoved.length)
            : ''}
      </p>
      {dirty ? (
        <div className={styles.actions}>
          <Button variant="primary" isPending={isSaving} isDisabled={isSaving} onPress={() => void save()}>
            {intl.formatMessage({ id: isSaving ? 'admin.userGroups.members.saving' : 'admin.userGroups.members.save' })}
          </Button>
          <Button variant="secondary" isDisabled={isSaving} onPress={() => setIsDiscarding(true)}>
            {intl.formatMessage({ id: 'admin.userGroups.members.discard' })}
          </Button>
        </div>
      ) : null}

      {isPicking ? (
        <UserGroupMemberPicker
          groupName={group.name}
          excludedIds={excludedIds}
          onClose={() => {
            setIsPicking(false);
            focusAdd();
          }}
          onAdd={(users) => {
            begin();
            setAdded((current) => [...current, ...users]);
            setIsPicking(false);
            focusAdd();
          }}
        />
      ) : null}
      {plan ? (
        <ConfirmDialog
          isOpen
          title={intl.formatMessage({ id: 'admin.userGroups.members.saveTitle' }, { name: group.name })}
          description={
            <>
              {plan.removedNames.length > 0 ? (
                <p>
                  {removalText(
                    intl,
                    plan.removedNames,
                    group.name,
                    plan.userIds.length,
                  )}
                </p>
              ) : null}
              {plan.changedText ? <p>{plan.changedText}</p> : null}
            </>
          }
          confirmLabel={intl.formatMessage({ id: 'admin.userGroups.members.save' })}
          confirmVariant="primary"
          isConfirming={isSaving}
          onConfirm={() => void send(plan.userIds)}
          onCancel={() => setPlan(null)}
        />
      ) : null}
      {isDiscarding ? (
        <ConfirmDialog
          isOpen
          title={intl.formatMessage({ id: 'admin.userGroups.members.discardTitle' })}
          description={intl.formatMessage(
            { id: 'admin.userGroups.members.discardBody' },
            { name: group.name },
          )}
          confirmLabel={intl.formatMessage({ id: 'admin.userGroups.members.discard' })}
          cancelLabel={intl.formatMessage({ id: 'admin.userGroups.members.keepEditing' })}
          onConfirm={() => {
            setIsDiscarding(false);
            clearEdits();
          }}
          onCancel={() => setIsDiscarding(false)}
        />
      ) : null}
    </SectionPane>
  );
}

