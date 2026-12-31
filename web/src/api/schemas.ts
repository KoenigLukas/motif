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
export type Monitoring = Schemas['Monitoring'];
export type LogCounts = Schemas['LogCounts'];
export type LogEntry = Schemas['LogEntry'];
export type MonitoringRange = Schemas['MonitoringRange'];
export type MemberStopResult = Schemas['MemberStopResult'];
export type MusicAlbum = Schemas['MusicAlbum'];
export type MusicArtist = Schemas['MusicArtist'];
export type MusicCover = Schemas['MusicCover'];
export type MusicGenre = Schemas['MusicGenre'];
export type MusicGenres = Schemas['MusicGenres'];
export type MusicMix = Schemas['MusicMix'];
export type MusicOverview = Schemas['MusicOverview'];
export type MusicSearch = Schemas['MusicSearch'];
export type MusicSelection = Schemas['MusicSelection'];
export type MusicSong = Schemas['MusicSong'];
export type MusicListening = Schemas['MusicListening'];
export type MusicPeriod = Schemas['MusicPeriod'];
export type MusicLyrics = Schemas['MusicLyrics'];
export type MusicSongPage = Schemas['MusicSongPage'];
export type MusicSongRef = Schemas['MusicSongRef'];
export type MusicSort = Schemas['MusicSort'];
export type MusicLetters = Schemas['MusicLetters'];
export type MusicProposal = Schemas['MusicProposal'];
export type MusicTagChange = Schemas['MusicTagChange'];
export type MusicSpelling = Schemas['MusicSpelling'];
export type MusicDiscGap = Schemas['MusicDiscGap'];
export type MusicTidy = Schemas['MusicTidy'];
export type MusicSettings = Schemas['MusicSettings'];
export type MusicView = Schemas['MusicView'];
export type PendingSpeaker = Schemas['PendingSpeaker'];
export type PlanPosition = Schemas['PlanPosition'];
export type PlaybackSession = Schemas['PlaybackSession'];
export type PlaybackSummary = Schemas['PlaybackSummary'];
export type Playlist = Schemas['Playlist'];
export type PlaylistCreate = Schemas['PlaylistCreate'];
export type PlaylistFile = Schemas['PlaylistFile'];
export type PlaylistImport = Schemas['PlaylistImport'];
export type PlaylistRules = Schemas['PlaylistRules'];
export type PlaylistUpdate = Schemas['PlaylistUpdate'];
export type Queue = Schemas['Queue'];
export type QueueEdit = Schemas['QueueEdit'];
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
