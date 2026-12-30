import type { components } from './generated/app-api';

/**
 * The App API's schema types under their contract names: the one home of the aliases that pages,
 * components and the mock share (ADR 0086). Add a schema here rather than declaring
 * `type X = components['schemas']['X']` in a second file.
 */
export type Schemas = components['schemas'];

export type AccountWithResetCode = Schemas['AccountWithResetCode'];
export type AuthSession = Schemas['AuthSession'];
export type CallerRights = Schemas['CallerRights'];
export type ChangeEvent = Schemas['ChangeEvent'];
export type EntitySymbol = Schemas['EntitySymbol'];
export type ErrorDetails = Schemas['ErrorDetails'];
export type ErrorResponse = Schemas['ErrorResponse'];
export type Grant = Schemas['Grant'];
export type GrantSet = Schemas['GrantSet'];
export type GrantsByKind = Schemas['GrantsByKind'];
export type Invitation = Schemas['Invitation'];
export type IssuedLink = Schemas['IssuedLink'];
export type Library = Schemas['Library'];
export type LibraryEntry = Schemas['LibraryEntry'];
export type LibraryFolder = Schemas['LibraryFolder'];
export type LibrarySort = Schemas['LibrarySort'];
export type LibraryUpload = Schemas['LibraryUpload'];
export type Me = Schemas['Me'];
export type MemberStopResult = Schemas['MemberStopResult'];
export type PendingSpeaker = Schemas['PendingSpeaker'];
export type PlanPosition = Schemas['PlanPosition'];
export type PlaybackSession = Schemas['PlaybackSession'];
export type PlaybackSummary = Schemas['PlaybackSummary'];
export type Queue = Schemas['Queue'];
export type QueueItem = Schemas['QueueItem'];
export type Readiness = Schemas['Readiness'];
export type RememberedPhone = Schemas['RememberedPhone'];
export type RepeatMode = Schemas['RepeatMode'];
export type RemovalResult = Schemas['RemovalResult'];
export type ResetCodeOnly = Schemas['ResetCodeOnly'];
export type Room = Schemas['Room'];
export type RoomAssignment = Schemas['RoomAssignment'];
export type RoomPlan = Schemas['RoomPlan'];
export type SessionMember = Schemas['SessionMember'];
export type Speaker = Schemas['Speaker'];
export type SpeakerGroup = Schemas['SpeakerGroup'];
export type SpeakerLogLines = Schemas['SpeakerLogLines'];
export type SpeakerOutputs = Schemas['SpeakerOutputs'];
export type MediaPathTest = Schemas['MediaPathTest'];
export type SpeakerRef = Schemas['SpeakerRef'];
export type SpotifySettings = Schemas['SpotifySettings'];
export type SpotifyTarget = SpotifySettings['targets'][number];
export type SpotifyReceiverState = SpotifySettings['receiver']['state'];
export type StopResult = Schemas['StopResult'];
export type TargetKind = Schemas['TargetKind'];
export type User = Schemas['User'];
export type UserGroup = Schemas['UserGroup'];
export type UserGroupDetail = Schemas['UserGroupDetail'];
export type UserRef = Schemas['UserRef'];
export type UserRights = Schemas['UserRights'];

/** Parts of schemas that several modules name. */
export type MemberStatus = SessionMember['status'];
export type SourceStatus = PlaybackSession['sourceStatus'];
/** The `file` part of a file session's read (`PlaybackSession.file`). */
export type SessionFile = NonNullable<PlaybackSession['file']>;
export type LastItemError = NonNullable<SessionFile['lastItemError']>;
