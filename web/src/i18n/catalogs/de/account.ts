import { translation } from '../../catalogTypes';
import type { account as en } from '../en/account';

export const account = translation<typeof en>()({
  'account.field.username': 'Benutzername',
  'account.field.password': 'Passwort',
  'account.field.confirmPassword': 'Passwort bestätigen',
  'account.field.newPassword': 'Neues Passwort',
  'account.field.confirmNewPassword': 'Neues Passwort bestätigen',
  'account.field.resetCode': 'Reset-Code',
  'account.toggle.showResetCode': 'Reset-Code anzeigen',
  'account.toggle.showConfirmPassword': 'Passwortbestätigung anzeigen',
  'account.toggle.showNewPassword': 'Neues Passwort anzeigen',
  'account.toggle.showConfirmNewPassword': 'Bestätigung des neuen Passworts anzeigen',

  'account.rules.usernameHelp': '3 bis 32 Buchstaben, Ziffern, Punkte, Bindestriche oder Unterstriche.',
  'account.rules.usernameFormat':
    'Verwende 3 bis 32 Buchstaben, Ziffern, Punkte, Bindestriche oder Unterstriche.',
  'account.rules.usernameRequired': 'Gib deinen Benutzernamen ein.',
  'account.rules.passwordRequired': 'Gib dein Passwort ein.',
  'account.rules.newPasswordRequired': 'Gib ein neues Passwort ein.',
  'account.rules.confirmRequired': 'Wiederhole das Passwort.',
  'account.rules.resetCodeRequired': 'Gib deinen Reset-Code ein.',
  'account.rules.usernameCheck': 'Prüfe den Benutzernamen und versuche es erneut.',
  'account.rules.passwordCheck': 'Prüfe das Passwort und versuche es erneut.',
  'account.rules.resetCodeCheck': 'Prüfe den Reset-Code und versuche es erneut.',
  'account.rules.passwordPolicy':
    'Das Passwort muss mindestens 8 Zeichen lang sein und darf keine Leerzeichen enthalten.',
  'account.rules.passwordTooLong': 'Das Passwort darf höchstens 256 Zeichen lang sein.',
  'account.rules.mismatch': 'Die Passwörter stimmen nicht überein.',
  'account.rules.ruleLength': 'Mindestens 8 Zeichen',
  'account.rules.ruleNoSpaces': 'Keine Leerzeichen',
  'account.rules.checksMet': 'Das Passwort erfüllt alle Regeln.',
  'account.rules.checksOpen': 'Es fehlt noch: {rules}.',

  'account.notice.sessionEnded': 'Deine Sitzung wurde beendet. Melde dich erneut an.',
  'account.notice.retryAvailable': 'Du kannst es jetzt erneut versuchen.',
  'account.notice.recoverInvalidCredentials': 'Benutzername oder Reset-Code ist nicht korrekt.',
  'account.notice.recoverInvalidCredentialsRecovery':
    'Prüfe beides und versuche es erneut, oder bitte einen Administrator um einen Wiederherstellungslink.',
  'account.notice.pauseThrottled':
    'Zu viele fehlgeschlagene Versuche. Versuche es in {seconds, plural, one {# Sekunde} other {# Sekunden}} erneut.',
  'account.notice.pauseRateLimited':
    'Zu viele Anfragen. Warte {seconds, plural, one {# Sekunde} other {# Sekunden}} und versuche es dann erneut.',
  'account.notice.pauseRemaining': 'Noch {seconds, plural, one {# Sekunde} other {# Sekunden}}.',
  'account.notice.pauseDetails': 'Code: {code}',

  'account.signIn.title': 'Anmelden',
  'account.signIn.submit': 'Anmelden',
  'account.signIn.submitting': 'Anmeldung läuft…',
  'account.signIn.forgot': 'Passwort vergessen',
  'account.signIn.firstAdminHint':
    'Erster Start? Führe den Einrichtungsbefehl auf dem Server-Host aus.',

  'account.signUp.title': 'Willkommen bei motif',
  'account.signUp.submit': 'Konto erstellen',
  'account.signUp.submitting': 'Konto wird erstellt…',
  'account.signUp.goToSignIn': 'Zur Anmeldung',

  'account.recover.title': 'Neues Passwort',
  'account.recover.submit': 'Passwort zurücksetzen',
  'account.recover.submitting': 'Passwort wird zurückgesetzt…',
  'account.recover.linkHint':
    'Kein Code? Bitte einen Administrator um einen Link.',
  'account.recover.backToSignIn': 'Zurück zur Anmeldung',

  'account.recoverLink.title': 'Neues Passwort',
  'account.recoverLink.submit': 'Neues Passwort speichern',
  'account.recoverLink.submitting': 'Neues Passwort wird gespeichert…',
  'account.recoverLink.goToSignIn': 'Zur Anmeldung',

  'account.resetCode.title': 'Reset-Code',
  'account.resetCode.label': 'Reset-Code',
  'account.resetCode.copy': 'Reset-Code kopieren',
  'account.resetCode.warning':
    'Schreibe diesen Reset-Code jetzt auf. Du brauchst ihn, wenn du dein Passwort vergisst, und er wird nie wieder angezeigt.',
  'account.resetCode.acknowledge': 'Ich habe den Reset-Code aufgeschrieben',
  'account.resetCode.goToSignIn': 'Zur Anmeldung',

  'account.invalidLink.invitationTitle': 'Einladungslink nicht verfügbar',
  'account.invalidLink.recoveryTitle': 'Wiederherstellungslink nicht verfügbar',
  'account.invalidLink.goToSignIn': 'Zur Anmeldung',

  'account.notReady.opensByItself': 'Diese Seite öffnet sich von selbst.',
  'account.notReady.stillNotReady': 'Noch nicht bereit. Diese Seite öffnet sich von selbst.',
  'account.notReady.tryNow': 'Jetzt versuchen',
});
