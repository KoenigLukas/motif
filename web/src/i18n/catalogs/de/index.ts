import { translation } from '../../catalogTypes';
import type { en } from '../en';
import { account } from './account';
import { admin } from './admin';
import { common } from './common';
import { components } from './components';
import { errors } from './errors';
import { home } from './home';
import { libraries } from './libraries';
import { libraryPlay } from './libraryPlay';
import { playback } from './playback';
import { player } from './player';
import { profile } from './profile';
import { rooms } from './rooms';
import { shell } from './shell';
import { speakerGroups } from './speakerGroups';
import { speakers } from './speakers';

/** The German area catalogs, one per English area. */
export const deAreas = {
  account,
  admin,
  common,
  components,
  errors,
  home,
  libraries,
  libraryPlay,
  playback,
  player,
  profile,
  rooms,
  shell,
  speakerGroups,
  speakers,
} as const;

export const de = translation<typeof en>()({
  ...account,
  ...admin,
  ...common,
  ...components,
  ...errors,
  ...home,
  ...libraries,
  ...libraryPlay,
  ...playback,
  ...player,
  ...profile,
  ...rooms,
  ...shell,
  ...speakerGroups,
  ...speakers,
});
