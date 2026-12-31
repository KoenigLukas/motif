import { useState, type ReactNode } from 'react';
import { Button as AriaButton, Heading } from 'react-aria-components';
import { useIntl } from 'react-intl';
import type { Me } from '../api';
import {
  AS_LEFT,
  Avatar,
  Button,
  CountBadge,
  DialogSurface,
  EntityIcon,
  IconButton,
  Link,
  LogoMark,
  Wordmark,
} from '../components';
import overlay from '../components/Overlay.module.css';
import vhStyles from '../components/visuallyHidden.module.css';
import { useMediaQuery } from '../hooks/useMediaQuery';
import { AdminIcon, ChevronRightIcon, CloseIcon, EllipsisIcon, SearchIcon, SignOutIcon } from '../icons';
import { joinClasses } from '../components/classNames';
import { isWithin } from '../components/paths';
import styles from './Nav.module.css';
import { isApple } from './useSearchKey';

/** Below this the navigation is the bottom row with "More"; the same breakpoint as the shell's. */
export const PHONE_NAV_QUERY = '(max-width: 767.98px)';

export interface NavProps {
  readonly me: Pick<Me, 'username' | 'avatar' | 'isAdmin'>;
  readonly currentPath: string;
  /** Speakers waiting for approval, shown to administrators. */
  readonly pendingCount: number;
  readonly playingCount: number;
  /** Administrators, and everyone who may use at least one library: the "Library" entry exists (LF-1). */
  readonly showLibraries?: boolean;
  readonly isSigningOut: boolean;
  readonly onSignOut: () => void;
  /** Opens the search over everything. */
  readonly onSearch?: () => void;
}

interface EntryProps {
  readonly to: string;
  readonly icon: ReactNode;
  readonly isCurrent: boolean;
  readonly children: ReactNode;
  readonly onPress?: () => void;
}

function EntryLink({ to, icon, isCurrent, children, onPress }: EntryProps) {
  return (
    <Link
      variant="nav"
      href={to}
      routerOptions={AS_LEFT}
      aria-current={isCurrent ? 'page' : undefined}
      className={styles.navLink}
      onPress={onPress}
    >
      <span className={styles.navIconWrap} aria-hidden="true">
        {icon}
      </span>
      {children}
    </Link>
  );
}

/**
 * The main navigation (FR-APP-002, D-242): Home, Playing, Library, Speakers, then set apart the
 * administration and the own profile with Sign out. On phones it is a row of Home, Playing,
 * Library and "More", whose sheet holds the others.
 */
export function Nav({
  me,
  currentPath,
  pendingCount,
  playingCount,
  showLibraries = false,
  isSigningOut,
  onSignOut,
  onSearch,
}: NavProps) {
  const intl = useIntl();
  const isPhone = useMediaQuery(PHONE_NAV_QUERY);
  // The sheet belongs to the page it was opened on, so any navigation closes it.
  const [sheetPath, setSheetPath] = useState<string | null>(null);
  const closeSheet = () => setSheetPath(null);

  const more = intl.formatMessage({ id: 'shell.nav.more' });
  const signOutLabel = intl.formatMessage({ id: 'common.action.signOut' });
  const roleLabel = intl.formatMessage({
    id: me.isAdmin ? 'shell.topBar.administrator' : 'shell.topBar.standardUser',
  });
  const adminBadge = me.isAdmin ? (
    <CountBadge
      count={pendingCount}
      srLabel={intl.formatMessage({ id: 'shell.nav.pendingSpeakers' })}
      className={styles.navCount}
    />
  ) : null;

  // A row of the More sheet leads on, as its arrow says.
  const chevron = isPhone ? <ChevronRightIcon className={styles.chevron} /> : null;

  const label = (text: string) => (
    <span className={styles.navLinkLabel} data-label={text}>
      {text}
    </span>
  );

  const speakersEntry = (
    <EntryLink
      to="/speakers"
      icon={<EntityIcon kind="speaker" section className={styles.navIcon} />}
      isCurrent={isWithin(currentPath, '/speakers')}
      onPress={closeSheet}
    >
      {label(intl.formatMessage({ id: 'shell.nav.speakers' }))}
      {chevron}
    </EntryLink>
  );
  const adminEntry = me.isAdmin ? (
    <EntryLink
      to="/admin"
      icon={<AdminIcon className={styles.navIcon} />}
      isCurrent={isWithin(currentPath, '/admin')}
      onPress={closeSheet}
    >
      {label(intl.formatMessage({ id: 'shell.nav.administration' }))}
      {adminBadge}
      {chevron}
    </EntryLink>
  ) : null;
  const profileEntry = (
    <>
      <EntryLink
        to="/profile"
        icon={<Avatar avatarKey={me.avatar} name={me.username} className={styles.avatar} />}
        isCurrent={isWithin(currentPath, '/profile')}
        onPress={closeSheet}
      >
        <span className={styles.userName} title={me.username}>
          {me.username}
        </span>
        <span className={vhStyles.visuallyHidden}>, {intl.formatMessage({ id: 'shell.nav.profile' })}</span>
        {chevron}
      </EntryLink>
      <span className={vhStyles.visuallyHidden}>{roleLabel}</span>
    </>
  );

  const playing = (
    <EntryLink
      to="/playback"
      icon={<EntityIcon kind="session" className={styles.navIcon} />}
      isCurrent={isWithin(currentPath, '/playback')}
    >
      {label(intl.formatMessage({ id: 'shell.nav.playing' }))}
      {playingCount > 1 ? (
        <>
          <span className={styles.playingCount} aria-hidden="true">
            {playingCount}
          </span>
          <span className={vhStyles.visuallyHidden}>
            , {intl.formatMessage({ id: 'shell.nav.playingCount' }, { count: playingCount })}
          </span>
        </>
      ) : null}
    </EntryLink>
  );

  return (
    <nav className={styles.nav} aria-label={intl.formatMessage({ id: 'shell.nav.label' })}>
      {isPhone ? null : (
        <span className={styles.brand}>
          <LogoMark className={styles.brandMark} />
          <Wordmark className={styles.wordmark} />
        </span>
      )}
      <ul className={styles.navList}>
        {onSearch && !isPhone ? (
          <li className={styles.navItem}>
            <AriaButton className={styles.navLink} aria-keyshortcuts={isApple ? 'Meta+K' : 'Control+K'} onPress={onSearch}>
              <span className={styles.navIconWrap} aria-hidden="true">
                <SearchIcon className={styles.navIcon} />
              </span>
              {label(intl.formatMessage({ id: 'shell.nav.search' }))}
              <kbd className={styles.searchKey} aria-hidden="true">
                {intl.formatMessage({ id: 'shell.nav.searchKey' }, { isApple })}
              </kbd>
            </AriaButton>
          </li>
        ) : null}
        <li className={styles.navItem}>
          <EntryLink
            to="/rooms"
            icon={<EntityIcon kind="room" className={styles.navIcon} />}
            isCurrent={isWithin(currentPath, '/rooms', '/speaker-groups', '/house')}
          >
            {label(intl.formatMessage({ id: 'shell.nav.rooms' }))}
          </EntryLink>
        </li>
        <li className={styles.navItem}>{playing}</li>
        {showLibraries ? (
          <li className={styles.navItem}>
            <EntryLink
              to="/music"
              icon={<EntityIcon kind="library" className={styles.navIcon} />}
              isCurrent={isWithin(currentPath, '/music', '/libraries')}
            >
              {label(intl.formatMessage({ id: 'shell.nav.library' }))}
            </EntryLink>
          </li>
        ) : null}
        {isPhone ? (
          <li className={styles.navItem}>
            <AriaButton
              className={styles.navLink}
              aria-current={isWithin(currentPath, '/speakers', '/admin', '/profile') ? 'true' : undefined}
              onPress={() => setSheetPath(currentPath)}
            >
              <span className={styles.navIconWrap} aria-hidden="true">
                <EllipsisIcon className={styles.navIcon} />
              </span>
              {label(more)}
              {adminBadge}
            </AriaButton>
          </li>
        ) : (
          <>
            <li className={styles.navItem}>{speakersEntry}</li>
            {adminEntry ? <li className={`${styles.navItem} ${styles.apart}`}>{adminEntry}</li> : null}
            <li className={`${styles.navItem} ${styles.profileItem} ${adminEntry ? '' : styles.apart}`}>
              {profileEntry}
            </li>
            <li className={styles.navItem}>
              <Button isPending={isSigningOut} onPress={onSignOut} className={joinClasses(styles.navLink, styles.signOut)}>
                <span className={styles.navIconWrap} aria-hidden="true">
                  <SignOutIcon className={styles.navIcon} />
                </span>
                {label(signOutLabel)}
              </Button>
            </li>
          </>
        )}
      </ul>
      {isPhone ? (
        <DialogSurface
          isOpen={sheetPath === currentPath}
          onOpenChange={(isOpen) => setSheetPath(isOpen ? currentPath : null)}
          isDismissable
          surfaceClassName={styles.moreSheet}
        >
          <div className={styles.sheetHead}>
            <Heading slot="title" className={overlay.title}>
              {more}
            </Heading>
            <IconButton
              aria-label={intl.formatMessage({ id: 'common.action.close' })}
              tooltip=""
              onPress={closeSheet}
              className={styles.close}
            >
              <CloseIcon />
            </IconButton>
          </div>
          <ul className={styles.sheetList}>
            <li>{speakersEntry}</li>
            {adminEntry ? <li>{adminEntry}</li> : null}
            <li>{profileEntry}</li>
          </ul>
          <Button fullWidth isPending={isSigningOut} onPress={onSignOut} className={styles.sheetSignOut}>
            <SignOutIcon />
            {signOutLabel}
          </Button>
        </DialogSurface>
      ) : null}
    </nav>
  );
}
