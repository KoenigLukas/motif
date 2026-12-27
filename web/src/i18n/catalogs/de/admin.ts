import { translation } from '../../catalogTypes';
import type { admin as en } from '../en/admin';

export const admin = translation<typeof en>()({
  // Administration sub-navigation: shared by every administration area
  'admin.nav.label': 'Verwaltungsbereiche',
  'admin.nav.users': 'Benutzer',
  'admin.nav.invitations': 'Einladungen',
  'admin.nav.userGroups': 'Benutzergruppen',
  'admin.nav.pendingSpeakers': 'Neue Lautsprecher',
  'admin.nav.libraries': 'Bibliotheken',
  'admin.nav.pendingCountLabel': 'wartend',

  // Shared helpers
  'admin.shared.userGone': 'Dieses Benutzerkonto gibt es nicht mehr.',
  'admin.shared.invitationNotRevocable':
    'Diese Einladung kann nicht mehr zurückgezogen werden, weil sie bereits eingelöst wurde oder abgelaufen ist.',
  'admin.shared.expires': 'Läuft ab am {date}',
  'admin.shared.expiresHours':
    'Läuft ab am {date} ({hours, plural, one {# Stunde} other {# Stunden}})',
  'admin.shared.expiresDays': 'Läuft ab am {date} ({days, plural, one {# Tag} other {# Tage}})',

  // Frame
  'admin.hub.title': 'Verwaltung',

  // Users list
  'admin.users.title': 'Benutzer',
  'admin.users.issueInvitation': 'Einladen',
  'admin.users.loading': 'Benutzer werden geladen.',
  'admin.users.count': '{count, plural, one {# Konto} other {# Konten}}',
  'admin.users.emptyTitle': 'Keine Konten.',
  'admin.users.nextStep': 'Lade jemanden ein, um Haushaltsmitglieder hinzuzufügen.',
  'admin.users.you': 'Du',
  'admin.users.roleAdmin': 'Administrator',
  'admin.users.roleStandard': 'Standardbenutzer',

  // Invitations
  'admin.invitations.title': 'Einladungen',
  'admin.invitations.issue': 'Einladen',
  'admin.invitations.askTitle': 'Jemanden einladen',
  'admin.invitations.askBody': 'Du bekommst einen Link, den du weitergeben kannst.',
  'admin.invitations.askConfirm': 'Link erstellen',
  'admin.invitations.noteLabel': 'Notiz (optional)',
  'admin.invitations.noteHelp': 'Zum Beispiel „für Mama“. Nur Administratoren sehen sie.',
  'admin.invitations.loading': 'Einladungen werden geladen.',
  'admin.invitations.emptyTitle': 'Noch keine Einladungen.',
  'admin.invitations.emptyBody': 'Lade jemanden ein, damit er ein Konto erstellen kann.',
  'admin.invitations.count': '{count, plural, one {# Einladung} other {# Einladungen}}',
  'admin.invitations.stateValid': 'Gültig',
  'admin.invitations.stateRedeemed': 'Eingelöst',
  'admin.invitations.stateExpired': 'Abgelaufen',
  'admin.invitations.stateRevoked': 'Zurückgezogen',
  'admin.invitations.deletedUser': 'Gelöschter Benutzer',
  'admin.invitations.noteValid': 'Bis {expires}, von {by}',
  'admin.invitations.noteRedeemed': 'Eingelöst von {who}, ausgestellt von {by}',
  'admin.invitations.noteExpired': 'Abgelaufen {expires}, von {by}',
  'admin.invitations.noteRevoked': 'Erstellt {created}, von {by}',
  'admin.invitations.revoke': 'Zurückziehen',
  'admin.invitations.revokeAria': 'Einladung zurückziehen, erstellt am {date}',
  'admin.invitations.revokeNoted': 'Einladung {note} zurückziehen',
  'admin.invitations.revokedToast': 'Einladung zurückgezogen.',
  'admin.invitations.issuedHeading': 'Einladung ausgestellt',
  'admin.invitations.linkLabel': 'Einladungslink',
  'admin.invitations.copyLink': 'Einladungslink kopieren',
  'admin.invitations.setupStep': 'Erster Schritt für die eingeladene Person: auf ihrem Gerät {address} öffnen.',
  'admin.invitations.linkWarning':
    'Dieser Einladungslink wird nur einmal angezeigt. Kopiere ihn und sende ihn privat weiter; beim Schließen oder Verlassen wird er verworfen.',
  'admin.invitations.revokeTitle': 'Einladung zurückziehen?',
  'admin.invitations.revokeBody':
    'Mit diesem Link kann kein Konto mehr erstellt werden.',
  'admin.invitations.revokeConfirm': 'Einladung zurückziehen',

  // User detail
  'admin.userDetail.title': 'Benutzer',
  'admin.userDetail.loading': 'Benutzerdetails werden geladen.',
  'admin.userDetail.docTitle': '{name} - Benutzer - motif',
  'admin.userDetail.notFoundTitle': 'Seite nicht gefunden - motif',
  'admin.userDetail.goToUsers': 'Zu den Benutzern',
  'admin.userDetail.leaveGuard':
    'Deine Änderungen am Zugriff von {name} sind nicht gespeichert.',
  'admin.userDetail.leaveGuardFallback': 'diesem Benutzer',
  'admin.userDetail.userGroups': 'Benutzergruppen',
  'admin.userDetail.account': 'Konto',
  'admin.userDetail.since': 'seit {date}',
  'admin.userDetail.adminSwitch': 'Administrator',
  'admin.userDetail.recoveryHeading': 'Passwort vergessen?',
  'admin.userDetail.recoveryTitle': 'Neues Passwort für {name}',
  'admin.userDetail.recoveryLinkLabel': 'Wiederherstellungslink',
  'admin.userDetail.copyRecoveryLink': 'Wiederherstellungslink kopieren',
  'admin.userDetail.recoveryWarning':
    'Dieser Wiederherstellungslink wird nur einmal angezeigt. Kopiere ihn und sende ihn privat weiter; beim Schließen oder Verlassen wird er verworfen.',
  'admin.userDetail.issueRecovery': 'Link erstellen',
  'admin.userDetail.sessionsHeading': 'Überall abmelden',
  'admin.userDetail.endSessions': 'Abmelden',
  'admin.userDetail.endSessionsLabel': '{name} überall abmelden',
  'admin.userDetail.endSessionsConfirm': 'Überall abmelden',
  'admin.userDetail.deleteButton': 'Konto löschen',
  'admin.userDetail.deleteRow': '{name} löschen',
  'admin.userDetail.demoteTitle': 'Deinen Administratorstatus entfernen?',
  'admin.userDetail.demoteBody': 'Du verlierst den Zugriff auf die Verwaltung.',
  'admin.userDetail.demoteConfirm': 'Administratorstatus entfernen',
  'admin.userDetail.endSessionsTitle': '{name} überall abmelden?',
  'admin.userDetail.endSessionsBody':
    '{name} wird auf allen Geräten abgemeldet, und verbundene Programme wie Home Assistant werden getrennt.{self, select, yes { Das schließt deine aktuelle Sitzung ein.} other {}}',
  'admin.userDetail.deleteTitle': 'Konto {name} löschen?',
  'admin.userDetail.deleteBody':
    'Das löscht das Konto von {name} und beendet alle Sitzungen.',
  'admin.userDetail.noLongerAdmin': 'Du bist kein Administrator mehr.',
  'admin.userDetail.sessionsEnded': '{name} ist überall abgemeldet.',
  'admin.userDetail.deleted': 'Konto {name} wurde gelöscht.',

  // User groups: list
  'admin.userGroups.title': 'Benutzergruppen',
  'admin.userGroups.create': 'Neue Gruppe',
  'admin.userGroups.loading': 'Benutzergruppen werden geladen.',
  'admin.userGroups.slow': 'Die Benutzergruppen sind noch nicht geladen.',
  'admin.userGroups.emptyTitle': 'Noch keine Benutzergruppen.',
  'admin.userGroups.emptyBody': 'Lege eine Benutzergruppe an.',
  'admin.userGroups.count': '{count, plural, one {# Benutzergruppe} other {# Benutzergruppen}}',
  'admin.userGroups.search': 'Benutzergruppen suchen',
  'admin.userGroups.searchStatus':
    '{shown} von {total, plural, one {# Benutzergruppe} other {# Benutzergruppen}} angezeigt.',
  'admin.userGroups.noMatch': 'Keine Benutzergruppe passt zu „{query}“.',
  'admin.userGroups.clearSearch': 'Suche löschen',
  'admin.userGroups.listLabel': 'Benutzergruppen',
  'admin.userGroups.defaultBadge': 'Für neue Benutzer',
  'admin.userGroups.createdToast': 'Benutzergruppe {name} wurde erstellt.',
  'admin.userGroups.memberCount':
    '{count, plural, =0 {Keine Mitglieder} one {# Mitglied} other {# Mitglieder}}',
  'admin.userGroups.memberMore': '{names} und {count} weitere',

  // User groups: detail
  'admin.userGroups.detail.title': 'Benutzergruppe',
  'admin.userGroups.detail.loading': 'Benutzergruppe wird geladen.',
  'admin.userGroups.detail.slow': 'Die Benutzergruppe ist noch nicht geladen.',
  'admin.userGroups.detail.goToList': 'Zu den Benutzergruppen',
  'admin.userGroups.detail.thisGroup': 'dieser Benutzergruppe',
  'admin.userGroups.detail.leaveGuardMembers':
    'Deine Änderungen an den Mitgliedern von {name} sind nicht gespeichert.',
  'admin.userGroups.detail.leaveGuardAccess':
    'Deine Änderungen am Zugriff von {name} sind nicht gespeichert.',
  'admin.userGroups.detail.renamedToast': 'Benutzergruppe wurde in {name} umbenannt.',
  'admin.userGroups.detail.deletedToast': 'Benutzergruppe {name} wurde gelöscht.',
  'admin.userGroups.detail.deleteHeading': 'Benutzergruppe löschen',
  'admin.userGroups.detail.deleteDefaultNote':
    'Die Standard-Benutzergruppe kann nicht gelöscht werden. Du kannst sie umbenennen und ihren Zugriff ändern.',

  // User groups: name, rename and delete dialogs
  'admin.userGroups.dialog.createTitle': 'Neue Benutzergruppe',
  'admin.userGroups.dialog.createDescription':
    'Mitglieder und Zugriff fügst du hinzu, nachdem sie erstellt ist.',
  'admin.userGroups.dialog.creating': 'Wird erstellt…',
  'admin.userGroups.dialog.renameTitle': 'Benutzergruppe umbenennen',
  'admin.userGroups.dialog.renameDescription': 'Ändere den Namen dieser Benutzergruppe.',
  'admin.userGroups.dialog.defaultHelp':
    'Das ist die Standard-Benutzergruppe. Neue Benutzer treten ihr bei, egal wie sie heißt.',
  'admin.userGroups.dialog.saving': 'Wird gespeichert…',
  'admin.userGroups.dialog.deleteTitle': 'Benutzergruppe {name} löschen?',
  'admin.userGroups.dialog.deleting': 'Wird gelöscht…',
  'admin.userGroups.dialog.deleteNoMembers':
    '{name} wird gelöscht. {name} hat keine Mitglieder. Der Zugriff, der {name} gegeben wurde, wird gelöscht.',
  'admin.userGroups.dialog.deleteMembers':
    '{name} wird gelöscht. {count, plural, one {Das Mitglied bleibt als Benutzer erhalten.} other {Die # Mitglieder bleiben als Benutzer erhalten.}} Zugriff, den sie nur über {name} haben, endet. Der Zugriff, der {name} gegeben wurde, wird gelöscht.',
  'admin.userGroups.dialog.nameEmpty': 'Gib einen Namen ein.',
  'admin.userGroups.dialog.nameTooLong': 'Verwende höchstens {max} Zeichen.',
  'admin.userGroups.dialog.nameTaken':
    'Eine Benutzergruppe namens „{name}“ gibt es schon. Wähle einen anderen Namen.',

  // User groups: members
  'admin.userGroups.members.heading': 'Mitglieder ({count})',
  'admin.userGroups.members.add': 'Mitglieder hinzufügen',
  'admin.userGroups.members.empty': 'Noch keine Mitglieder.',
  'admin.userGroups.members.undo': 'Rückgängig',
  'admin.userGroups.members.undoAria': 'Entfernen von {user} aus {group} rückgängig machen',
  'admin.userGroups.members.removeAria': '{user} aus {group} entfernen',
  'admin.userGroups.members.saving': 'Wird gespeichert…',
  'admin.userGroups.members.save': 'Mitglieder speichern',
  'admin.userGroups.members.discard': 'Verwerfen',
  'admin.userGroups.members.saveTitle': 'Mitglieder von {name} speichern?',
  'admin.userGroups.members.savedToast': 'Mitglieder von {name} gespeichert.',
  'admin.userGroups.members.discardTitle': 'Änderungen verwerfen?',
  'admin.userGroups.members.discardBody':
    'Deine Änderungen an den Mitgliedern von {name} sind nicht gespeichert und gehen verloren.',
  'admin.userGroups.members.keepEditing': 'Weiter bearbeiten',
  'admin.userGroups.members.changedByOthers':
    'Dieser Eintrag wurde von jemand anderem geändert. Deine Änderungen sind noch nicht gespeichert.',
  'admin.userGroups.members.showNew': 'Neue Werte anzeigen',
  'admin.userGroups.members.unknownUser':
    'Ein Benutzer, den du gewählt hast, existiert nicht mehr. Die Liste wurde aktualisiert.',
  'admin.userGroups.members.checkAgain': 'Prüfe deine Änderungen und speichere erneut.',
  'admin.userGroups.members.usersDropped':
    '{count, plural, one {# Benutzer existiert nicht mehr und wurde weggelassen.} other {# Benutzer existieren nicht mehr und wurden weggelassen.}} Prüfe deine Änderungen und speichere erneut.',
  'admin.userGroups.members.unsaved': 'Nicht gespeicherte Änderungen: {parts}.',
  'admin.userGroups.members.partAdded': '{count} hinzugefügt',
  'admin.userGroups.members.partRemoved': '{count} entfernt',
  'admin.userGroups.members.removalNone':
    '{group} hat dann keine Mitglieder. Alle behalten ihr Konto und verlieren Zugriff, den sie nur über {group} haben.',
  'admin.userGroups.members.removalOne':
    '{name} wird entfernt. Das Konto bleibt bestehen, Zugriff, den {name} nur über {group} hat, geht verloren.',
  'admin.userGroups.members.removalMany':
    '{names} werden entfernt. Die Konten bleiben bestehen, Zugriff, den sie nur über {group} haben, geht verloren.',
  'admin.userGroups.members.wasAdded':
    '{names} {count, plural, one {wurde} other {wurden}} hinzugefügt',
  'admin.userGroups.members.wasRemoved':
    '{names} {count, plural, one {wurde} other {wurden}} entfernt',
  'admin.userGroups.members.changedMeanwhile':
    'Seit du dies geöffnet hast, hat jemand anderes etwas geändert: {parts}. Deine Änderungen werden darauf angewendet.',

  // User groups: member picker
  'admin.userGroups.picker.title': 'Mitglieder zu {name} hinzufügen',
  'admin.userGroups.picker.loading': 'Benutzer werden geladen.',
  'admin.userGroups.picker.slow': 'Die Benutzer sind noch nicht geladen.',
  'admin.userGroups.picker.label': 'Benutzer, die keine Mitglieder sind',
  'admin.userGroups.picker.search': 'Benutzer suchen',
  'admin.userGroups.picker.empty': 'Alle Benutzer sind schon Mitglied.',
  'admin.userGroups.picker.you': '{name} (Du)',
  'admin.userGroups.picker.dropped':
    '{count, plural, one {# Benutzer steht nicht mehr zur Auswahl.} other {# Benutzer stehen nicht mehr zur Auswahl.}}',
  'admin.userGroups.picker.addOne': '{name} hinzufügen',
  'admin.userGroups.picker.addMember': 'Mitglied hinzufügen',
  'admin.userGroups.picker.addMany': '{count} Mitglieder hinzufügen',

  // Access editor
  'admin.access.heading': 'Darf nutzen',
  'admin.access.kindLabel': 'Art des Eintrags',
  'admin.access.kindUnsaved': 'nicht gespeicherte Änderungen',
  'admin.access.colPlay': 'Abspielen',
  'admin.access.colManage': 'Verwalten',
  'admin.access.kind.speakers.title': 'Lautsprecher',
  'admin.access.kind.speakers.plural': 'Lautsprecher',
  'admin.access.kind.speakers.itemHeader': 'Lautsprecher',
  'admin.access.kind.speakers.save': 'Lautsprecherzugriff speichern',
  'admin.access.kind.rooms.title': 'Räume',
  'admin.access.kind.rooms.plural': 'Räume',
  'admin.access.kind.rooms.itemHeader': 'Raum',
  'admin.access.kind.rooms.save': 'Raumzugriff speichern',
  'admin.access.kind.speakerGroups.title': 'Lautsprechergruppen',
  'admin.access.kind.speakerGroups.plural': 'Lautsprechergruppen',
  'admin.access.kind.speakerGroups.itemHeader': 'Lautsprechergruppe',
  'admin.access.kind.speakerGroups.save': 'Zugriff auf Lautsprechergruppen speichern',
  'admin.access.kind.libraries.title': 'Bibliotheken',
  'admin.access.kind.libraries.plural': 'Bibliotheken',
  'admin.access.kind.libraries.itemHeader': 'Bibliothek',
  'admin.access.kind.libraries.save': 'Zugriff auf Bibliotheken speichern',
  'admin.access.libraryMeta': '{kind}, {state}',
  'admin.access.hintLibraries':
    'Veröffentlichte Bibliotheken stehen allen offen, die abspielen dürfen. Zugriff hier ergänzt nicht veröffentlichte Bibliotheken; Darf verwalten ergänzt Hochladen, Ordner, Reihenfolge und Entfernen.',
  'admin.access.sectionCount': '{title} ({granted} von {total})',
  'admin.access.loading': '{kinds} werden geladen.',
  'admin.access.slow': 'Die {kinds} sind noch nicht geladen.',
  'admin.access.noItems': 'Noch keine {kinds}.',
  'admin.access.search': '{kinds} suchen',
  'admin.access.searchStatus':
    '{shown} von {total} {kind, select, speakers {Lautsprechern} rooms {Räumen} libraries {Bibliotheken} other {Lautsprechergruppen}} angezeigt.',
  'admin.access.onlyGranted': 'Nur Einträge mit Zugriff anzeigen',
  'admin.access.noMatch':
    '{kind, select, speakers {Kein Lautsprecher passt} rooms {Kein Raum passt} libraries {Keine Bibliothek passt} other {Keine Lautsprechergruppe passt}} zu „{query}“.',
  'admin.access.clearSearch': 'Suche löschen',
  'admin.access.noneGranted': 'Keine Einträge mit Zugriff in dieser Liste.',
  'admin.access.caption': 'Zugriff auf {kinds}',
  'admin.access.speakerRoom': 'Raum {name}',
  'admin.access.speakerNoRoom': 'Kein Raum',
  'admin.access.unknownItem': 'Unbekannter Eintrag',
  'admin.access.notInList': 'Nicht mehr in der Liste',
  'admin.access.speakerCount':
    '{count, plural, =0 {Keine Lautsprecher} one {# Lautsprecher} other {# Lautsprecher}}',
  'admin.access.manageCleared': 'Darf verwalten für {name} wurde ebenfalls entfernt.',
  'admin.access.hintSpeakers': 'Zugriff auf einen Lautsprecher gibt keinen Zugriff auf seinen Raum.',
  'admin.access.hintUser':
    'Darf abspielen für {kind, select, rooms {einen Raum} other {eine Lautsprechergruppe}} erlaubt {name} auch, {kind, select, rooms {jeden seiner} other {jeden ihrer}} Lautsprecher einzeln abzuspielen.',
  'admin.access.hintGroup':
    'Darf abspielen für {kind, select, rooms {einen Raum} other {eine Lautsprechergruppe}} erlaubt den Mitgliedern von {name} auch, {kind, select, rooms {jeden seiner} other {jeden ihrer}} Lautsprecher einzeln abzuspielen.',
  'admin.access.saving': 'Wird gespeichert…',
  'admin.access.discard': 'Verwerfen',
  'admin.access.keepEditing': 'Weiter bearbeiten',
  'admin.access.discardTitle': 'Änderungen verwerfen?',
  'admin.access.discardBody':
    'Deine Änderungen am Zugriff von {name} auf {kinds} sind nicht gespeichert und gehen verloren.',
  'admin.access.changedByOthers':
    'Dieser Eintrag wurde von jemand anderem geändert. Deine Änderungen sind noch nicht gespeichert.',
  'admin.access.showNew': 'Neue Werte anzeigen',
  'admin.access.goToUserGroups': 'Zu den Benutzergruppen.',
  'admin.access.itemGone':
    'Ein Eintrag, den du gewählt hast, existiert nicht mehr. Die Liste wurde aktualisiert. Prüfe deine Änderungen und speichere erneut.',
  'admin.access.lastRead': 'Der Zugriff von {name} wird so gezeigt, wie er zuletzt gelesen wurde.',
  'admin.access.unsaved': 'Nicht gespeicherte Änderungen: {parts}.',
  'admin.access.partAdded': '{count} hinzugefügt',
  'admin.access.partChanged': '{count} geändert',
  'admin.access.partRemoved': '{count} entfernt',
  'admin.access.goneItems':
    '{count, plural, one {# Eintrag existiert nicht mehr.} other {# Einträge existieren nicht mehr.}}',
  'admin.access.saveTitleUser': 'Zugriff auf {kinds} für {name} speichern?',
  'admin.access.saveTitleGroup': 'Zugriff auf {kinds} für die Benutzergruppe {name} speichern?',
  'admin.access.savedToastUser': 'Zugriff auf {kinds} für {name} gespeichert.',
  'admin.access.savedToastGroup': 'Zugriff auf {kinds} für die Benutzergruppe {name} gespeichert.',
  'admin.access.notSavedToastUser': 'Zugriff auf {kinds} für {name} konnte nicht gespeichert werden.',
  'admin.access.notSavedToastGroup': 'Zugriff auf {kinds} für die Benutzergruppe {name} konnte nicht gespeichert werden.',
  'admin.access.lost':
    '{name} ({lost, select, both {abspielen und verwalten} play {abspielen} other {verwalten}})',
  'admin.access.userNoAccess': '{name} hat keinen direkten Zugriff mehr auf {kinds}.',
  'admin.access.userLose': '{name} verliert den Zugriff auf: {items}.',
  'admin.access.userKeeps':
    'Zugriff, den {name} über Räume, Lautsprechergruppen, Bibliotheken oder Benutzergruppen hat, bleibt bestehen.',
  'admin.access.userKeepsLibraries': 'Zugriff, den {name} über Benutzergruppen hat, bleibt bestehen.',
  'admin.access.groupNoAccess':
    'Die Mitglieder von {name} haben über {name} keinen Zugriff mehr auf {kinds}. Zugriff, den sie auf anderem Weg haben, behalten sie.',
  'admin.access.groupLose': 'Die Mitglieder von {name} verlieren den Zugriff auf: {items}.',
  'admin.access.groupKeeps': 'Zugriff, den sie auf anderem Weg haben, behalten sie.',
  'admin.access.wasAdded': '{names} {count, plural, one {wurde} other {wurden}} hinzugefügt',
  'admin.access.wasChanged': '{names} {count, plural, one {wurde} other {wurden}} geändert',
  'admin.access.wasRemoved': '{names} {count, plural, one {wurde} other {wurden}} entfernt',
  'admin.access.changedMeanwhile':
    'Seit du dies geöffnet hast, hat jemand anderes etwas geändert: {parts}. Deine Änderungen werden darauf angewendet.',
  'admin.access.administratorLine':
    '{name} ist Administrator und kann jeden Lautsprecher, jeden Raum, jede Lautsprechergruppe und jede Bibliothek abspielen und verwalten. Es gibt keinen Zugriff festzulegen.',
  'admin.access.administratorStored':
    '{name} hat außerdem gespeicherten direkten Zugriff auf {count, plural, one {# Eintrag} other {# Einträge}}. Er gilt wieder, wenn der Administratorstatus entfernt wird.',
  'admin.access.discardedForAdministrator':
    'Nicht gespeicherte Zugriffsänderungen wurden verworfen, weil {name} jetzt Administrator ist.',

  // Effective rights
  'admin.effective.loaded': 'Berechtigungen geladen.',
  'admin.effective.loading': 'Berechtigungen werden geladen.',
  'admin.effective.slow': 'Die Berechtigungen sind noch nicht geladen.',
  'admin.effective.noAccess': 'Noch kein Zugriff. Hake unten etwas an oder füge {name} zu einer Benutzergruppe hinzu.',
  'admin.effective.joiner': 'und',

  // Bibliotheken (/admin/libraries und ihre Dialoge)
  'admin.libraries.create': 'Neue Bibliothek',
  'admin.libraries.listLabel': 'Bibliotheken',
  'admin.libraries.count': '{count, plural, one {# Bibliothek} other {# Bibliotheken}}',
  'admin.libraries.loading': 'Bibliotheken werden geladen.',
  'admin.libraries.slow': 'Die Bibliotheken sind noch nicht geladen.',
  'admin.libraries.emptyTitle': 'Noch keine Bibliotheken.',
  'admin.libraries.emptyBody':
    'Erstelle eine Bibliothek. Eine Bibliothek ist ein Ordner mit Musik auf dem Server. Benutzer können ihre Dateien abspielen, sobald du sie veröffentlicht hast.',
  'admin.libraries.kindNas': 'NAS-Freigabe',
  'admin.libraries.kindFolder': 'Ordner auf dem Server',
  'admin.libraries.kindNasMounted': 'NAS-Freigabe, auf dem Server eingebunden',
  'admin.libraries.availUnavailable': 'Nicht verfügbar',
  'admin.libraries.availUnknown': 'Noch nicht geprüft',
  'admin.libraries.unavailableNas': 'Nicht lesbar. Ist die Freigabe eingebunden?',
  'admin.libraries.unavailableFolder': 'Nicht lesbar. Gibt es den Ordner?',
  'admin.libraries.checked': '{day}. {month}, {time}',
  'admin.libraries.checkedDay': '{day}. {month}',
  'admin.libraries.checkedAt': 'Geprüft {when}',
  'admin.libraries.published': 'Veröffentlicht',
  'admin.libraries.unpublished': 'Nicht veröffentlicht',
  'admin.libraries.uploadsPossible': 'Uploads möglich',
  'admin.libraries.readOnly': 'Nur lesen',
  'admin.libraries.createdByMotif': 'Von motif angelegt',
  'admin.libraries.disabled': 'Deaktiviert',
  'admin.libraries.enabledSwitch': 'Aktiviert, {name}',
  'admin.libraries.nowEnabled': '{name} ist jetzt aktiviert.',
  'admin.libraries.nowDisabled': '{name} ist jetzt deaktiviert. Benutzer sehen sie nicht mehr.',
  'admin.libraries.browse': 'Dateien ansehen',
  'admin.libraries.publish': 'Veröffentlichen',
  'admin.libraries.unpublish': 'Zurückziehen',
  'admin.libraries.moreActions': 'Weitere Aktionen für {name}',
  'admin.libraries.openPlayback': 'Wiedergabe öffnen',
  'admin.libraries.inUseSessions': 'Wiedergabe, die {name} nutzt',
  'admin.libraries.inUseSession': 'Wiedergabe in {name}',
  'admin.libraries.closeBody': 'Schließen.',
  'admin.libraries.inUseTitle':
    '{name} wird von einer Wiedergabe genutzt und kann jetzt nicht geändert oder gelöscht werden.',
  'admin.libraries.inUseBody':
    'Beende die Wiedergabe, die {name} nutzt, oder entferne ihre Dateien aus der Warteschlange, und versuche es dann noch einmal.',
  'admin.libraries.forbidden': 'Nur Administratoren können Bibliotheken ändern.',
  'admin.libraries.forbiddenAction': 'Frage einen Administrator.',
  'admin.libraries.gone': 'Diese Bibliothek gibt es nicht mehr.',
  'admin.libraries.refused': '{message} Die Liste wurde neu geladen.',
  'admin.libraries.field.nameEmpty': 'Gib einen Namen ein.',
  'admin.libraries.field.nameTooLong': 'Verwende höchstens {max} Zeichen.',
  'admin.libraries.field.pathEmpty': 'Gib den Ordnerpfad ein.',
  'admin.libraries.field.pathNotAbsolute': 'Gib einen vollständigen Pfad ein, der mit / beginnt.',
  'admin.libraries.field.pathTooLong': 'Verwende höchstens {max} Zeichen.',
  'admin.libraries.field.insideDataRoot':
    'Dieser Ordner liegt im eigenen Speicher von motif. Lass den Pfad leer, dann legt motif den Ordner an, oder gib einen anderen Ordner ein.',
  'admin.libraries.field.notChangeable': 'motif behält diesen Ordner. Er lässt sich nicht verschieben.',
  'admin.libraries.field.deleteFilesRequired': 'Diese Bibliothek hat der Server angelegt, ihre Dateien werden mit gelöscht. Bestätige das unten.',
  'admin.libraries.field.mountEmpty': 'Gib die Einbindungsquelle ein.',
  'admin.libraries.field.password':
    'Gib hier kein Passwort ein. Binde die Freigabe zuerst auf dem Server ein.',
  'admin.libraries.field.unreadable':
    'Der Server kann diesen Ordner nicht lesen. Prüfe den Pfad und ob der Ordner eingebunden ist.',
  'admin.libraries.field.fieldsBelow': 'Die Felder unten zeigen, was zu ändern ist.',
  'admin.libraries.field.someFields': 'Einige Felder brauchen deine Aufmerksamkeit.',
  'admin.libraries.field.nameTaken':
    "Eine Bibliothek mit dem Namen „{name}“ gibt es schon. Wähle einen anderen Namen.",
  'admin.libraries.toast.created': 'Bibliothek {name} erstellt. Sie ist noch nicht veröffentlicht.',
  'admin.libraries.toast.renamed': 'Bibliothek umbenannt in {name}.',
  'admin.libraries.toast.updated': 'Bibliothek {name} aktualisiert.',
  'admin.libraries.toast.published': 'Bibliothek {name} veröffentlicht.',
  'admin.libraries.toast.unpublished': 'Veröffentlichung von {name} zurückgezogen.',
  'admin.libraries.toast.deleted': 'Bibliothek {name} gelöscht.',
  'admin.libraries.publishAudience':
    'Alle, die angemeldet sind und auf mindestens einem Lautsprecher, Raum oder einer Lautsprechergruppe abspielen können, können alle Dateien in {name} durchsuchen und zur Wiedergabe hinzufügen. Das gilt auch für neue Benutzer und wird nicht pro Person festgelegt. Administratoren sehen sie immer. Andere Benutzer sehen ihren Pfad auf dem Server nicht.',
  'admin.libraries.publishDisabled':
    '{name} ist deaktiviert, also sieht sie niemand, bis du sie aktivierst.',
  'admin.libraries.publishUnavailable':
    '{name} ist gerade nicht verfügbar, also sieht sie niemand, bis der Server sie wieder lesen kann.',
  'admin.libraries.unpublishBody':
    'Benutzer, die abspielen dürfen, sehen {name} nicht mehr und können keine Dateien daraus hinzufügen. Nutzt eine Wiedergabe {name}, lässt sich die Veröffentlichung erst zurückziehen, wenn die Wiedergabe beendet ist oder die Dateien aus {name} aus der Warteschlange entfernt sind.',
  'admin.libraries.deleteBodyFiles':
    '{name} wird aus motif entfernt, und die Dateien auf dem Server werden gelöscht. Das lässt sich nicht rückgängig machen. Nutzt eine Wiedergabe {name}, lässt sich die Bibliothek erst löschen, wenn die Wiedergabe beendet ist oder die Dateien aus {name} aus der Warteschlange entfernt sind.',
  'admin.libraries.action.deleteFilesCheck': 'Dateien von {name} löschen',
  'admin.libraries.deleteBody':
    '{name} wird aus motif entfernt, und Benutzer können sie nicht mehr durchsuchen. Die Dateien auf dem Server bleiben unberührt. Nutzt eine Wiedergabe {name}, lässt sich die Bibliothek erst löschen, wenn die Wiedergabe beendet ist oder die Dateien aus {name} aus der Warteschlange entfernt sind.',
  'admin.libraries.action.publishTitle': 'Bibliothek {name} veröffentlichen?',
  'admin.libraries.action.unpublishTitle': 'Veröffentlichung von {name} zurückziehen?',
  'admin.libraries.action.deleteTitle': 'Bibliothek {name} löschen?',
  'admin.libraries.action.publishConfirm': 'Veröffentlichen',
  'admin.libraries.action.unpublishConfirm': 'Zurückziehen',
  'admin.libraries.action.deleteConfirm': 'Bibliothek löschen',
  'admin.libraries.action.publishing': 'Wird veröffentlicht…',
  'admin.libraries.action.unpublishing': 'Wird zurückgezogen…',
  'admin.libraries.action.deleting': 'Wird gelöscht…',
  'admin.libraries.form.editTitle': 'Bibliothek bearbeiten',
  'admin.libraries.form.editDescription':
    'Ändere den Namen oder den Ort der Dateien. Veröffentlichung und der Schalter „Aktiviert“ bleiben in der Liste.',
  'admin.libraries.form.createDescription':
    'Füge einen Ordner mit Musik auf dem Server hinzu. Veröffentlichen kannst du ihn danach.',
  'admin.libraries.form.savingEdit': 'Wird gespeichert…',
  'admin.libraries.form.creating': 'Wird erstellt…',
  'admin.libraries.form.changed':
    'Diese Bibliothek wurde geändert. Jetzt auf dem Server: Name {name}, Pfad {path}{hasMount, select, true {, Einbindungsquelle {mount}} other {}}.',
  'admin.libraries.form.nameHelp': 'Benutzer sehen diesen Namen.',
  'admin.libraries.form.type': 'Typ',
  'admin.libraries.form.state': 'Zustand',
  'admin.libraries.form.pathLabel': 'Ordnerpfad',
  'admin.libraries.form.pathHelpServerCreated': 'motif behält diesen Ordner. Er lässt sich nicht verschieben.',
  'admin.libraries.form.pathHelpEdit':
    'Den Pfad zu ändern ist nicht möglich, solange eine Wiedergabe diese Bibliothek nutzt.',
  'admin.libraries.form.pathHelpCreateOptional':
    'Der Pfad des Ordners im motif-Server, beginnend mit /. Leer lassen, dann legt motif den Ordner an.',
  'admin.libraries.form.pathHelpCreate':
    'Der Pfad des Ordners im motif-Server, beginnend mit /',
  'admin.libraries.form.mountLabel': 'Erwartete Einbindungsquelle',
  'admin.libraries.form.mountHelp':
    'Die Einbindung, die der Server unter diesem Pfad finden soll, zum Beispiel nas.local:/music. motif erkennt damit eine fehlende oder falsche Einbindung.',
  'admin.libraries.form.enabled': 'Aktiviert',
  'admin.libraries.form.newNote':
    'Eine neue Bibliothek ist nicht veröffentlicht. Binde die Freigabe zuerst auf dem Server ein; motif fragt nie nach NAS-Passwörtern und speichert sie nicht.',
  'admin.libraries.preview.title': 'Dateien in {name}',

  // Neue Lautsprecher
  'admin.pending.waiting': 'Wartend',
  'admin.pending.count': '{count, plural, one {# neuer Lautsprecher} other {# neue Lautsprecher}}',
  'admin.pending.since': 'seit {time}',
  'admin.pending.codeWaiting': 'noch kein Code',
  'admin.pending.codeMaybeExpired': 'Code evtl. abgelaufen',
  'admin.pending.add': 'Hinzufügen',
  'admin.pending.addLabel': '{name} hinzufügen',
  'admin.pending.keyTitle': 'Schlüssel dieses Servers',
  'admin.pending.keyHint': 'Der Lautsprecher zeigt bei der Einrichtung denselben Schlüssel. Vergleiche beide, bevor du ihn hinzufügst.',
  'admin.pending.sheetTitle': '{name} hinzufügen',
  'admin.pending.compareLabel': 'Schlüssel vergleichen',
  'admin.pending.compareHow':
    'Der Lautsprecher zeigt bei der Einrichtung beide Schlüssel. Vergleiche jeden mit dem Display des Lautsprechers.',
  'admin.pending.bothMatch': 'Beide Schlüssel stimmen überein',
  'admin.pending.gate': 'Schalte „Beide Schlüssel stimmen überein“ ein, sobald du sie verglichen hast.',
  'admin.pending.addSpeaker': 'Lautsprecher hinzufügen',
  'admin.pending.adding': 'Wird hinzugefügt…',
  'admin.pending.loading': 'Neue Lautsprecher werden geladen.',
  'admin.pending.emptyTitle': 'Es warten keine Lautsprecher.',
  'admin.pending.emptyBody':
    'Starte einen neuen Lautsprecher im selben Netzwerk; er erscheint hier innerhalb einer Minute.',
  'admin.pending.openSpeaker': 'Lautsprecher öffnen',
  'admin.pending.addedOnline': '{name} ist online.',
  'admin.pending.addedWaiting': '{name} ist hinzugefügt. Er wird als Online angezeigt, sobald er sich verbindet.',
  'admin.pending.addedConnecting': '{name} ist hinzugefügt. Verbindet sich.',
  'admin.pending.notPending': 'Ein anderer Administrator hat diesen Lautsprecher bereits bearbeitet.',
  'admin.pending.notFound': 'Dieser Lautsprecher wartet nicht mehr darauf, hinzugefügt zu werden.',
  'admin.pending.reject': 'Ablehnen',
  'admin.pending.rejectLabel': '{name} ablehnen',
  'admin.pending.rejectedToast': 'Neuer Lautsprecher {name} abgelehnt.',
  'admin.pending.rejectTitle': 'Neuen Lautsprecher {name} ablehnen?',
  'admin.pending.rejectDescription':
    'Er bleibt außerhalb von motif, bis er neu eingerichtet wird. Adresse {address}. Schlüssel {identity}',
  'admin.pending.rejecting': 'Wird abgelehnt…',
  'admin.pending.rejectSpeaker': 'Lautsprecher ablehnen',
  'admin.pending.copyServerKey': 'Schlüssel dieses Servers kopieren',
  'admin.pending.speakerKey': 'Schlüssel dieses Lautsprechers',
  'admin.pending.copySpeakerKey': 'Schlüssel dieses Lautsprechers kopieren',
  'admin.pending.mismatchHint':
    'Wenn einer von dem abweicht, was der Lautsprecher zeigt, füge den Lautsprecher nicht hinzu: Er spricht möglicherweise mit einem anderen Server, oder etwas im Netzwerk stört.',
  'admin.pending.codeLabel': 'Kopplungscode',
  'admin.pending.showCode': 'Kopplungscode anzeigen',
  'admin.pending.codeNotShown': 'Der Lautsprecher zeigt noch keinen Kopplungscode an.',
  'admin.pending.codeHelp': 'Die 8 Buchstaben und Ziffern auf dem Display des Lautsprechers',
  'admin.pending.codeEmpty': 'Gib den Kopplungscode ein.',
  'admin.pending.codeInvalid':
    'Dieser Kopplungscode passt nicht zu diesem Lautsprecher oder ist abgelaufen. Prüfe den Code auf dem Display des Lautsprechers. Wenn er älter als 10 Minuten ist, starte den Code dort neu.',
  'admin.pending.nameEmpty': 'Gib einen Namen ein.',
  'admin.pending.nameTooLong': 'Verwende höchstens {max} Zeichen.',
  'admin.pending.nameTaken': 'Ein Lautsprecher mit dem Namen „{name}“ existiert bereits. Wähle einen anderen Namen.',
  'admin.pending.roomGone': 'Dieser Raum existiert nicht mehr. Wähle einen anderen oder Kein Raum.',
  'admin.pending.roomsFailed': 'Die Räume konnten nicht geladen werden. Du kannst später einen Raum zuweisen.',
  'admin.pending.tooManySeconds':
    'Zu viele Versuche. Versuche es in {count, plural, one {# Sekunde} other {# Sekunden}} erneut.',
  'admin.pending.tooManyMinutes':
    'Zu viele Versuche. Versuche es in {count, plural, one {# Minute} other {# Minuten}} erneut.',
});
