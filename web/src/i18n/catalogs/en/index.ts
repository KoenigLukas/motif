import { account } from './account';
import { admin } from './admin';
import { common } from './common';
import { components } from './components';
import { errors } from './errors';
import { home } from './home';
import { house } from './house';
import { libraries } from './libraries';
import { libraryPlay } from './libraryPlay';
import { music } from './music';
import { playback } from './playback';
import { player } from './player';
import { profile } from './profile';
import { rooms } from './rooms';
import { shell } from './shell';
import { speakerGroups } from './speakerGroups';
import { speakers } from './speakers';

/** The English area catalogs; the source of truth for every message key (ADR 0056). */
export const enAreas = {
  account,
  admin,
  common,
  components,
  errors,
  home,
  house,
  libraries,
  libraryPlay,
  music,
  playback,
  player,
  profile,
  rooms,
  shell,
  speakerGroups,
  speakers,
} as const;

export const en = {
  ...account,
  ...admin,
  ...common,
  ...components,
  ...errors,
  ...home,
  ...house,
  ...libraries,
  ...libraryPlay,
  ...music,
  ...playback,
  ...player,
  ...profile,
  ...rooms,
  ...shell,
  ...speakerGroups,
  ...speakers,
};

/** Every message ID of the application. */
export type MessageId = keyof typeof en;
