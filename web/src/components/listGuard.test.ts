import { readdirSync, readFileSync } from 'node:fs';
import { join, relative, sep } from 'node:path';
import { describe, expect, it } from 'vitest';

// Verifies: FR-APP-002 (one list component: SettingRows), accessibility A16
const pagesDir = join(__dirname, '..', 'pages');

/** Pages that keep their own list pattern, each with the reason (FEAT-081, owner decision). */
const allowed: Record<string, string> = {
  'speakers/SpeakersPage.tsx': 'room sections of speakers, not an entity list',
  'rooms/RoomsPage.tsx': 'grid of the places on Home',
  'speakers/SpeakerConnectionRow.tsx': 'stages of one check, under its row',
  'speakers/SpeakerLogList.tsx': 'log lines in their order',
  'playback/FileSession.tsx': 'session controls',
  'playback/player/SessionSpeakers.tsx': 'the speakers of a playback with their levels',
  'playback/player/QuietPlaying.tsx': 'cards of the places that played last',
  'admin/AccessTable.tsx': 'table of ticks for Play and Manage',
  'admin/AdminMonitoringPage.tsx': 'tiles and charts of the monitoring',
  'admin/LogLines.tsx': 'log lines in their order',
  'admin/LogProblemLinks.tsx': 'a row of links in a tile',
  'admin/SpeakerReach.tsx': 'a chart with a strip for each speaker',
  'house/HousePanel.tsx': 'the places beside the house, in the colours of their music',
  'house/EditHouse.tsx': 'the rooms and speakers one chooses to move in the house',
  'music/AddToPlaylistDialog.tsx': 'the playlists to choose one from in a dialog',
  'music/RulesDialog.tsx': 'the first songs that rules find, in a dialog',
  'music/TidyView.tsx': 'songs that belong together, in groups, and albums without a cover',
  'playback/player/LyricsPlace.tsx': 'the lines of a song, in time with it',
  'admin/AdminUserDetailPage.tsx': 'links to the user groups in the head',
};

const handMade = /<ul\b|<ol\b|role="list"|<table\b/;

function pageFiles(dir: string): string[] {
  return readdirSync(dir, { withFileTypes: true }).flatMap((entry) => {
    const path = join(dir, entry.name);
    if (entry.isDirectory()) {
      return pageFiles(path);
    }
    return entry.name.endsWith('.tsx') && !entry.name.endsWith('.test.tsx') ? [path] : [];
  });
}

describe('list guard', () => {
  it('no page renders its own entity list outside the allow-list', () => {
    const offenders = pageFiles(pagesDir)
      .map((file) => ({ file, key: relative(pagesDir, file).split(sep).join('/') }))
      .filter(({ file, key }) => handMade.test(readFileSync(file, 'utf8')) && !(key in allowed))
      .map(({ key }) => `${key}: use SettingRows (web/design/components.md) or add an allow-list entry with a reason`);
    expect(offenders).toEqual([]);
  });

  it('every allow-list entry still exists and still needs it', () => {
    const stale = Object.keys(allowed).filter((key) => {
      try {
        return !handMade.test(readFileSync(join(pagesDir, key), 'utf8'));
      } catch {
        return true;
      }
    });
    expect(stale).toEqual([]);
  });
});
