import { translation } from '../../catalogTypes';
import type { shell as en } from '../en/shell';

export const shell = translation<typeof en>()({
  'shell.nav.label': 'Hauptnavigation',
  'shell.nav.rooms': 'Start',
  'shell.nav.playing': 'Läuft',
  'shell.nav.playingCount': '{count} Wiedergaben laufen',
  'shell.nav.library': 'Bibliothek',
  'shell.nav.speakers': 'Lautsprecher',
  'shell.nav.more': 'Mehr',
  'shell.nav.profile': 'Profil',
  'shell.nav.administration': 'Verwaltung',
  'shell.nav.pendingSpeakers': 'neue Lautsprecher',
  'shell.nav.search': 'Suche',
  'shell.nav.searchKey': '{isApple, select, true {⌘K} other {Strg K}}',
  'shell.search.title': 'Alles durchsuchen',
  'shell.search.field': '{hasLibrary, select, true {Räume, Seiten, Musik} other {Räume und Seiten}}',
  'shell.search.results': 'Ergebnisse',
  'shell.search.rooms': 'Räume und Lautsprecher',
  'shell.search.pages': 'Seiten',
  'shell.search.songsIn': 'Titel, spielen in {place}',

  'shell.topBar.brand': 'motif',
  'shell.topBar.administrator': 'Administrator',
  'shell.topBar.standardUser': 'Standardbenutzer',

  'shell.boot.loadingTitle': 'motif wird geladen',
  'shell.boot.loadingStatus': 'motif wird geladen.',

  'shell.title.format': '{screen} - motif',
  'shell.title.signIn': 'Anmelden',
  'shell.title.signUp': 'Registrieren',
  'shell.title.forgotPassword': 'Passwort vergessen',
  'shell.title.recoverLink': 'Mit einem Link wiederherstellen',
  'shell.title.signInSessions': 'Anmeldesitzungen',
  'shell.title.playback': 'Läuft',
  'shell.title.administration': 'Verwaltung',
  'shell.title.users': 'Benutzer',
  'shell.title.user': 'Benutzer',
  'shell.title.invitations': 'Einladungen',
  'shell.title.pendingSpeakers': 'Neue Lautsprecher',
  'shell.title.userGroups': 'Benutzergruppen',
  'shell.title.userGroup': 'Benutzergruppe',
  'shell.title.libraries': 'Bibliotheken',
  'shell.title.connectionError': 'Verbindungsfehler',

  'shell.toast.sessionEnded': 'Die Wiedergabe ist beendet.',
  'shell.toast.sessionEndedNamed': 'Die Wiedergabe in {name} ist beendet.',
  'shell.toast.sessionsEnded': '{count} Wiedergaben sind beendet.',
  'shell.toast.speakerOffline': 'Lautsprecher {name} ist offline.',
  'shell.toast.speakersOffline': '{count} Lautsprecher sind offline.',

  'shell.updated.title': 'motif wurde aktualisiert.',
  'shell.updated.body': 'Beim Neuladen spielt die Musik weiter.',
  'shell.updated.reload': 'Neu laden',

  'shell.playbackBar.selectionEnded': 'Andere Wiedergabe wählen',
  'shell.playbackBar.label': 'Jetzt läuft',
  'shell.playbackBar.session': 'Wiedergabe in {name}',
  'shell.playbackBar.all': 'Alles, was gerade läuft',
  'shell.playbackBar.entry': '{name}: {song}',
  'shell.playbackBar.volume': 'Lautstärke in {name}',
  'shell.playbackBar.comparePhone': 'Vergleiche die Zahl auf deinem Handy.',
  'shell.playbackBar.openPlayback': 'Wiedergabe öffnen',

  'shell.playback.originFallback': 'Wiedergabe',
  'shell.playback.sourceBluetooth': 'Bluetooth',
  'shell.playback.sourceFile': 'Songs',
  'shell.playback.status.starting': 'Startet',
  'shell.playback.status.stopping': 'Stoppt',
  'shell.playback.status.ending': 'Endet',
  'shell.playback.status.waiting': 'Wartet auf ein Handy',
  'shell.playback.status.playing': 'Spielt',
  'shell.playback.status.paused': 'Pausiert',
  'shell.playback.status.reconnectWait': 'Handy getrennt',
  'shell.playback.status.filesWait': 'Musik nicht erreichbar',
  'shell.playback.status.sourceError': 'Quelle ausgefallen',
  'shell.playback.startedBy': '{name}, seit {time}',
  'shell.playback.startedAt': 'Seit {time}',

  'shell.fileControl.aSpeaker': 'Ein Lautsprecher',
  'shell.fileControl.unconfirmedPause':
    '{count, plural, one {{who} hat} other {{who} haben}} die Pause nicht bestätigt. Es läuft vielleicht noch.',
  'shell.fileControl.unconfirmedResume':
    '{count, plural, one {{who} hat} other {{who} haben}} nicht bestätigt. Die Wiedergabe ist vielleicht noch pausiert.',
  'shell.fileControl.rateLimited':
    'Zu viele Anfragen. Warte {seconds, plural, one {# Sekunde} other {# Sekunden}} und versuche es dann noch einmal.',
  'shell.fileControl.label.pause': 'Pause',
  'shell.fileControl.label.resume': 'Fortsetzen',
  'shell.fileControl.name.pause':
    '{hasOrigin, select, true {Wiedergabe in {origin} pausieren} other {Wiedergabe pausieren}}',
  'shell.fileControl.name.resume':
    '{hasOrigin, select, true {Wiedergabe in {origin} fortsetzen} other {Wiedergabe fortsetzen}}',
  'shell.fileControl.unconfirmedNext':
    '{count, plural, one {{who} hat} other {{who} haben}} den Wechsel nicht bestätigt. Es spielt vielleicht noch derselbe Song.',
  'shell.fileControl.unconfirmedSeek':
    '{count, plural, one {{who} hat} other {{who} haben}} die neue Position nicht bestätigt. Es spielt vielleicht noch an der alten Stelle.',
  'shell.fileControl.label.next': 'Weiter',
  'shell.fileControl.label.nexting': 'Wechselt…',
  'shell.fileControl.name.next':
    '{hasOrigin, select, true {Nächsten Song auf {origin} abspielen} other {Nächsten Song abspielen}}',
  'shell.fileControl.name.nexting':
    '{hasOrigin, select, true {Weiter zum nächsten Song in {origin}} other {Weiter zum nächsten Song}}',
  'shell.playbackBar.lastFile': 'Das ist der letzte Song',

  'shell.stop.ended': 'Diese Wiedergabe ist beendet oder für dich nicht mehr verfügbar.',
  'shell.stop.stopped':
    '{hasTarget, select, true {Wiedergabe in {target} gestoppt.} other {Wiedergabe gestoppt.}}',
  'shell.stop.otherSpeakers': '{count, plural, one {# weiterer Lautsprecher} other {# weitere Lautsprecher}}',
  'shell.stop.unconfirmed':
    '{count, plural, one {{names} hat nicht bestätigt, dass er gestoppt ist. Er sollte innerhalb von etwa 35 Sekunden von selbst leise werden, aber motif kann das nicht bestätigen.} other {{names} haben nicht bestätigt, dass sie gestoppt sind. Sie sollten innerhalb von etwa 35 Sekunden von selbst leise werden, aber motif kann das nicht bestätigen.}}',
  'shell.stop.label.stopping': 'Stoppt…',
  'shell.stop.label.again': 'Erneut stoppen',
  'shell.stop.label.stop': 'Stopp',
  'shell.stop.name.stopping':
    '{hasOrigin, select, true {Wiedergabe in {origin} wird gestoppt} other {Wiedergabe wird gestoppt}}',
  'shell.stop.name.again':
    '{hasOrigin, select, true {Erneut stoppen, Wiedergabe in {origin}} other {Erneut stoppen, Wiedergabe}}',
  'shell.stop.name.stop':
    '{hasOrigin, select, true {Stopp: Wiedergabe in {origin}} other {Stopp: Wiedergabe}}',
  'shell.stop.noAnswer': 'Wir konnten nicht bestätigen, dass die Wiedergabe gestoppt ist.',
  'shell.stop.refused':
    '{count, plural, one {Stoppen fehlgeschlagen: {names} hat das Stoppen abgelehnt.} other {Stoppen fehlgeschlagen: {names} haben das Stoppen abgelehnt.}}',
  'shell.stop.refusedBody':
    'Die Sitzung bleibt erhalten, damit nicht von selbst wieder etwas zu spielen beginnt.',
  'shell.stop.tryAgain': 'Stoppen wiederholen',
  'shell.playback.sourceSpotify': 'Spielt von Spotify',

  'shell.upright.title': 'Dreh dein Handy hochkant',
  'shell.upright.body': 'motif braucht mehr Höhe. Deine Musik läuft weiter.',
  'shell.upright.anyway': 'Trotzdem quer benutzen',
});
