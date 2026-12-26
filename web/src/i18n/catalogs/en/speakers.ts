import type { AreaMessages } from '../../catalogTypes';

export const speakers = {
  // List (/speakers)
  'speakers.list.title': 'Speakers',
  'speakers.list.listLabel': 'Speakers',
  'speakers.list.offline': 'Offline',
  'speakers.list.offlineSince': 'Offline, last seen {time}',
  'speakers.list.offlineNever': 'Offline, no heartbeat recorded',
  'speakers.list.inUse': 'In use',
  'speakers.list.playing': 'Playing',
  'speakers.list.online': 'Online',
  'speakers.list.withoutRoom': 'Without a room',
  'speakers.list.filterOn': 'On',
  'speakers.list.filterOff': 'Off',
  'speakers.list.found': '{count, plural, one {# new speaker found} other {# new speakers found}}',
  'speakers.list.noHeartbeat': 'No heartbeat recorded',
  'speakers.list.identityConflict': 'Identity conflict',
  'speakers.detail.identityConflict.title': 'Identity conflict',
  'speakers.detail.identityConflict.body':
    "Another device used this speaker's identity without its credential on {time} from {address}. If you did not reinstall the speaker, check your network.",
  'speakers.list.starting': 'Starting',
  'speakers.list.noRoom': 'No room',
  'speakers.list.loadingStatus': 'Loading speakers.',
  'speakers.list.slowLoad': 'The speakers have not loaded yet.',
  'speakers.list.emptyTitle': 'No speakers yet.',
  'speakers.list.emptyBody': 'A speaker appears here after you add it from the pending speakers.',
  'speakers.list.emptyUserBody': 'Speakers show up here once someone gives you access to them.',
  'speakers.list.emptyAction': 'Go to Pending speakers',
  'speakers.list.count': '{count, plural, one {# speaker} other {# speakers}}',
  'speakers.list.connections': '{online, number} online · {offline, number} offline',
  'speakers.list.filterLabel': 'Connection status',
  'speakers.list.filterAll': 'All',
  'speakers.list.clearFilters': 'Clear filters',
  'speakers.list.noConnectionMatch': 'No speakers match these filters.',
  'speakers.list.otherSpeakers': 'Other speakers',
  'speakers.list.searchLabel': 'Search speakers',
  'speakers.list.searchStatus':
    '{shown} of {total, plural, one {# speaker} other {# speakers}} shown.',
  'speakers.list.noMatch': "No speaker matches ''{query}''.",
  'speakers.list.clearSearch': 'Clear search',
  'speakers.list.opened': '{name} is open.',

  // Detail tabs

  // Detail (/speakers/:id)
  'speakers.settings.label': 'Settings of {name}',
  'speakers.late': '{name}: {text}',
  'speakers.log.title': 'Log',
  'speakers.log.all': 'All entries',
  'speakers.detail.fallbackTitle': 'Speaker',
  'speakers.detail.loadingStatus': 'Loading speaker.',
  'speakers.detail.slowLoad': 'The speaker has not loaded yet.',
  'speakers.detail.notFoundTitle': 'Page not found - motif',
  'speakers.detail.goToList': 'Go to Speakers',
  'speakers.detail.docTitle': '{name} - Speakers - motif',
  'speakers.detail.listDocTitle': 'Speakers - motif',
  'speakers.detail.nowOnline': '{name} is now online.',
  'speakers.detail.nowOffline': '{name} is now offline.',
  'speakers.detail.playbackEnded': 'Playback has ended.',
  'speakers.detail.heartbeatAt': 'Last heartbeat {time}',
  'speakers.detail.renamed': 'Speaker {name} renamed.',
  'speakers.detail.saved': 'Details of {name} saved.',

  // Edit details dialog
  'speakers.edit.title': 'Edit details',
  'speakers.edit.description': 'Change the name or the description of this speaker.',
  'speakers.edit.saving': 'Saving...',
  'speakers.edit.nameRequired': 'Enter a name.',
  'speakers.edit.tooLong': 'Use at most {max} characters.',
  'speakers.edit.nameTaken':
    "A speaker called ''{name}'' already exists. Choose a different name.",
  'speakers.edit.charCount': '{count} of {max}',

  // Saved volume
  'speakers.savedVolume.title': 'Volume at the start',
  'speakers.savedVolume.helpInSession': 'A change also applies to the current playback.',
  'speakers.savedVolume.invalid': 'Volume must be 0 to 100.',
  'speakers.savedVolume.offlineTitle': '{name} is offline.',
  'speakers.savedVolume.offlineBody': 'Check its power and network, then try again.',
  'speakers.savedVolume.disabledReason':
    "{name} is offline. Its saved volume can't be changed right now.",
  'speakers.savedVolume.saving': 'Saving...',

  // Room assignment
  'speakers.room.label': 'Room',
  'speakers.room.loading': 'Loading rooms.',
  'speakers.room.dialogTitle': 'Room of {name}',
  'speakers.room.dialogDescription': 'Choose the room this speaker belongs to.',
  'speakers.room.saving': 'Saving...',
  'speakers.room.hasNone': '{name} has no room.',
  'speakers.room.moved': '{name} moved to {room}.',
  'speakers.room.chosenRoom': 'the chosen room',
  'speakers.room.effectStays': '{speaker} stays in {room}.',
  'speakers.room.effectNone': '{speaker} will have no room.',
  'speakers.room.effectNoneCleared':
    '{speaker} will have no room. Its position on the plan of {room} is cleared.',
  'speakers.room.effectMove': '{speaker} will leave {old} and join {room}.',
  'speakers.room.effectMoveCleared':
    '{speaker} will leave {old} and join {room}. Its position on the plan of {old} is cleared.',
  'speakers.room.effectJoin': '{speaker} will join {room}.',
  'speakers.room.forbidden':
    "You can't change this. You need to be allowed to manage the room or speaker group, each speaker involved and the room a speaker comes from. Ask an administrator.",
  'speakers.room.roomGone': 'That room no longer exists. Choose another room.',
  'speakers.room.targetPlaying':
    "{name} is playing. Its speakers can't change while playback is running on it. Stop the playback first.",
  'speakers.room.targetPlayingGeneric':
    'This cannot change while playback is running on it. Stop the playback first.',
  'speakers.room.currentPlaying': '{name} is playing. Stop its playback first.',
  'speakers.room.targetsPlaying':
    '{count, plural, one {{names} is playing.} other {{names} are playing.}} Choose another room.',

  // Output
  'speakers.mediaPath.title': 'Check the connection',
  'speakers.mediaPath.test': 'Check',
  'speakers.mediaPath.summaryOk': 'Checked {time}. Every stage works.',
  'speakers.mediaPath.summaryProblems': 'Checked {time}. {count, plural, one {# stage needs attention} other {# stages need attention}}.',
  'speakers.mediaPath.controlChannel': 'Control channel',
  'speakers.mediaPath.mediaPort': 'Media port',
  'speakers.mediaPath.mediaClient': 'Media client',
  'speakers.mediaPath.engineVersions': 'Engine versions',
  'speakers.mediaPath.versions': 'Server {server}, speaker {node}',
  'speakers.mediaPath.reachable': 'Reachable',
  'speakers.mediaPath.unreachable': 'Unreachable',
  'speakers.mediaPath.timeout': 'No answer in time',
  'speakers.mediaPath.authenticationFailed': 'Key refused',
  'speakers.mediaPath.invalidAnswer': 'Invalid answer',
  'speakers.mediaPath.notTested': 'Not tested',
  'speakers.mediaPath.connected': 'Connected',
  'speakers.mediaPath.notConnected': 'Not connected',
  'speakers.mediaPath.unknown': 'Unknown',
  'speakers.mediaPath.match': 'Same version',
  'speakers.mediaPath.mismatch': 'Different versions',
  'speakers.mediaPath.hint.unreachable':
    'Check that the speaker is switched on and connected to the network.',
  'speakers.mediaPath.hint.timeout': "Check the speaker's network connection, then test again.",
  'speakers.mediaPath.hint.authenticationFailed':
    "The speaker and the server don't accept each other's key. Pair the speaker again.",
  'speakers.mediaPath.hint.invalidAnswer': "Check that the speaker's software is up to date.",
  'speakers.mediaPath.hint.mediaPort':
    'Check that nothing between the speaker and the server blocks the media port (1704 by default).',
  'speakers.mediaPath.hint.notConnected':
    "Check that the speaker's media client (snapclient) can run, then test again.",
  'speakers.mediaPath.hint.mismatch':
    'Install the same version of snapclient on the speaker as the server runs.',
  'speakers.output.label': 'Output',
  'speakers.output.placeholder': 'Choose an output',
  'speakers.output.loading': 'Loading outputs.',
  'speakers.output.none': 'This speaker offers no outputs.',
  'speakers.output.notIdle':
    'The output can only be changed while the speaker is idle. Stop the playback first.',
  'speakers.output.saving': 'Saving...',
  'speakers.output.noneSelected': 'None selected',
  'speakers.output.chosenOutput': 'the chosen output',
  'speakers.output.toastSet': 'Output of {name} set to {label}.',
  'speakers.output.refused': '{name} refused the request.',
  'speakers.output.refusedBody': 'Try again or check the speaker.',
  'speakers.output.timeout': '{name} did not answer in time.',
  'speakers.output.timeoutBody': 'Check that it is online and try again.',
  'speakers.output.offlineWarning': "Offline: its outputs can't be read.",

  // Removal
  'speakers.remove.action': 'Remove speaker',
  'speakers.remove.removing': 'Removing...',
  'speakers.remove.dialogTitle': 'Remove speaker {name}?',
  'speakers.remove.descIdle':
    '{name} will be removed from motif and from every room, speaker group and permission that mentions it. To use it again, set it up again and add it.',
  'speakers.remove.descAny':
    "Any playback on it will be stopped.{offline, select, yes { {name} is offline, so motif can't confirm that it stopped.} other {}}",
  'speakers.remove.descSelf':
    "{name} is playing. Its playback will be stopped, then {name} will be removed.{offline, select, yes { {name} is offline, so motif can't confirm that it stopped.} other {}}",
  'speakers.remove.descTogether':
    "{name} is playing together with {places}. The playback will be stopped everywhere, then {name} will be removed.{offline, select, yes { {name} is offline, so motif can't confirm that it stopped.} other {}}",
  'speakers.remove.descRoom':
    "{name} is playing as part of room {origin}. The playback of the whole room will be stopped for all its speakers, then {name} will be removed.{offline, select, yes { {name} is offline, so motif can't confirm that it stopped.} other {}}",
  'speakers.remove.descGroup':
    "{name} is playing as part of speaker group {origin}. The playback of the whole speaker group will be stopped for all its speakers, then {name} will be removed.{offline, select, yes { {name} is offline, so motif can't confirm that it stopped.} other {}}",
  'speakers.remove.descRoomGeneric':
    "{name} is playing as part of a room playback. The whole playback will be stopped.{offline, select, yes { {name} is offline, so motif can't confirm that it stopped.} other {}}",
  'speakers.remove.descGroupGeneric':
    "{name} is playing as part of a speaker group playback. The whole playback will be stopped.{offline, select, yes { {name} is offline, so motif can't confirm that it stopped.} other {}}",
  'speakers.remove.aSpeaker': 'A speaker',
  'speakers.remove.toastRemoved': 'Speaker {name} removed.',
  'speakers.remove.toastRemovedStopped': 'Speaker {name} removed. Its playback was stopped.',
  'speakers.remove.toastUnconfirmed':
    "{name} was removed and its playback ended. {names} {count, plural, one {didn't confirm that it stopped. It should go quiet by itself} other {didn't confirm that they stopped. They should go quiet by themselves}} within about 35 seconds, but motif can't confirm that.",
  'speakers.remove.notRemoved':
    '{name} was not removed. {names} refused to stop, so the playback is kept as it is. Try again.',
  'speakers.remove.forbidden':
    "You can't remove {name}. If it is playing for a room or speaker group, you need to be allowed to play on that too. Ask an administrator.",

  // Logs (administrators)
  'speakers.logs.docTitle': 'Logs of {name} - motif',
  'speakers.logs.docTitleLoading': 'Logs - motif',
  'speakers.logs.title': 'Logs of {name}',
  'speakers.logs.thisSpeaker': 'this speaker',
  'speakers.logs.loadingStatus': 'Loading log lines.',
  'speakers.logs.slowLoad': 'The log lines have not loaded yet.',
  'speakers.logs.lineCount': 'Line count',
  'speakers.logs.countOption': '{count, number} lines',
  'speakers.logs.refreshing': 'Refreshing...',
  'speakers.logs.tooMany':
    "The server can't return that many lines at once. Choose fewer lines and refresh.",
  'speakers.logs.offlineNote': '{name} is offline. These are the lines it sent before.',
  'speakers.logs.regionLabel': 'Log lines of {name}',
  'speakers.logs.empty': 'No log lines are stored for {name}.',
  'speakers.logs.showing': 'Showing the last {count, plural, one {# line} other {# lines}}.',
} satisfies AreaMessages<'speakers'>;
