import { translation } from '../../catalogTypes';
import type { speakerGroups as en } from '../en/speakerGroups';

export const speakerGroups = translation<typeof en>()({
  // List
  'speakerGroups.list.created': 'Lautsprechergruppe {name} erstellt.',

  // Detail
  'speakerGroups.detail.kicker': 'Lautsprechergruppe',
  'speakerGroups.detail.notFoundTitle': 'Seite nicht gefunden - motif',
  'speakerGroups.detail.docTitle': '{name} - Lautsprechergruppen - motif',
  'speakerGroups.detail.listDocTitle': 'Lautsprechergruppen - motif',
  'speakerGroups.detail.loadingStatus': 'Lautsprechergruppe wird geladen.',
  'speakerGroups.detail.slowLoad': 'Die Lautsprechergruppe ist noch nicht geladen.',
  'speakerGroups.detail.renamed': 'Lautsprechergruppe in {name} umbenannt.',
  'speakerGroups.detail.detailsSaved': 'Details von {name} gespeichert.',

  // Create dialog
  'speakerGroups.create.title': 'Lautsprechergruppe erstellen',
  'speakerGroups.create.descriptionAdmin':
    'Gib der Lautsprechergruppe einen Namen und wähle ihr Symbol. Du kannst ihre Lautsprecher jetzt wählen oder später hinzufügen.',
  'speakerGroups.create.descriptionUser':
    'Gib der Lautsprechergruppe einen Namen und wähle ihr Symbol und ihre Lautsprecher.',
  'speakerGroups.create.creating': 'Wird erstellt…',
  'speakerGroups.create.forbidden':
    'Du kannst aus diesen Lautsprechern keine Lautsprechergruppe erstellen. Du musst jeden Lautsprecher verwalten dürfen, den du hinzufügst.',
  'speakerGroups.create.speakerGone':
    'Ein gewählter Lautsprecher ist nicht mehr verfügbar. Wähle erneut.',
  'speakerGroups.create.noLongerOffered':
    '{count, plural, one {# Lautsprecher wird} other {# Lautsprecher werden}} nicht mehr angeboten.',
  'speakerGroups.create.chooseOne': 'Wähle mindestens einen Lautsprecher.',
  'speakerGroups.create.speakersLoadFailed': 'Die Lautsprecher konnten nicht geladen werden.',
  'speakerGroups.create.loadingSpeakers': 'Lautsprecher werden geladen.',
  'speakerGroups.create.slowSpeakers': 'Die Lautsprecher sind noch nicht geladen.',
  'speakerGroups.create.pickerLabelAdmin': 'Lautsprecher (für Administratoren optional)',
  'speakerGroups.create.pickerLabelUser': 'Lautsprecher, die du verwalten kannst',
  'speakerGroups.create.pickerSearch': 'Lautsprecher suchen',
  'speakerGroups.create.pickerEmpty': 'Keine Lautsprecher, die du verwalten kannst.',

  // Shared by the create and edit dialogs
  'speakerGroups.form.nameTooLong': 'Verwende höchstens {max} Zeichen.',
  'speakerGroups.form.nameEmpty': 'Gib einen Namen ein.',
  'speakerGroups.form.descriptionTooLong': 'Verwende höchstens {max} Zeichen.',
  'speakerGroups.form.nameTaken':
    'Eine Lautsprechergruppe namens „{name}“ gibt es schon. Wähle einen anderen Namen.',
  'speakerGroups.form.name': 'Name',
  'speakerGroups.form.description': 'Beschreibung',
  'speakerGroups.form.descriptionCount': '{count} von {max}',

  // Edit dialog
  'speakerGroups.edit.title': 'Details bearbeiten',
  'speakerGroups.edit.description':
    'Ändere den Namen, die Beschreibung oder das Symbol dieser Lautsprechergruppe.',
  'speakerGroups.edit.saving': 'Wird gespeichert…',

  // Delete
  'speakerGroups.delete.heading': 'Lautsprechergruppe löschen',
  'speakerGroups.delete.dialogTitle': 'Lautsprechergruppe {name} löschen?',
  'speakerGroups.delete.deleting': 'Wird gelöscht…',
  'speakerGroups.delete.unknownSpeaker': 'Ein Lautsprecher',
  'speakerGroups.delete.playingStop':
    '{name} spielt gerade. Die Wiedergabe wird gestoppt, danach wird die Lautsprechergruppe gelöscht.',
  'speakerGroups.delete.playingTogether':
    '{name} spielt gerade zusammen mit {places}. Die Wiedergabe wird überall gestoppt, danach wird die Lautsprechergruppe gelöscht.',
  'speakerGroups.delete.willDelete': '{name} wird gelöscht.',
  'speakerGroups.delete.noSpeakers': '{name} hat keine Lautsprecher.',
  'speakerGroups.delete.speakersStay':
    '{count, plural, one {Ihr 1 Lautsprecher bleibt in motif und in seinem Raum.} other {Ihre # Lautsprecher bleiben in motif und in ihren Räumen.}}',
  'speakerGroups.delete.accessLost':
    'Wer sie nur über {name} abspielen kann, kann das dann nicht mehr.',
  'speakerGroups.delete.memberOffline':
    '{name} ist offline, motif kann also nicht bestätigen, dass die Wiedergabe gestoppt wurde.',
  'speakerGroups.delete.startedElsewhere':
    'Wiedergabe, die anderswo auf ihren Lautsprechern gestartet wurde, wird nicht gestoppt.',
  'speakerGroups.delete.startedOnOtherGroup':
    'Wiedergabe, die auf einer anderen Lautsprechergruppe gestartet wurde, wird nicht gestoppt.',
  'speakerGroups.delete.startedOnRoomOrSpeaker':
    'Wiedergabe, die auf einem Raum oder einem Lautsprecher gestartet wurde, wird nicht gestoppt.',
  'speakerGroups.delete.toastDeleted': 'Lautsprechergruppe {name} gelöscht.',
  'speakerGroups.delete.toastDeletedStopped':
    'Lautsprechergruppe {name} gelöscht. Ihre Wiedergabe wurde gestoppt.',
  'speakerGroups.delete.warningTitle': 'Lautsprechergruppe {name} wurde gelöscht.',
  'speakerGroups.delete.warningNoConfirm':
    '{name} hat das Stoppen nicht bestätigt. Die Wiedergabe sollte dort innerhalb von etwa 35 Sekunden von selbst enden, motif kann das aber nicht bestätigen.',
  'speakerGroups.delete.refused':
    '{group} wurde nicht gelöscht. {names} {count, plural, one {hat} other {haben}} das Stoppen verweigert, die Wiedergabe bleibt deshalb unverändert. Versuche es erneut.',
  'speakerGroups.delete.stopFailed':
    '{group} wurde nicht gelöscht. Die Wiedergabe konnte nicht gestoppt werden und bleibt deshalb unverändert. Versuche es erneut.',
});
