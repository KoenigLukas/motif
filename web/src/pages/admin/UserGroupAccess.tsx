import { useIntl } from 'react-intl';
import { SectionPane } from '../../components';
import type { RefreshResult } from '../../hooks/useResource';
import { AccessEditor } from './AccessEditor';
import { KIND_TEXT } from './accessText';
import type { UserGroupDetail } from '../../api';

export interface UserGroupAccessProps {
  /** The group as last read, with `grants` (the baseline of the access editor). */
  readonly group: UserGroupDetail;
  /** Silent re-read of the group (after a refusal). */
  readonly reloadGroup: () => Promise<RefreshResult<UserGroupDetail>>;
  /** The group is gone (404): the page turns into "Page not found". */
  readonly onGone: () => void;
  /** The group with the grants a save returned: the page shows it. */
  readonly onSaved?: (group: UserGroupDetail) => void;
  /** True while any access section holds unsaved edits (for a leave guard). */
  readonly onDirtyChange?: (dirty: boolean) => void;
}

/** "May use" on the page of a user group: its access editor (CD4 GE-1 to GE-8), saving with replaceUserGroupGrants. */
export function UserGroupAccess({ group, reloadGroup, onGone, onSaved, onDirtyChange }: UserGroupAccessProps) {
  const intl = useIntl();
  return (
    <SectionPane title={intl.formatMessage({ id: 'admin.access.heading' })}>
    <AccessEditor
      owner={{ type: 'userGroup', id: group.id, name: group.name }}
      grants={group.grants}
      reload={reloadGroup}
      onSaved={(kind, grants) => {
        onSaved?.({ ...group, grants: { ...group.grants, [KIND_TEXT[kind].key]: grants } });
      }}
      onGone={onGone}
      onDirtyChange={onDirtyChange}
    />
    </SectionPane>
  );
}
