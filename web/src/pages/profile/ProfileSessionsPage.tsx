import { ProfilePage } from './ProfilePage';

/**
 * /profile/sessions (CD1 PA-8): the address stays valid and opens the profile at its "Signed in on" pane,
 * with the focus on that heading.
 */
export function ProfileSessionsPage() {
  return <ProfilePage focus="sessions" />;
}
