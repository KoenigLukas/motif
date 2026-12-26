import { translation } from '../../catalogTypes';
import type { rooms as en } from '../en/rooms';

export const rooms = translation<typeof en>()({
  // List (/rooms)
  'rooms.list.emptyAdminBody': 'Erstelle einen Raum.',
  'rooms.list.pendingSpeakers':
    '{count, plural, one {# Lautsprecher wartet} other {# Lautsprecher warten}} auf Freigabe',
  'rooms.list.reviewPending': 'Prüfen',
  'rooms.list.clearSearch': 'Suche löschen',
  'rooms.list.created': 'Raum {name} erstellt.',
  'rooms.list.starting': 'Startet',

  'rooms.list.playAgainOn': 'Erneut abspielen auf {room}: {name}',

  // Shared by the create and edit dialogs
  'rooms.form.tooLong': 'Verwende höchstens {max} Zeichen.',
  'rooms.form.nameEmpty': 'Gib einen Namen ein.',
  'rooms.form.nameTaken': "Ein Raum namens „{name}“ existiert bereits. Wähle einen anderen Namen.",
  'rooms.form.counter': '{count} von {max}',
  'rooms.create.title': 'Raum erstellen',
  'rooms.create.description': 'Gib dem Raum einen Namen und wähle sein Symbol. Die Lautsprecher fügst du im nächsten Schritt hinzu.',
  'rooms.create.creating': 'Wird erstellt…',
  'rooms.edit.title': 'Details bearbeiten',
  'rooms.edit.description': 'Ändere den Namen, die Beschreibung oder das Symbol dieses Raums.',
  'rooms.edit.saving': 'Wird gespeichert…',
  // Delete with typed changes, also for a speaker group
  'rooms.edit.unsaved': 'Deine Änderungen an {name} sind nicht gespeichert.',

  // Detail
  'rooms.detail.kicker': 'Raum',
  'rooms.detail.titleNotFound': 'Seite nicht gefunden - motif',
  'rooms.detail.titleLoading': 'Räume - motif',
  'rooms.detail.documentTitle': '{name} - Räume - motif',
  'rooms.detail.goToRooms': 'Zur Startseite',
  'rooms.detail.renamed': 'Raum in {name} umbenannt.',
  'rooms.detail.detailsSaved': 'Details von {name} gespeichert.',
  'rooms.detail.loading': 'Raum wird geladen.',
  'rooms.detail.slowLoading': 'Der Raum ist noch nicht geladen.',
  'rooms.detail.roomPlan': 'Raumplan',
  'rooms.detail.editPlan': 'Raumplan bearbeiten',
  'rooms.detail.drawPlan': 'Plan zeichnen',
  'rooms.detail.planFailed': 'Der Raumplan konnte nicht geladen werden.',
  'rooms.detail.quiet': 'Gerade still',
  'rooms.detail.speakerMenu': 'Weitere Aktionen für {name}',

  // Delete room
  'rooms.delete.action': 'Raum löschen',
  'rooms.delete.deleting': 'Wird gelöscht…',
  'rooms.delete.dialogTitle': 'Raum {name} löschen?',
  'rooms.delete.playingStops':
    '{name} spielt gerade. Die Wiedergabe wird auf allen Lautsprechern gestoppt, danach wird der Raum gelöscht.',
  'rooms.delete.playingTogether':
    '{name} spielt gerade zusammen mit {places}. Die Wiedergabe wird überall gestoppt, danach wird der Raum gelöscht.',
  'rooms.delete.noSpeakersStops': '{name} hat keine Lautsprecher.',
  'rooms.delete.noSpeakersDeleted': '{name} hat keine Lautsprecher. {name} wird gelöscht.',
  'rooms.delete.accessRemoved': 'Zugriffe, die für den Raum vergeben wurden, werden entfernt.',
  'rooms.delete.willBeDeleted': '{name} wird gelöscht.',
  'rooms.delete.speakersNoRoom':
    '{count, plural, one {# Lautsprecher hat} other {# Lautsprecher haben}} danach keinen Raum.',
  'rooms.delete.speakersStay':
    'Die Lautsprecher bleiben in motif, ebenso ihre anderen Lautsprechergruppen.',
  'rooms.delete.memberOffline':
    '{name} ist offline, daher kann motif nicht bestätigen, dass die Wiedergabe gestoppt wurde.',
  'rooms.delete.startedElsewhere':
    'Wiedergaben, die anderswo auf seinen Lautsprechern gestartet wurden, werden nicht gestoppt.',
  'rooms.delete.startedOnRoom':
    'Wiedergaben, die in einem anderen Raum gestartet wurden, werden nicht gestoppt.',
  'rooms.delete.startedOnGroup':
    'Wiedergaben, die auf der Lautsprechergruppe {groupName} gestartet wurden, werden nicht gestoppt.',
  'rooms.delete.startedOnOther':
    'Wiedergaben, die auf einem Lautsprecher oder einer Lautsprechergruppe gestartet wurden, werden nicht gestoppt.',
  'rooms.delete.deleted': 'Raum {name} gelöscht.',
  'rooms.delete.deletedStopped': 'Raum {name} gelöscht. Die Wiedergabe wurde gestoppt.',
  'rooms.delete.warningTitle': 'Raum {name} wurde gelöscht. Die Wiedergabe wurde gestoppt.',
  'rooms.delete.unconfirmedOnline':
    '{name} hat das Stoppen nicht bestätigt. Er sollte innerhalb von etwa 35 Sekunden von selbst verstummen, aber motif kann das nicht bestätigen.',
  'rooms.delete.aSpeaker': 'Ein Lautsprecher',
  'rooms.delete.refused':
    '{name} wurde nicht gelöscht. Das Stoppen wurde verweigert von: {names}. Die Wiedergabe bleibt daher unverändert. Versuche es erneut.',
  'rooms.delete.stopFailed':
    '{name} wurde nicht gelöscht. Die Wiedergabe konnte nicht gestoppt werden und bleibt daher unverändert. Versuche es erneut.',

  // Room plan page
  'rooms.plan.title': 'Raumplan',
  'rooms.plan.documentTitle': 'Raumplan - {name} - motif',
  'rooms.plan.titleLoading': 'Raumplan - motif',
  'rooms.plan.loading': 'Raumplan wird geladen.',
  'rooms.plan.slowLoading': 'Der Raumplan ist noch nicht geladen.',
  'rooms.plan.heading': 'Plan',
  'rooms.plan.changeSize': 'Größe ändern',
  'rooms.plan.deletedElsewhere': 'Der Plan von {name} wurde gelöscht.',
  'rooms.plan.empty': '{name} hat noch keinen Raumplan.',
  'rooms.plan.emptyBody': 'Erstelle einen Plan, um zu zeigen, wo die Lautsprecher stehen.',
  'rooms.plan.create': 'Plan erstellen',
  'rooms.plan.controlsFailed': 'Die Positionssteuerung konnte nicht geladen werden.',
  'rooms.plan.createdToast':
    '{cleared, plural, =0 {Plan von {name} erstellt.} one {Plan von {name} erstellt. # Position wurde gelöscht.} other {Plan von {name} erstellt. # Positionen wurden gelöscht.}}',
  'rooms.plan.resizedToast':
    '{cleared, plural, =0 {Plan von {name} angepasst.} one {Plan von {name} angepasst. # Position wurde gelöscht.} other {Plan von {name} angepasst. # Positionen wurden gelöscht.}}',
  'rooms.plan.deletedToast': 'Plan von {name} gelöscht.',
  'rooms.plan.clearPosition': 'Position löschen',

  // Units and measurements (numbers go through intl)
  'rooms.plan.unitMetres': 'm',
  'rooms.plan.sizeText': '{width} m breit, {height} m tief',
  'rooms.plan.sizeSentence': '{width} m breit und {height} m tief',
  'rooms.plan.positionText': '{x} m von links, {y} m von unten',
  'rooms.plan.positionShort': 'Links {x} m, unten {y} m',
  'rooms.plan.speakerCount': '{count, plural, one {# Lautsprecher} other {# Lautsprecher}}',
  'rooms.plan.planIs': 'Der Plan ist {size}.',
  'rooms.plan.notANumber': 'Gib eine Zahl in Metern ein, zum Beispiel {example}.',
  'rooms.plan.edge.left': 'Am linken Rand.',
  'rooms.plan.edge.right': 'Am rechten Rand.',
  'rooms.plan.edge.top': 'Am oberen Rand.',
  'rooms.plan.edge.bottom': 'Am unteren Rand.',

  // Drawing
  'rooms.plan.description':
    'Plan von {name}, {width} m breit und {height} m tief. {placed} von {total, plural, one {# Lautsprecher} other {# Lautsprechern}} platziert.',
  'rooms.plan.markPlaying': 'Spielt',
  'rooms.plan.markInUse': 'In Benutzung',

  // Speaker list under the plan
  'rooms.plan.speakersHeading': 'Lautsprecher ({count})',
  'rooms.plan.noMembers': 'Noch keine Lautsprecher in diesem Raum.',
  'rooms.plan.goToRoom': 'Zu {name}',

  // Moving speakers
  'rooms.plan.notPlaced': 'Nicht platziert',
  'rooms.plan.exactPosition': 'Genaue Position',
  'rooms.plan.saving': 'Wird gespeichert',
  'rooms.plan.unsaved': 'Nicht gespeichert',
  'rooms.plan.undo': 'Rückgängig',
  'rooms.plan.undone': 'Rückgängig gemacht. {name} steht wieder bei {position}.',
  'rooms.plan.undoneNone': 'Rückgängig gemacht. {name} ist nicht mehr auf dem Plan.',
  'rooms.plan.failed': '{name}: {reason}',
  'rooms.plan.hint':
    'Tippe auf den Plan, um {name} dorthin zu setzen, oder nutze die Pfeiltasten und drücke die Eingabetaste.',
  'rooms.plan.help':
    'Drücke, um auszuwählen. Tippe dann auf den Plan oder nutze die Pfeiltasten, mit Umschalt um 1 m, und speichere mit der Eingabetaste. Escape geht zurück.',

  // Delete plan
  'rooms.plan.deleteAction': 'Plan löschen',
  'rooms.plan.deleting': 'Wird gelöscht…',
  'rooms.plan.deleteTitle': 'Plan von {name} löschen?',
  'rooms.plan.deleteText':
    '{count, plural, =0 {Der Plan wird entfernt. Es ist kein Lautsprecher darauf platziert.} one {Der Plan und die Position von 1 Lautsprecher werden entfernt. Der Lautsprecher bleibt in {roomName}.} other {Der Plan und die Positionen von # Lautsprechern werden entfernt. Die Lautsprecher bleiben in {roomName}.}}',

  // Position dialog
  'rooms.plan.position.title': 'Position von {name}',
  'rooms.plan.position.left': 'Von links, in Metern',
  'rooms.plan.position.bottom': 'Von unten, in Metern',
  'rooms.plan.position.outOfRange': 'Verwende einen Wert von 0 m bis {max} m.',

  // Size dialog
  'rooms.plan.size.createTitle': 'Plan für {name} erstellen',
  'rooms.plan.size.changeTitle': 'Größe des Plans ändern',
  'rooms.plan.size.help':
    'Von {min} m bis {max} m. Der Plan ist ein einfaches Rechteck in der Draufsicht.',
  'rooms.plan.size.range': 'Verwende eine Größe von {min} m bis {max} m.',
  'rooms.plan.size.width': 'Breite in Metern',
  'rooms.plan.size.depth': 'Tiefe in Metern',
  'rooms.plan.size.enterWidth': 'Gib die Breite ein.',
  'rooms.plan.size.enterDepth': 'Gib die Tiefe ein.',
  'rooms.plan.size.nowIs': 'Der Plan ist jetzt {size}.',
  'rooms.plan.size.shrinkTitle': 'Plan verkleinern?',
  'rooms.plan.size.shrinkText':
    '{count, plural, one {1 Lautsprecher liegt außerhalb der neuen Größe: {names}. Seine Position wird gelöscht. Er bleibt in {roomName}.} other {# Lautsprecher liegen außerhalb der neuen Größe: {names}. Ihre Positionen werden gelöscht. Sie bleiben in {roomName}.}}',

  // Placing mode
  'rooms.plan.placing.at': '{name}: {position}.',
  'rooms.plan.placing.placed': '{name} platziert, {position}.',
  'rooms.plan.placing.cancelled': '{name} bleibt, wo er war. Nichts wurde geändert.',
  'rooms.plan.placing.cleared': 'Position von {name} gelöscht. {name} bleibt in {roomName}.',
  'rooms.plan.placing.leftRoom': '{name} ist nicht mehr in {roomName}. Die Position wurde gelöscht.',
  'rooms.plan.placing.movedInside':
    'Der Plan ist jetzt {size}. Die Vorschau von {name} wurde nach innen verschoben: {position}.',
  'rooms.plan.placing.movedElsewhere':
    'Jemand anderes hat {name} verschoben. Beim Speichern landet er dort, wo du ihn hingesetzt hast.',
  'rooms.plan.placing.reloadPlan': 'Lade den Plan neu.',
  'rooms.plan.placing.forbidden':
    'Du kannst {speakerName} auf diesem Plan nicht verschieben. Du brauchst die Berechtigung, sowohl {speakerName} als auch {roomName} zu verwalten.',
  'rooms.plan.placing.outside':
    'Dieser Punkt liegt außerhalb des Plans, der jetzt {size} ist. Wähle einen Punkt innerhalb des Plans.',
});
