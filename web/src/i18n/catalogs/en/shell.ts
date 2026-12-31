import type { AreaMessages } from '../../catalogTypes';

export const shell = {
  'shell.nav.label': 'Main',
  // Home's name, in the navigation and as the title of /rooms (D-242).
  'shell.nav.rooms': 'Home',
  'shell.nav.playing': 'Playing',
  'shell.nav.playingCount': '{count} playbacks are running',
  'shell.nav.library': 'Library',
  'shell.nav.speakers': 'Speakers',
  'shell.nav.more': 'More',
  'shell.nav.profile': 'Profile',
  'shell.nav.administration': 'Administration',
  'shell.nav.pendingSpeakers': 'new speakers',
  'shell.nav.search': 'Search',
  'shell.nav.searchKey': '{isApple, select, true {⌘K} other {Ctrl K}}',
  'shell.search.title': 'Search everything',
  'shell.search.field': '{hasLibrary, select, true {Rooms, pages, music} other {Rooms and pages}}',
  'shell.search.results': 'Results',
  'shell.search.rooms': 'Rooms and speakers',
  'shell.search.pages': 'Pages',
  'shell.search.songsIn': 'Songs, play in {place}',

  'shell.topBar.brand': 'motif',
  'shell.topBar.administrator': 'Administrator',
  'shell.topBar.standardUser': 'Standard user',

  'shell.boot.loadingTitle': 'Loading motif',
  'shell.boot.loadingStatus': 'Loading motif.',

  // Page titles: "<screen> - motif".
  'shell.title.format': '{screen} - motif',
  'shell.title.signIn': 'Sign in',
  'shell.title.signUp': 'Sign up',
  'shell.title.forgotPassword': 'Forgot password',
  'shell.title.recoverLink': 'Recover with a link',
  'shell.title.signInSessions': 'Sign-in sessions',
  'shell.title.playback': 'Playing',
  'shell.title.administration': 'Administration',
  'shell.title.users': 'Users',
  'shell.title.user': 'User',
  'shell.title.invitations': 'Invitations',
  'shell.title.pendingSpeakers': 'New speakers',
  'shell.title.userGroups': 'User groups',
  'shell.title.userGroup': 'User group',
  'shell.title.libraries': 'Libraries',
  'shell.title.connectionError': 'Connection error',

  'shell.toast.sessionEnded': 'Playback has ended.',
  'shell.toast.sessionEndedNamed': 'Playback on {name} has ended.',
  'shell.toast.sessionsEnded': 'Playback on {count} sessions has ended.',
  'shell.toast.speakerOffline': 'Speaker {name} is offline.',
  'shell.toast.speakersOffline': '{count} speakers are offline.',

  'shell.updated.title': 'motif was updated.',
  'shell.updated.body': 'The music plays on while you reload.',
  'shell.updated.reload': 'Reload',

  'shell.playbackBar.selectionEnded': 'Choose another playback',
  'shell.playbackBar.label': 'Now playing',
  'shell.playbackBar.session': 'Playback on {name}',
  'shell.playbackBar.all': 'Everything that plays',
  'shell.playbackBar.entry': '{name}: {song}',
  'shell.playbackBar.volume': 'Volume on {name}',
  'shell.playbackBar.comparePhone': 'Compare the number on your phone.',
  'shell.playbackBar.openPlayback': 'Open playback',

  'shell.playback.originFallback': 'Playback',
  'shell.playback.sourceBluetooth': 'Bluetooth',
  'shell.playback.sourceFile': 'Songs',
  'shell.playback.status.starting': 'Starting',
  'shell.playback.status.stopping': 'Stopping',
  'shell.playback.status.ending': 'Ending',
  'shell.playback.status.waiting': 'Waiting for a phone',
  'shell.playback.status.playing': 'Playing',
  'shell.playback.status.paused': 'Paused',
  'shell.playback.status.reconnectWait': 'Phone disconnected',
  'shell.playback.status.filesWait': 'Music not reachable',
  'shell.playback.status.sourceError': 'Source failed',
  'shell.playback.startedBy': '{name}, since {time}',
  'shell.playback.startedAt': 'Since {time}',

  'shell.fileControl.aSpeaker': 'A speaker',
  'shell.fileControl.unconfirmedPause': "{who} didn't confirm the pause. It may still be playing.",
  'shell.fileControl.unconfirmedResume': "{who} didn't confirm. Playback may still be paused.",
  'shell.fileControl.rateLimited':
    'Too many requests. Wait {seconds, plural, one {# second} other {# seconds}}, then try again.',
  'shell.fileControl.label.pause': 'Pause',
  'shell.fileControl.label.resume': 'Resume',
  'shell.fileControl.name.pause':
    '{hasOrigin, select, true {Pause playback on {origin}} other {Pause playback}}',
  'shell.fileControl.name.resume':
    '{hasOrigin, select, true {Resume playback on {origin}} other {Resume playback}}',
  'shell.fileControl.unconfirmedNext':
    "{who} didn't confirm the skip. It may still play the same song.",
  'shell.fileControl.unconfirmedSeek':
    "{who} didn't confirm the new position. It may still play from where it was.",
  'shell.fileControl.label.next': 'Next',
  'shell.fileControl.label.nexting': 'Skipping...',
  'shell.fileControl.name.next':
    '{hasOrigin, select, true {Play next song on {origin}} other {Play next song}}',
  'shell.fileControl.name.nexting':
    '{hasOrigin, select, true {Going to the next song on {origin}} other {Going to the next song}}',
  'shell.playbackBar.lastFile': 'This is the last song',

  'shell.stop.ended': 'This playback has ended or is no longer available to you.',
  'shell.stop.stopped':
    '{hasTarget, select, true {Playback on {target} stopped.} other {Playback stopped.}}',
  'shell.stop.otherSpeakers': '{count, plural, one {# other speaker} other {# other speakers}}',
  'shell.stop.unconfirmed':
    "{count, plural, one {{names} didn't confirm that it stopped. It should go quiet by itself within about 35 seconds, but motif can't confirm that.} other {{names} didn't confirm that they stopped. They should go quiet by themselves within about 35 seconds, but motif can't confirm that.}}",
  'shell.stop.label.stopping': 'Stopping...',
  'shell.stop.label.again': 'Stop again',
  'shell.stop.label.stop': 'Stop',
  'shell.stop.name.stopping':
    '{hasOrigin, select, true {Stopping playback on {origin}} other {Stopping playback}}',
  'shell.stop.name.again':
    '{hasOrigin, select, true {Stop again, playback on {origin}} other {Stop again, playback}}',
  'shell.stop.name.stop':
    '{hasOrigin, select, true {Stop playback on {origin}} other {Stop playback}}',
  'shell.stop.noAnswer': "We couldn't confirm that playback stopped.",
  'shell.stop.refused': 'Stop failed: {names} refused to stop.',
  'shell.stop.refusedBody': 'The session is kept so nothing starts playing again by itself.',
  'shell.stop.tryAgain': 'Try stop again',
  'shell.playback.sourceSpotify': 'Plays from Spotify',

  'shell.upright.title': 'Turn your phone upright',
  'shell.upright.body': 'motif needs more height than this. Your music plays on.',
  'shell.upright.anyway': 'Use it sideways anyway',
} satisfies AreaMessages<'shell'>;
