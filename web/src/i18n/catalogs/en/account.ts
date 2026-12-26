import type { AreaMessages } from '../../catalogTypes';

export const account = {
  'account.field.username': 'Username',
  'account.field.password': 'Password',
  'account.field.confirmPassword': 'Confirm password',
  'account.field.newPassword': 'New password',
  'account.field.confirmNewPassword': 'Confirm new password',
  'account.field.resetCode': 'Reset code',
  'account.toggle.showResetCode': 'Show reset code',
  'account.toggle.showConfirmPassword': 'Show confirm password',
  'account.toggle.showNewPassword': 'Show new password',
  'account.toggle.showConfirmNewPassword': 'Show confirm new password',

  'account.rules.usernameHelp': '3 to 32 letters, digits, dots, dashes or underscores.',
  'account.rules.usernameFormat': 'Use 3 to 32 letters, digits, dots, dashes or underscores.',
  'account.rules.usernameRequired': 'Enter your username.',
  'account.rules.passwordRequired': 'Enter your password.',
  'account.rules.newPasswordRequired': 'Enter a new password.',
  'account.rules.confirmRequired': 'Repeat the password.',
  'account.rules.resetCodeRequired': 'Enter your reset code.',
  'account.rules.usernameCheck': 'Check the username and try again.',
  'account.rules.passwordCheck': 'Check the password and try again.',
  'account.rules.resetCodeCheck': 'Check the reset code and try again.',
  'account.rules.passwordPolicy': 'The password must have at least 8 characters and no spaces.',
  'account.rules.passwordTooLong': 'The password can have at most 256 characters.',
  'account.rules.mismatch': 'The passwords do not match.',
  'account.rules.ruleLength': 'At least 8 characters',
  'account.rules.ruleNoSpaces': 'No spaces',
  'account.rules.checksMet': 'The password meets every rule.',
  'account.rules.checksOpen': 'Still missing: {rules}.',

  'account.notice.sessionEnded': 'Your session has ended. Sign in again.',
  'account.notice.retryAvailable': 'You can try again now.',
  'account.notice.recoverInvalidCredentials': 'The username or reset code is not correct.',
  'account.notice.recoverInvalidCredentialsRecovery':
    'Check them and try again, or ask an administrator for a recovery link.',
  'account.notice.pauseThrottled':
    'Too many failed attempts. Try again in {seconds, plural, one {# second} other {# seconds}}.',
  'account.notice.pauseRateLimited':
    'Too many requests. Wait {seconds, plural, one {# second} other {# seconds}}, then try again.',
  'account.notice.pauseRemaining':
    '{seconds, plural, one {# second} other {# seconds}} left.',
  'account.notice.pauseDetails': 'Code: {code}',

  'account.signIn.title': 'Sign in',
  'account.signIn.submit': 'Sign in',
  'account.signIn.submitting': 'Signing in...',
  'account.signIn.forgot': 'Forgot password',
  'account.signIn.firstAdminHint':
    'First start? Run the setup command on the server host.',

  'account.signUp.title': 'Welcome to motif',
  'account.signUp.submit': 'Create account',
  'account.signUp.submitting': 'Creating account...',
  'account.signUp.goToSignIn': 'Go to sign in',

  'account.recover.title': 'New password',
  'account.recover.submit': 'Reset password',
  'account.recover.submitting': 'Resetting password...',
  'account.recover.linkHint': 'No code? Ask an administrator for a link.',
  'account.recover.backToSignIn': 'Back to sign in',

  'account.recoverLink.title': 'New password',
  'account.recoverLink.submit': 'Save new password',
  'account.recoverLink.submitting': 'Saving new password...',
  'account.recoverLink.goToSignIn': 'Go to sign in',

  'account.resetCode.title': 'Reset code',
  'account.resetCode.label': 'Reset code',
  'account.resetCode.copy': 'Copy reset code',
  'account.resetCode.warning':
    'Write this reset code down now. You need it if you forget your password, and it will never be shown again.',
  'account.resetCode.acknowledge': 'I have written this reset code down',
  'account.resetCode.goToSignIn': 'Go to sign in',

  'account.invalidLink.invitationTitle': 'Invitation link unavailable',
  'account.invalidLink.recoveryTitle': 'Recovery link unavailable',
  'account.invalidLink.goToSignIn': 'Go to sign in',

  'account.notReady.opensByItself': 'This page opens by itself.',
  'account.notReady.stillNotReady': 'Not ready yet. This page opens by itself.',
  'account.notReady.tryNow': 'Try now',
} satisfies AreaMessages<'account'>;
