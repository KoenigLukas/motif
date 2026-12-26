/**
 * The sign-in session cap of the server (PA-2, PA-8): the texts that name it take it as a message
 * value. All profile texts live in the `profile` catalog.
 */
export const SESSION_CAP = 5;

/** The format of a time in a row of the profile. */
export const WHEN = { month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit' } as const;
