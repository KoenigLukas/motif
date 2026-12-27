import { useMemo } from 'react';
import { useIntl } from 'react-intl';
import type { Grant, User, UserRights } from '../../api';
import { Alert, SectionPane, SkeletonList } from '../../components';
import type { NormalizedApiError } from '../../errors';
import type { RefreshResult } from '../../hooks/useResource';
import vhStyles from '../../components/visuallyHidden.module.css';
import { AccessEditor } from './AccessEditor';
import { administratorAccessLines, discardedForAdministratorMessage, type AccessKind } from './accessText';
import styles from './AdminPages.module.css';
import { AdminErrorAlert } from './adminShared';

export interface UserAccessProps {
  readonly userId: string;
  readonly username: string;
  /** `getUser.userGroups` (ER-5): the names of the groups a right comes from (ER-2). */
  readonly userGroups: NonNullable<User['userGroups']>;
  /** The one `getUserRights` read (ER-1): the direct grants to edit and the effective rights with their sources. */
  readonly rights: UserRights | null;
  readonly isLoading: boolean;
  readonly error: NormalizedApiError | null;
  readonly onRetry: () => void;
  readonly reload: () => Promise<RefreshResult<unknown>>;
  readonly onSaved: (kind: AccessKind, grants: Grant[]) => void;
  readonly onGone: () => void;
  readonly onDirtyChange: (dirty: boolean) => void;
  /** Edits went away because the user is an administrator now (GE-9). */
  readonly wasDiscarded: boolean;
}

/**
 * "May use" on the page of a user (CD4 ER-1 to ER-5, GE-1 to GE-10): what the user may play and manage. The ticks
 * are the user's own grants; what groups and rooms give stands under each item. An administrator gets one line.
 */
export function UserAccess({
  userId, username, userGroups, rights, isLoading, error, onRetry, reload, onSaved, onGone, onDirtyChange, wasDiscarded,
}: UserAccessProps) {
  const intl = useIntl();
  const origins = useMemo(
    () => (rights ? { rights, userGroupNames: new Map(userGroups.map((group) => [group.id, group.name])) } : undefined),
    [rights, userGroups],
  );
  const { direct, effective } = rights ?? {};
  return (
    <SectionPane title={intl.formatMessage({ id: 'admin.access.heading' })}>
      {rights === null ? (
        error && !isLoading ? (
          <AdminErrorAlert error={error} onRetry={onRetry} fills />
        ) : (
          <SkeletonList
            statusText={intl.formatMessage({ id: 'admin.effective.loading' })}
            slowMessage={intl.formatMessage({ id: 'admin.effective.slow' })}
            rows={2}
            onRetry={onRetry}
          />
        )
      ) : (
        <span role="status" className={vhStyles.visuallyHidden}>
          {intl.formatMessage({ id: 'admin.effective.loaded' })}
        </span>
      )}
      {rights?.isAdmin && direct ? (
        <>
          {administratorAccessLines(
            intl,
            username,
            direct.speakers.length + direct.rooms.length + direct.speakerGroups.length,
          ).map((line) => (
            <p key={line} className={styles.cardText}>
              {line}
            </p>
          ))}
          {wasDiscarded ? <Alert variant="info" title={discardedForAdministratorMessage(intl, username)} /> : null}
        </>
      ) : null}
      {rights && !rights.isAdmin && direct && effective ? (
        <>
          {Object.values(effective).every((items) => items.length === 0) ? (
            <p className={styles.cardText}>{intl.formatMessage({ id: 'admin.effective.noAccess' }, { name: username })}</p>
          ) : null}
          <AccessEditor
            owner={{ type: 'user', id: userId, name: username }}
            grants={direct}
            origins={origins}
            reload={reload}
            onSaved={onSaved}
            onGone={onGone}
            onDirtyChange={onDirtyChange}
          />
        </>
      ) : null}
    </SectionPane>
  );
}
