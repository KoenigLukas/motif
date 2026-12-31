import { translation } from '../../catalogTypes';
import type { libraryPlay as en } from '../en/libraryPlay';

export const libraryPlay = translation<typeof en>()({
  'libraryPlay.tile.open': '{name} öffnen{state, select, current {, spielt gerade} paused {, pausiert} selected {, ausgewählt} other {}}',

  'libraryPlay.places.label': 'Abspielen in',
  'libraryPlay.places.state': '{state, select, playing {, spielt} paused {, pausiert} inUse {, in Benutzung} off {, Lautsprecher sind aus} other {}}',
  'libraryPlay.places.failed': 'Die Orte konnten nicht geladen werden.',

  'libraryPlay.reason.inUse': '{place} ist in Benutzung.',
  'libraryPlay.reason.starting': '{place} startet gerade.',
  'libraryPlay.reason.stopping': '{place} stoppt gerade.',

  'libraryPlay.play': '{name} in {place} abspielen',
  'libraryPlay.playSong': '{name}, {artist}, in {place} abspielen',
  'libraryPlay.addNext': '{name} als Nächstes in {place} spielen',
  'libraryPlay.playNext': 'Als Nächstes spielen',
  'libraryPlay.addedNext':
    '{name} kommt in {place} als Nächstes.{skipped, plural, =0 {} one { # Song kann nicht abgespielt werden.} other { # Songs können nicht abgespielt werden.}}',
  'libraryPlay.add': '{name} zur Warteschlange in {place} hinzufügen',

  // The question on a place that plays
  'libraryPlay.ask': '„Jetzt abspielen“ beendet die Musik in {places}.',
  'libraryPlay.playNow': 'Jetzt abspielen',
  'libraryPlay.addToQueue': 'Zur Warteschlange',

  // Outcomes
  'libraryPlay.added':
    '{name} ist in der Warteschlange in {place}.{skipped, plural, =0 {} one { # Song ist nicht abspielbar.} other { # Songs sind nicht abspielbar.}}',
  'libraryPlay.ended': 'Die Musik in {places} ist beendet.',
  'libraryPlay.notStarted': '{name} wurde nicht gestartet.',
  'libraryPlay.endedNotStarted': 'Die Musik in {places} ist beendet, aber {name} wurde nicht gestartet.',
  'libraryPlay.stopRefused':
    '{names} {count, plural, one {hat} other {haben}} nicht gestoppt, deshalb wurde {name} nicht gestartet.',
  'libraryPlay.notStopped': 'Die Musik in {places} wurde nicht gestoppt, deshalb wurde {name} nicht gestartet.',
  'libraryPlay.stopUnclear':
    'Keine Antwort. Es ist unklar, ob die Musik in {places} beendet ist. {name} wurde nicht gestartet.',
  'libraryPlay.startUnclear': 'Keine Antwort. Es ist unklar, ob {name} in {place} spielt.',
  'libraryPlay.checking': 'Der Server wird noch einmal gefragt.',
  'libraryPlay.takenMeanwhile': 'In {place} spielt jetzt jemand anderes.',
  'libraryPlay.placeGone': '{place} ist für dich nicht mehr da.',
  'libraryPlay.noSongs': 'Keine Songs in {name}.',
  'libraryPlay.notAdded': '{name} wurde nicht hinzugefügt.',
  'libraryPlay.addUnclear': 'Keine Antwort. Es ist unklar, ob {name} zur Warteschlange hinzugefügt wurde.',
  'libraryPlay.queueEnded': 'Die Musik in {place} ist beendet, deshalb wurde {name} nicht hinzugefügt.',
  'libraryPlay.tryAgain': 'Erneut versuchen',
});
