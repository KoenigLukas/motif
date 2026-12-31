import { lazy, useEffect, type ComponentType } from 'react';
import { loadLater } from '../hooks/loadLater';

/**
 * Every page but Home comes in a file of its own, so the first page does not wait for the program of all the
 * others (ADR 0184). Shortly after the first one stands, the browser fetches the pages people go to next.
 */
type Module<K extends string> = Record<K, ComponentType>;

function later<K extends string>(load: () => Promise<Module<K>>, name: K) {
  return lazy(async () => ({ default: (await loadLater(load))[name] }));
}

const account = () => import('../pages/account');
const admin = () => import('../pages/admin');
const house = () => import('../pages/house');
const music = () => import('../pages/music/MusicPage');
const libraryFiles = () => import('../pages/library-files');
const playback = () => import('../pages/PlaybackPage');
const profile = () => import('../pages/profile');
const roomPage = () => import('../pages/rooms/RoomDetailPage');
const speakerGroup = () => import('../pages/speaker-groups');
const speakers = () => import('../pages/speakers');

/** The page the address already names is fetched at once, not only after the first answers. */
const OPENING: readonly (readonly [RegExp, () => Promise<unknown>])[] = [
  [/^\/house/, house],
  [/^\/music/, music],
  [/^\/playback/, playback],
  [/^\/rooms\/[^/]+\/plan/, house],
  [/^\/rooms\/./, roomPage],
  [/^\/speaker-groups\/./, speakerGroup],
  [/^\/speakers/, speakers],
  [/^\/libraries/, libraryFiles],
  [/^\/profile/, profile],
  [/^\/admin/, admin],
];
OPENING.find(([address]) => address.test(window.location.pathname))?.[1]().catch(() => undefined);

/** In the order people go to them; the rest waits for its first visit. */
const SOON: readonly (() => Promise<unknown>)[] = [music, playback, roomPage, speakerGroup, libraryFiles, speakers];
const SOON_MS = 1500;

/** Fetches the pages people go to next, once and one after the other, when the first page had time to load. */
export function usePagesSoon(isSignedIn: boolean): void {
  useEffect(() => {
    if (!isSignedIn) return undefined;
    const timer = window.setTimeout(() => {
      // A page that cannot be fetched now is asked for again when it is opened.
      void SOON.reduce<Promise<unknown>>((before, load) => before.then(load).catch(() => undefined), Promise.resolve());
    }, SOON_MS);
    return () => window.clearTimeout(timer);
  }, [isSignedIn]);
}

export const SignInPage = later(account, 'SignInPage');
export const SignupPage = later(account, 'SignupPage');
export const RecoverPage = later(account, 'RecoverPage');
export const RecoverLinkPage = later(account, 'RecoverLinkPage');
export const HousePage = later(house, 'HousePage');
export const MusicPage = later(music, 'MusicPage');
export const LibrariesListPage = later(libraryFiles, 'LibrariesListPage');
export const LibraryFilesPage = later(libraryFiles, 'LibraryFilesPage');
export const PlaybackPage = later(playback, 'PlaybackPage');
export const ProfilePage = later(profile, 'ProfilePage');
export const ProfileSessionsPage = later(profile, 'ProfileSessionsPage');
export const RoomDetailPage = later(roomPage, 'RoomDetailPage');
export const SpeakerGroupDetailPage = later(speakerGroup, 'SpeakerGroupDetailPage');
export const SpeakersSplitPage = later(speakers, 'SpeakersSplitPage');
export const SpeakerLogsPage = later(speakers, 'SpeakerLogsPage');
export const AdminHubPage = later(admin, 'AdminHubPage');
export const AdminUsersPage = later(admin, 'AdminUsersPage');
export const AdminUserDetailPage = later(admin, 'AdminUserDetailPage');
export const AdminInvitationsPage = later(admin, 'AdminInvitationsPage');
export const AdminUserGroupsPage = later(admin, 'AdminUserGroupsPage');
export const AdminUserGroupDetailPage = later(admin, 'AdminUserGroupDetailPage');
export const AdminLibrariesPage = later(admin, 'AdminLibrariesPage');
export const AdminSpotifyPage = later(admin, 'AdminSpotifyPage');
export const AdminPendingSpeakersPage = later(() => import('../pages/admin/AdminPendingSpeakersPage'), 'AdminPendingSpeakersPage');
export const AdminLogsPage = later(() => import('../pages/admin/AdminLogsPage'), 'AdminLogsPage');
export const AdminMonitoringPage = later(() => import('../pages/admin/AdminMonitoringPage'), 'AdminMonitoringPage');
