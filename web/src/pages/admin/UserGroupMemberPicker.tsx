import { useEffect, useMemo, useRef, useState } from 'react';
import { useIntl } from 'react-intl';
import { Heading } from 'react-aria-components';
import { callApi, noClient, type User, type UserRef } from '../../api';
import { useSession } from '../../session/SessionContext';
import { Badge, Button, DialogSurface, MemberPicker, SkeletonList, type MemberPickerItem } from '../../components';
import dialogStyles from '../../components/ConfirmDialog.module.css';
import overlay from '../../components/Overlay.module.css';
import { AdminErrorAlert } from './adminShared';
import { useLiveRead } from '../../hooks/useLiveRead';
import { useResource } from '../../hooks/useResource';
import styles from './UserGroups.module.css';

export interface UserGroupMemberPickerProps {
  readonly groupName: string;
  /** Users already shown in the editor (members and users added in the edits): never offered. */
  readonly excludedIds: ReadonlySet<string>;
  readonly onAdd: (users: readonly UserRef[]) => void;
  readonly onClose: () => void;
}

/**
 * "Add members to Kids" (CD4 UD-5): `listUsers`, a local search and a checkbox list of the users
 * who are not members. Mounted only while open, so every opening reads the users again; a live
 * `user` event re-reads them and keeps the checked users who are still offered.
 */
export function UserGroupMemberPicker({
  groupName,
  excludedIds,
  onAdd,
  onClose,
}: UserGroupMemberPickerProps) {
  const { api, me } = useSession();
  const intl = useIntl();
  const [selected, setSelected] = useState<string[]>([]);
  const [note, setNote] = useState<string | null>(null);

  const users = useResource<readonly User[]>(async (signal) => {
    if (!api) {
      return noClient();
    }
    const result = await callApi(() => api.client.GET('/users', { signal }));
    return result.ok ? { ...result, data: result.data.items } : result;
  });
  useLiveRead({ resourceTypes: ['user'], read: users.refresh });

  const offered = useMemo(
    () =>
      users.state.status === 'ready'
        ? users.state.data.filter((user) => !excludedIds.has(user.id))
        : null,
    [users.state, excludedIds],
  );

  // Keep the checked users who are still offered and say so when others dropped (live-updates input protection).
  const selectedRef = useRef(selected);
  useEffect(() => {
    selectedRef.current = selected;
  });
  useEffect(() => {
    if (!offered) {
      return;
    }
    const valid = new Set(offered.map((user) => user.id));
    const current = selectedRef.current;
    const kept = current.filter((id) => valid.has(id));
    if (kept.length !== current.length) {
      const dropped = current.length - kept.length;
      setSelected(kept);
      setNote(intl.formatMessage({ id: 'admin.userGroups.picker.dropped' }, { count: dropped }));
    }
  }, [offered, intl]);

  const items: MemberPickerItem[] = (offered ?? []).map((user) => ({
    id: user.id,
    name:
      user.id === me?.id
        ? intl.formatMessage({ id: 'admin.userGroups.picker.you' }, { name: user.username })
        : user.username,
    kind: 'user',
    searchText: user.username,
    badge: user.isAdmin ? (
      <Badge variant="admin" label={intl.formatMessage({ id: 'admin.users.roleAdmin' })} />
    ) : undefined,
  }));

  const loadError = users.state.status === 'error' ? users.state.error : null;
  const isEmpty = offered !== null && items.length === 0;
  const singleName =
    selected.length === 1 ? offered?.find((user) => user.id === selected[0])?.username : undefined;
  const addLabel =
    selected.length === 0
      ? intl.formatMessage({ id: 'admin.userGroups.members.add' })
      : selected.length === 1
        ? singleName
          ? intl.formatMessage({ id: 'admin.userGroups.picker.addOne' }, { name: singleName })
          : intl.formatMessage({ id: 'admin.userGroups.picker.addMember' })
        :intl.formatMessage({ id: 'admin.userGroups.picker.addMany' }, { count: selected.length });

  let body;
  if (loadError) {
    body = <AdminErrorAlert error={loadError} onRetry={users.retry} />;
  } else if (offered === null) {
    body = (
      <SkeletonList
        statusText={intl.formatMessage({ id: 'admin.userGroups.picker.loading' })}
        slowMessage={intl.formatMessage({ id: 'admin.userGroups.picker.slow' })}
        rows={3}
        onRetry={users.retry}
      />
    );
  } else {
    body = (
      <>
        <MemberPicker
          label={intl.formatMessage({ id: 'admin.userGroups.picker.label' })}
          searchLabel={intl.formatMessage({ id: 'admin.userGroups.picker.search' })}
          items={items}
          selectedIds={selected}
          onChange={(ids) => {
            setNote(null);
            setSelected(ids);
          }}
          emptyText={intl.formatMessage({ id: 'admin.userGroups.picker.empty' })}
        />
        {note ? (
          <p role="status" className={styles.note}>
            {note}
          </p>
        ) : null}
      </>
    );
  }

  function add() {
    if (!offered || selected.length === 0) {
      return;
    }
    onAdd(
      offered
        .filter((user) => selected.includes(user.id))
        .map((user) => ({ id: user.id, username: user.username })),
    );
  }

  return (
    <DialogSurface
      isOpen
      isDismissable={false}
      onOpenChange={(open) => {
        if (!open) {
          onClose();
        }
      }}
    >
      <div className={styles.pickerBody} aria-busy={offered === null && !loadError}>
          <Heading slot="title" level={2} className={overlay.title}>
            {intl.formatMessage({ id: 'admin.userGroups.picker.title' }, { name: groupName })}
          </Heading>
          {body}
          <div className={dialogStyles.actions}>
            <Button type="button" variant="secondary" onPress={onClose}>
              {intl.formatMessage({ id: isEmpty ? 'common.action.close' : 'common.action.cancel' })}
            </Button>
            {isEmpty ? null : (
              <Button
                type="button"
                variant="primary"
                isDisabled={offered === null || selected.length === 0}
                onPress={add}
              >
                {addLabel}
              </Button>
            )}
          </div>
      </div>
    </DialogSurface>
  );
}
