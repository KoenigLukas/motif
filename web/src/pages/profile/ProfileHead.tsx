import { useIntl } from 'react-intl';
import type { Me } from '../../api';
import { Avatar, Button, SectionPane } from '../../components';
import { SignOutIcon } from '../../icons';
import { useSession } from '../../session/SessionContext';
import type { PickedFace } from './PicturePane';
import styles from './Profile.module.css';

/**
 * The head of the profile (PA-2): the face, the name, the role with the user groups as one soft line,
 * and Sign out (FR-AUTH-005).
 */
export function ProfileHead({ profile, picked }: { readonly profile: Me; readonly picked: PickedFace | null }) {
  const intl = useIntl();
  const { signOut, isSigningOut } = useSession();
  const role = intl.formatMessage({
    id: profile.isAdmin ? 'profile.summary.administrator' : 'profile.summary.standardUser',
  });
  const groups = (profile.userGroups ?? []).map((group) => group.name).join(', ');
  return (
    <SectionPane aria-labelledby="profile-summary" className={styles.head}>
      <Avatar avatarKey={picked ? picked.key : profile.avatar} name={profile.username} size="lg" className={styles.headFace} />
      <div className={styles.headWords}>
        <h2 id="profile-summary" className={styles.name}>
          {profile.username}
        </h2>
        <p className={styles.soft}>
          {groups ? intl.formatMessage({ id: 'profile.summary.withGroups' }, { role, groups }) : role}
        </p>
      </div>
      <Button variant="secondary" isPending={isSigningOut} onPress={() => void signOut()}>
        <SignOutIcon size="sm" /> {intl.formatMessage({ id: 'common.action.signOut' })}
      </Button>
    </SectionPane>
  );
}
