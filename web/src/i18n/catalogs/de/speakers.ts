import { translation } from '../../catalogTypes';
import type { speakers as en } from '../en/speakers';

export const speakers = translation<typeof en>()({
  // List (/speakers)
  'speakers.list.title': 'Lautsprecher',
  'speakers.list.listLabel': 'Lautsprecher',
  'speakers.list.offline': 'Offline',
  'speakers.list.offlineSince': 'Offline, zuletzt gesehen {time}',
  'speakers.list.offlineNever': 'Offline, kein Lebenszeichen erfasst',
  'speakers.list.inUse': 'In Gebrauch',
  'speakers.list.playing': 'Spielt',
  'speakers.list.online': 'Online',
  'speakers.list.withoutRoom': 'Ohne Raum',
  'speakers.list.filterOn': 'An',
  'speakers.list.filterOff': 'Aus',
  'speakers.list.found': '{count, plural, one {# neuer Lautsprecher gefunden} other {# neue Lautsprecher gefunden}}',
  'speakers.list.noHeartbeat': 'Kein Lebenszeichen erfasst',
  'speakers.list.identityConflict': 'Identitätskonflikt',
  'speakers.detail.identityConflict.title': 'Identitätskonflikt',
  'speakers.detail.identityConflict.body':
    'Ein anderes Gerät hat die Identität dieses Lautsprechers am {time} von {address} ohne dessen Zugangsdaten verwendet. Wenn Sie den Lautsprecher nicht neu installiert haben, prüfen Sie Ihr Netzwerk.',
  'speakers.list.starting': 'Startet',
  'speakers.list.noRoom': 'Kein Raum',
  'speakers.list.loadingStatus': 'Lautsprecher werden geladen.',
  'speakers.list.slowLoad': 'Die Lautsprecher sind noch nicht geladen.',
  'speakers.list.emptyTitle': 'Noch keine Lautsprecher.',
  'speakers.list.emptyBody':
    'Ein Lautsprecher erscheint hier, sobald du ihn bei den ausstehenden Lautsprechern hinzugefügt hast.',
  'speakers.list.emptyUserBody': 'Lautsprecher erscheinen hier, sobald du Zugriff auf sie bekommst.',
  'speakers.list.emptyAction': 'Zu den ausstehenden Lautsprechern',
  'speakers.list.count': '{count, plural, one {# Lautsprecher} other {# Lautsprecher}}',
  'speakers.list.connections': '{online, number} online · {offline, number} offline',
  'speakers.list.filterLabel': 'Verbindungsstatus',
  'speakers.list.filterAll': 'Alle',
  'speakers.list.clearFilters': 'Filter zurücksetzen',
  'speakers.list.noConnectionMatch': 'Keine Lautsprecher passen zu diesen Filtern.',
  'speakers.list.otherSpeakers': 'Weitere Lautsprecher',
  'speakers.list.searchLabel': 'Lautsprecher suchen',
  'speakers.list.searchStatus': '{shown} von {total} Lautsprechern angezeigt.',
  'speakers.list.noMatch': "Kein Lautsprecher passt zu „{query}“.",
  'speakers.list.clearSearch': 'Suche zurücksetzen',
  'speakers.list.opened': '{name} ist geöffnet.',

  // Detail tabs

  // Detail (/speakers/:id)
  'speakers.settings.label': 'Einstellungen von {name}',
  'speakers.late': '{name}: {text}',
  'speakers.log.title': 'Protokoll',
  'speakers.log.all': 'Alle Einträge',
  'speakers.detail.fallbackTitle': 'Lautsprecher',
  'speakers.detail.loadingStatus': 'Lautsprecher wird geladen.',
  'speakers.detail.slowLoad': 'Der Lautsprecher ist noch nicht geladen.',
  'speakers.detail.notFoundTitle': 'Seite nicht gefunden - motif',
  'speakers.detail.goToList': 'Zu den Lautsprechern',
  'speakers.detail.docTitle': '{name} - Lautsprecher - motif',
  'speakers.detail.listDocTitle': 'Lautsprecher - motif',
  'speakers.detail.nowOnline': '{name} ist jetzt online.',
  'speakers.detail.nowOffline': '{name} ist jetzt offline.',
  'speakers.detail.playbackEnded': 'Die Wiedergabe ist beendet.',
  'speakers.detail.heartbeatAt': 'Letztes Lebenszeichen {time}',
  'speakers.detail.renamed': 'Lautsprecher {name} umbenannt.',
  'speakers.detail.saved': 'Details von {name} gespeichert.',

  // Edit details dialog
  'speakers.edit.title': 'Details bearbeiten',
  'speakers.edit.description': 'Ändere den Namen oder die Beschreibung dieses Lautsprechers.',
  'speakers.edit.saving': 'Speichern…',
  'speakers.edit.nameRequired': 'Gib einen Namen ein.',
  'speakers.edit.tooLong': 'Verwende höchstens {max} Zeichen.',
  'speakers.edit.nameTaken':
    "Ein Lautsprecher mit dem Namen „{name}“ existiert bereits. Wähle einen anderen Namen.",
  'speakers.edit.charCount': '{count} von {max}',

  // Saved volume
  'speakers.savedVolume.title': 'Lautstärke beim Start',
  'speakers.savedVolume.helpInSession': 'Eine Änderung gilt auch für die laufende Wiedergabe.',
  'speakers.savedVolume.invalid': 'Die Lautstärke muss zwischen 0 und 100 liegen.',
  'speakers.savedVolume.offlineTitle': '{name} ist offline.',
  'speakers.savedVolume.offlineBody':
    'Prüfe Strom und Netzwerk des Lautsprechers und versuche es dann erneut.',
  'speakers.savedVolume.disabledReason':
    '{name} ist offline. Die gespeicherte Lautstärke lässt sich gerade nicht ändern.',
  'speakers.savedVolume.saving': 'Speichern…',

  // Room assignment
  'speakers.room.label': 'Raum',
  'speakers.room.loading': 'Räume werden geladen.',
  'speakers.room.dialogTitle': 'Raum von {name}',
  'speakers.room.dialogDescription': 'Wähle den Raum, zu dem dieser Lautsprecher gehört.',
  'speakers.room.saving': 'Speichern…',
  'speakers.room.hasNone': '{name} hat keinen Raum.',
  'speakers.room.moved': '{name} ist nach {room} gewechselt.',
  'speakers.room.chosenRoom': 'den gewählten Raum',
  'speakers.room.effectStays': '{speaker} bleibt in {room}.',
  'speakers.room.effectNone': '{speaker} hat dann keinen Raum.',
  'speakers.room.effectNoneCleared':
    '{speaker} hat dann keinen Raum. Die Position im Plan von {room} wird entfernt.',
  'speakers.room.effectMove': '{speaker} verlässt {old} und wechselt in {room}.',
  'speakers.room.effectMoveCleared':
    '{speaker} verlässt {old} und wechselt in {room}. Die Position im Plan von {old} wird entfernt.',
  'speakers.room.effectJoin': '{speaker} wechselt in {room}.',
  'speakers.room.forbidden':
    'Das darfst du nicht ändern. Du brauchst die Berechtigung, den Raum oder die Lautsprechergruppe, jeden beteiligten Lautsprecher und den Raum, aus dem ein Lautsprecher kommt, zu verwalten. Wende dich an einen Administrator.',
  'speakers.room.roomGone': 'Dieser Raum existiert nicht mehr. Wähle einen anderen Raum.',
  'speakers.room.targetPlaying':
    'In {name} läuft gerade eine Wiedergabe. Die Lautsprecher können sich nicht ändern, solange sie läuft. Stoppe zuerst die Wiedergabe.',
  'speakers.room.targetPlayingGeneric':
    'Das lässt sich nicht ändern, solange eine Wiedergabe läuft. Stoppe zuerst die Wiedergabe.',
  'speakers.room.currentPlaying':
    'In {name} läuft gerade eine Wiedergabe. Stoppe sie zuerst.',
  'speakers.room.targetsPlaying':
    '{count, plural, one {In {names} läuft gerade eine Wiedergabe.} other {In {names} laufen gerade Wiedergaben.}} Wähle einen anderen Raum.',

  // Output
  'speakers.mediaPath.title': 'Verbindung prüfen',
  'speakers.mediaPath.test': 'Prüfen',
  'speakers.mediaPath.summaryOk': 'Geprüft {time}. Jede Stufe funktioniert.',
  'speakers.mediaPath.summaryProblems': 'Geprüft {time}. {count, plural, one {# Stufe braucht Aufmerksamkeit} other {# Stufen brauchen Aufmerksamkeit}}.',
  'speakers.mediaPath.controlChannel': 'Steuerkanal',
  'speakers.mediaPath.mediaPort': 'Medienport',
  'speakers.mediaPath.mediaClient': 'Medienclient',
  'speakers.mediaPath.engineVersions': 'Engine-Versionen',
  'speakers.mediaPath.versions': 'Server {server}, Lautsprecher {node}',
  'speakers.mediaPath.reachable': 'Erreichbar',
  'speakers.mediaPath.unreachable': 'Nicht erreichbar',
  'speakers.mediaPath.timeout': 'Keine rechtzeitige Antwort',
  'speakers.mediaPath.authenticationFailed': 'Schlüssel abgelehnt',
  'speakers.mediaPath.invalidAnswer': 'Ungültige Antwort',
  'speakers.mediaPath.notTested': 'Nicht getestet',
  'speakers.mediaPath.connected': 'Verbunden',
  'speakers.mediaPath.notConnected': 'Nicht verbunden',
  'speakers.mediaPath.unknown': 'Unbekannt',
  'speakers.mediaPath.match': 'Gleiche Version',
  'speakers.mediaPath.mismatch': 'Verschiedene Versionen',
  'speakers.mediaPath.hint.unreachable':
    'Prüfe, ob der Lautsprecher eingeschaltet und mit dem Netzwerk verbunden ist.',
  'speakers.mediaPath.hint.timeout':
    'Prüfe die Netzwerkverbindung des Lautsprechers und teste dann erneut.',
  'speakers.mediaPath.hint.authenticationFailed':
    'Lautsprecher und Server akzeptieren den Schlüssel des anderen nicht. Kopple den Lautsprecher neu.',
  'speakers.mediaPath.hint.invalidAnswer':
    'Prüfe, ob die Software des Lautsprechers aktuell ist.',
  'speakers.mediaPath.hint.mediaPort':
    'Prüfe, ob zwischen Lautsprecher und Server etwas den Medienport blockiert (Standard: 1704).',
  'speakers.mediaPath.hint.notConnected':
    'Prüfe, ob der Medienclient (snapclient) des Lautsprechers laufen kann, und teste dann erneut.',
  'speakers.mediaPath.hint.mismatch':
    'Installiere auf dem Lautsprecher dieselbe Version von snapclient wie auf dem Server.',
  'speakers.output.label': 'Ausgang',
  'speakers.output.placeholder': 'Ausgang wählen',
  'speakers.output.loading': 'Ausgänge werden geladen.',
  'speakers.output.none': 'Dieser Lautsprecher bietet keine Ausgänge an.',
  'speakers.output.notIdle':
    'Der Ausgang lässt sich nur ändern, solange der Lautsprecher nichts spielt. Stoppe zuerst die Wiedergabe.',
  'speakers.output.saving': 'Speichern…',
  'speakers.output.noneSelected': 'Keiner gewählt',
  'speakers.output.chosenOutput': 'den gewählten Ausgang',
  'speakers.output.toastSet': 'Ausgang von {name} auf {label} gesetzt.',
  'speakers.output.refused': '{name} hat die Anfrage abgelehnt.',
  'speakers.output.refusedBody': 'Versuche es erneut oder prüfe den Lautsprecher.',
  'speakers.output.timeout': '{name} hat nicht rechtzeitig geantwortet.',
  'speakers.output.timeoutBody': 'Prüfe, ob er online ist, und versuche es erneut.',
  'speakers.output.offlineWarning': 'Offline: die Ausgänge lassen sich nicht lesen.',

  // Removal
  'speakers.remove.action': 'Lautsprecher entfernen',
  'speakers.remove.removing': 'Entfernen…',
  'speakers.remove.dialogTitle': 'Lautsprecher {name} entfernen?',
  'speakers.remove.descIdle':
    '{name} wird aus motif und aus jedem Raum, jeder Lautsprechergruppe und jeder Berechtigung entfernt, in der er vorkommt. Um ihn wieder zu nutzen, richte ihn neu ein und füge ihn hinzu.',
  'speakers.remove.descAny':
    'Jede Wiedergabe auf ihm wird gestoppt.{offline, select, yes { {name} ist offline, deshalb kann motif nicht bestätigen, dass sie gestoppt wurde.} other {}}',
  'speakers.remove.descSelf':
    '{name} spielt gerade. Die Wiedergabe wird gestoppt, danach wird {name} entfernt.{offline, select, yes { {name} ist offline, deshalb kann motif nicht bestätigen, dass sie gestoppt wurde.} other {}}',
  'speakers.remove.descTogether':
    '{name} spielt gerade zusammen mit {places}. Die Wiedergabe wird überall gestoppt, danach wird {name} entfernt.{offline, select, yes { {name} ist offline, deshalb kann motif nicht bestätigen, dass sie gestoppt wurde.} other {}}',
  'speakers.remove.descRoom':
    '{name} spielt als Teil des Raums {origin}. Die Wiedergabe des ganzen Raums wird für alle seine Lautsprecher gestoppt, danach wird {name} entfernt.{offline, select, yes { {name} ist offline, deshalb kann motif nicht bestätigen, dass die Wiedergabe gestoppt wurde.} other {}}',
  'speakers.remove.descGroup':
    '{name} spielt als Teil der Lautsprechergruppe {origin}. Die Wiedergabe der ganzen Lautsprechergruppe wird für alle ihre Lautsprecher gestoppt, danach wird {name} entfernt.{offline, select, yes { {name} ist offline, deshalb kann motif nicht bestätigen, dass die Wiedergabe gestoppt wurde.} other {}}',
  'speakers.remove.descRoomGeneric':
    '{name} spielt als Teil einer Raum-Wiedergabe. Die ganze Wiedergabe wird gestoppt.{offline, select, yes { {name} ist offline, deshalb kann motif nicht bestätigen, dass sie gestoppt wurde.} other {}}',
  'speakers.remove.descGroupGeneric':
    '{name} spielt als Teil einer Wiedergabe einer Lautsprechergruppe. Die ganze Wiedergabe wird gestoppt.{offline, select, yes { {name} ist offline, deshalb kann motif nicht bestätigen, dass sie gestoppt wurde.} other {}}',
  'speakers.remove.aSpeaker': 'Ein Lautsprecher',
  'speakers.remove.toastRemoved': 'Lautsprecher {name} entfernt.',
  'speakers.remove.toastRemovedStopped':
    'Lautsprecher {name} entfernt. Seine Wiedergabe wurde gestoppt.',
  'speakers.remove.toastUnconfirmed':
    '{name} wurde entfernt und seine Wiedergabe beendet. {count, plural, one {{names} hat nicht bestätigt, dass die Wiedergabe gestoppt wurde. Er sollte innerhalb von etwa 35 Sekunden von selbst verstummen} other {{names} haben nicht bestätigt, dass die Wiedergabe gestoppt wurde. Sie sollten innerhalb von etwa 35 Sekunden von selbst verstummen}}, aber motif kann das nicht bestätigen.',
  'speakers.remove.notRemoved':
    '{name} wurde nicht entfernt. {count, plural, one {{names} hat das Stoppen verweigert} other {{names} haben das Stoppen verweigert}}, deshalb bleibt die Wiedergabe unverändert. Versuche es erneut.',
  'speakers.remove.forbidden':
    'Du darfst {name} nicht entfernen. Wenn er für einen Raum oder eine Lautsprechergruppe spielt, brauchst du auch dort die Berechtigung zum Abspielen. Wende dich an einen Administrator.',

  // Logs (administrators)
  'speakers.logs.docTitle': 'Protokoll von {name} - motif',
  'speakers.logs.docTitleLoading': 'Protokoll - motif',
  'speakers.logs.title': 'Protokoll von {name}',
  'speakers.logs.thisSpeaker': 'diesen Lautsprecher',
  'speakers.logs.loadingStatus': 'Protokollzeilen werden geladen.',
  'speakers.logs.slowLoad': 'Die Protokollzeilen sind noch nicht geladen.',
  'speakers.logs.lineCount': 'Anzahl der Zeilen',
  'speakers.logs.countOption': '{count, number} Zeilen',
  'speakers.logs.refreshing': 'Aktualisieren…',
  'speakers.logs.tooMany':
    'Der Server kann nicht so viele Zeilen auf einmal liefern. Wähle weniger Zeilen und aktualisiere.',
  'speakers.logs.offlineNote':
    '{name} ist offline. Das sind die Zeilen, die er zuvor gesendet hat.',
  'speakers.logs.regionLabel': 'Protokollzeilen für {name}',
  'speakers.logs.empty': 'Für {name} sind keine Protokollzeilen gespeichert.',
  'speakers.logs.showing':
    '{count, plural, one {Die letzte Zeile wird angezeigt.} other {Die letzten # Zeilen werden angezeigt.}}',
});
