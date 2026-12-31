import type { AreaMessages } from '../../catalogTypes';

/** Starting music from the Library (FEAT-162, D-244). */
export const libraryPlay = {
  'libraryPlay.tile.open': 'Open {name}{state, select, current {, playing} paused {, paused} selected {, chosen} other {}}',

  'libraryPlay.places.label': 'Play in',
  'libraryPlay.places.state': '{state, select, playing {, playing} paused {, paused} inUse {, in use} off {, speakers are off} other {}}',
  'libraryPlay.places.failed': 'The places could not be loaded.',

  'libraryPlay.reason.inUse': '{place} is in use.',
  'libraryPlay.reason.starting': '{place} is just starting.',
  'libraryPlay.reason.stopping': '{place} is just stopping.',

  'libraryPlay.play': 'Play {name} in {place}',
  'libraryPlay.playSong': 'Play {name}, {artist}, in {place}',
  'libraryPlay.addNext': 'Play {name} next in {place}',
  'libraryPlay.playNext': 'Play next',
  'libraryPlay.addedNext':
    '{name} plays next in {place}.{skipped, plural, =0 {} one { # song cannot be played.} other { # songs cannot be played.}}',
  'libraryPlay.add': 'Add {name} to the queue in {place}',

  // The question on a place that plays
  'libraryPlay.ask': '"Play now" ends the music in {places}.',
  'libraryPlay.playNow': 'Play now',
  'libraryPlay.addToQueue': 'Add to queue',

  // Outcomes
  'libraryPlay.added':
    '{name} is in the queue in {place}.{skipped, plural, =0 {} one { # song cannot be played.} other { # songs cannot be played.}}',
  'libraryPlay.ended': 'The music in {places} has ended.',
  'libraryPlay.notStarted': '{name} did not start.',
  'libraryPlay.endedNotStarted': 'The music in {places} has ended, but {name} did not start.',
  'libraryPlay.stopRefused': '{names} did not stop, so {name} did not start.',
  'libraryPlay.notStopped': 'The music in {places} did not stop, so {name} did not start.',
  'libraryPlay.stopUnclear': 'No answer. It is not clear whether the music in {places} has ended. {name} did not start.',
  'libraryPlay.startUnclear': 'No answer. It is not clear whether {name} plays in {place}.',
  'libraryPlay.checking': 'Asking the server again.',
  'libraryPlay.takenMeanwhile': 'Someone else plays in {place} now.',
  'libraryPlay.placeGone': '{place} is no longer there for you.',
  'libraryPlay.noSongs': 'No songs in {name}.',
  'libraryPlay.notAdded': '{name} was not added.',
  'libraryPlay.addUnclear': 'No answer. It is not clear whether {name} was added to the queue.',
  'libraryPlay.queueEnded': 'The music in {place} has ended, so {name} was not added.',
  'libraryPlay.tryAgain': 'Try again',
} satisfies AreaMessages<'libraryPlay'>;
