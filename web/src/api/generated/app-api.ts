/* Code generated from contracts/openapi/app-api.yaml. DO NOT EDIT. */
export interface paths {
    "/auth/login": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Sign in and start a session
         * @description Compares the username case-insensitively (FR-AUTH-003). An unknown
         *     username and a wrong password both answer `401 invalid_credentials`.
         *     After five consecutive failures for a username, further attempts are
         *     paused (`429 throttled`), with identical behavior for unknown
         *     usernames (NFR-AUTH-005). Sets both session cookies.
         */
        post: operations["login"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/auth/refresh": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Rotate the session credentials
         * @description Exchanges the refresh cookie for a new access and refresh token
         *     (FR-AUTH-004). Presenting an already rotated refresh token ends the
         *     session and answers `401 unauthenticated`. No request body.
         */
        post: operations["refreshSession"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/auth/logout": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * End the current session
         * @description Deletes the current session; both credentials stop working at once and both cookies are cleared (FR-AUTH-005, FR-APP-013).
         */
        post: operations["logout"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/auth/device-tokens": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Sign a program in and give it a token of its own
         * @description Checks the username and the password as `login` does, with the same
         *     answers and the same throttle (NFR-AUTH-005), but starts no session
         *     and sets no cookie (2.1.0, D-272, FR-AUTH-017). The program keeps
         *     the token and forgets the password.
         */
        post: operations["createDeviceToken"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/auth/device-tokens/revoke-current": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Give the presented device token back
         * @description The token stops working at once and its event streams close (2.1.0, D-272, FR-AUTH-017). A session cookie is not accepted here.
         */
        post: operations["revokeCurrentDeviceToken"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/auth/signup": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Redeem a signup invitation and create a standard account
         * @description Redeems the invitation token from the signup link and creates a
         *     standard account in one transaction (FR-AUTH-011). The new account
         *     joins the default user group and gets no other grants. No session is
         *     created (D-043). The response carries the account's reset code, shown
         *     once (FR-AUTH-012, FR-APP-012).
         *
         *     Errors: `400 invitation_invalid`, `400 password_policy`,
         *     `400 validation_failed` (username format), `409 username_taken`
         *     (FR-AUTH-002). A rejected request creates nothing.
         */
        post: operations["signup"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/auth/recover/reset-code": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Set a new password with the reset code
         * @description Processes username, current reset code and new password in one request
         *     (FR-AUTH-006). On success the old reset code and outstanding recovery
         *     links are invalidated, all sessions end, and a new reset code is
         *     returned once.
         *
         *     An unknown username and a wrong code answer the same
         *     `401 invalid_credentials` with indistinguishable timing (NFR-SEC-003).
         *     Failures count toward the throttle shared with sign-in (NFR-AUTH-005).
         */
        post: operations["recoverWithResetCode"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/auth/recover/link": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Set a new password through an administrator-issued recovery link
         * @description Redeems the token from the recovery link (FR-AUTH-015). Success
         *     consumes the link, revokes the account's other outstanding links,
         *     ends all sessions and returns a new reset code once.
         *     Errors: `400 recovery_link_invalid`, `400 password_policy`.
         */
        post: operations["recoverWithLink"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/me": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** Read the signed-in user's profile */
        get: operations["getMe"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        /** Change the caller's avatar */
        patch: operations["updateMe"];
        trace?: never;
    };
    "/me/sessions": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List the caller's own live sign-in sessions
         * @description Never returns tokens or token hashes (FR-AUTH-016, FR-APP-005).
         */
        get: operations["listMySessions"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/me/sessions/{authSessionId}/end": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description A sign-in session, not a playback session. */
                authSessionId: components["parameters"]["AuthSessionId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * End one of the caller's own sessions
         * @description Invalidates both credentials of that session at once (FR-AUTH-016).
         *     A session of another user, or an unknown one, answers
         *     `404 not_found`. Ending the current session behaves like `logout`
         *     and clears both cookies.
         */
        post: operations["endMySession"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/me/device-tokens": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List the programs signed in with a device token of the caller
         * @description Never returns a token or a token hash (2.1.0, D-272, FR-AUTH-017, FR-APP-005).
         */
        get: operations["listMyDeviceTokens"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/me/device-tokens/{deviceTokenId}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                deviceTokenId: components["parameters"]["DeviceTokenId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        post?: never;
        /**
         * Sign one of these programs out
         * @description The token stops working at once and its event streams close; what
         *     plays goes on (2.1.0, D-272, FR-AUTH-017). A token of another user,
         *     or an unknown one, answers `404 not_found`.
         */
        delete: operations["revokeMyDeviceToken"];
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/me/bluetooth-phones": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List the phones remembered for the caller
         * @description The phones the caller paired with a speaker (1.24.0, D-253,
         *     FR-AUDIO-024), one entry per phone and speaker. Nobody else sees
         *     them, administrators included.
         */
        get: operations["listMyBluetoothPhones"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/me/bluetooth-phones/{phoneId}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description A phone remembered for the caller on one speaker. */
                phoneId: components["parameters"]["RememberedPhoneId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        post?: never;
        /**
         * Forget one of the caller's remembered phones
         * @description The phone needs a new comparison before it connects to that speaker
         *     again (1.24.0, D-253, FR-AUDIO-024). It works while the speaker is
         *     offline: the speaker deletes its key at its next Bluetooth start
         *     and cannot be reached over Bluetooth before. A playback started
         *     before the removal, also one that still waits for its phone, may
         *     go on with it once; the phone is not remembered again by that. A phone of another user, or an unknown one,
         *     answers `404 not_found`.
         */
        delete: operations["forgetMyBluetoothPhone"];
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/me/sessions/end-others": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * End all of the caller's sessions except the current one
         * @description Succeeds without change when there are no other sessions (FR-AUTH-016).
         */
        post: operations["endMyOtherSessions"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/avatars": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List the keys of the built-in avatar set
         * @description The valid values of `avatar` (D-105, D-108). `updateMe` rejects any
         *     other key with `400 validation_failed`. The set is fixed by the
         *     server release, so it can change without a contract change.
         */
        get: operations["listAvatars"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/me/password": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Change the caller's password
         * @description Requires the current password (FR-AUTH-007). On success all of the
         *     caller's other sessions end; the current one stays, and so do the
         *     device tokens (D-272).
         *     A wrong current password counts toward the per-username throttle
         *     shared with sign-in and reset-code recovery (NFR-AUTH-005, D-208).
         *     While the caller's username is paused the request answers
         *     `429 throttled` with `Retry-After` and the password is not
         *     evaluated; a completed password change clears the failure streak (1.9.0).
         *     Errors: `403 wrong_password`, `400 password_policy`, `429 throttled`.
         */
        post: operations["changeMyPassword"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/me/delete": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Delete the caller's own account
         * @description Standard users only (FR-AUTH-013, D-009). Requires the current
         *     password. Deletion ends all sessions and removes the user's own
         *     permission data and group memberships (FR-AUTH-009). Uses POST rather
         *     than DELETE because the request carries a body.
         *     A wrong current password counts toward the per-username throttle
         *     shared with sign-in and reset-code recovery (NFR-AUTH-005, D-208).
         *     While the caller's username is paused the request answers
         *     `429 throttled` with `Retry-After` and the password is not
         *     evaluated; a completed deletion clears the failure streak (1.9.0).
         *     `409 administrator_self_delete` is answered before the throttle is
         *     asked, because it evaluates no password.
         *     Errors: `403 wrong_password`, `409 administrator_self_delete`,
         *     `429 throttled`.
         */
        post: operations["deleteMyAccount"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/users": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** List all accounts */
        get: operations["listUsers"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/users/{userId}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                userId: components["parameters"]["UserId"];
            };
            cookie?: never;
        };
        /**
         * Read an account
         * @description A standard user may read only their own account; other IDs answer `404 not_found`.
         */
        get: operations["getUser"];
        put?: never;
        post?: never;
        /**
         * Delete an account
         * @description Ends all of the user's sessions and removes their own permission data
         *     and group memberships (FR-AUTH-009). Refused with
         *     `409 last_administrator` for the last administrator.
         */
        delete: operations["deleteUser"];
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/users/{userId}/administrator": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                userId: components["parameters"]["UserId"];
            };
            cookie?: never;
        };
        get?: never;
        /**
         * Grant or revoke administrator status
         * @description Refused with `409 last_administrator` when it would remove the last administrator (FR-PERM-012).
         */
        put: operations["setAdministratorStatus"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/users/{userId}/sessions/end": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                userId: components["parameters"]["UserId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * End all sessions of another user
         * @description Invalidates every session and every device token of the user at once (FR-AUTH-005, FR-AUTH-017). Applies to the caller's own account too.
         */
        post: operations["endUserSessions"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/users/{userId}/recovery-links": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                userId: components["parameters"]["UserId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Issue a password recovery link for a standard user
         * @description Returns the link once; only its hash is stored (NFR-AUTH-002).
         *     Default lifetime 24 hours (D-044). Refused with
         *     `409 administrator_recovery` for administrator accounts.
         */
        post: operations["issueRecoveryLink"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/users/{userId}/rights": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                userId: components["parameters"]["UserId"];
            };
            cookie?: never;
        };
        /**
         * Read a user's direct grants and effective rights
         * @description Standard users may read only their own rights; other IDs answer `404 not_found` (FR-PERM-010).
         */
        get: operations["getUserRights"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/users/{userId}/grants/{itemKind}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                userId: components["parameters"]["UserId"];
                itemKind: components["parameters"]["ItemKind"];
            };
            cookie?: never;
        };
        get?: never;
        /**
         * Replace a user's direct grants of one item kind
         * @description The stored grants of that kind equal the submitted set afterwards
         *     (FR-PERM-002). Every item carries Use; `manage: true` adds Manage
         *     (D-014). Unknown item IDs answer `400 validation_failed`.
         */
        put: operations["replaceUserGrants"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/invitations": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List outstanding and recent invitations
         * @description Tokens are never returned after issuance.
         */
        get: operations["listInvitations"];
        put?: never;
        /**
         * Issue a signup invitation
         * @description Returns the single-use signup link once. Default lifetime 7 days, configurable (FR-AUTH-014, D-044).
         */
        post: operations["createInvitation"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/invitations/{invitationId}/revoke": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                invitationId: components["schemas"]["Id"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Revoke an unused invitation
         * @description Revoking an already revoked invitation succeeds without change. A redeemed or expired invitation answers `400 invitation_invalid`.
         */
        post: operations["revokeInvitation"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/user-groups": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** List user groups */
        get: operations["listUserGroups"];
        put?: never;
        /**
         * Create a user group
         * @description Creates the group with an empty permission set and no members. Errors include `409 name_taken`.
         */
        post: operations["createUserGroup"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/user-groups/{userGroupId}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                userGroupId: components["parameters"]["UserGroupId"];
            };
            cookie?: never;
        };
        /** Read a user group with members and grants */
        get: operations["getUserGroup"];
        put?: never;
        post?: never;
        /**
         * Delete a user group
         * @description Removes its members' memberships and its grants. The default group answers `409 default_group_protected` (FR-PERM-009).
         */
        delete: operations["deleteUserGroup"];
        options?: never;
        head?: never;
        /**
         * Rename a user group
         * @description The default group can be renamed (FR-PERM-009). Errors include `409 name_taken`.
         */
        patch: operations["renameUserGroup"];
        trace?: never;
    };
    "/user-groups/{userGroupId}/members": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                userGroupId: components["parameters"]["UserGroupId"];
            };
            cookie?: never;
        };
        get?: never;
        /**
         * Replace a user group's membership
         * @description The stored membership equals the submitted set of existing users afterwards (FR-PERM-008). Unknown user IDs answer `400 validation_failed`.
         */
        put: operations["replaceUserGroupMembers"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/user-groups/{userGroupId}/grants/{itemKind}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                userGroupId: components["parameters"]["UserGroupId"];
                itemKind: components["parameters"]["ItemKind"];
            };
            cookie?: never;
        };
        get?: never;
        /**
         * Replace a user group's grants of one item kind
         * @description Same semantics as `replaceUserGrants` (FR-PERM-002).
         */
        put: operations["replaceUserGroupGrants"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/pending-speakers": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** List speaker nodes waiting for adoption */
        get: operations["listPendingSpeakers"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/pending-speakers/{speakerId}/adopt": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                speakerId: components["parameters"]["SpeakerId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Adopt a pending speaker
         * @description Requires the node's one-time pairing code, valid for 10 minutes after
         *     node setup shows it (FR-DISC-002, D-044). Assigns a name and an
         *     optional room. The node receives its credential through the pairing
         *     exchange of the Client API (IR-DISC-001), not through this response.
         *     Errors: `400 pairing_code_invalid`, `409 name_taken`,
         *     `409 speaker_not_pending`; an unknown `roomId` is
         *     `400 validation_failed`.
         */
        post: operations["adoptSpeaker"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/pending-speakers/{speakerId}/reject": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                speakerId: components["parameters"]["SpeakerId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Reject a pending speaker
         * @description The node stays rejected until it is set up again. Errors include `409 speaker_not_pending`.
         */
        post: operations["rejectSpeaker"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/speakers": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List the adopted speakers the caller can see
         * @description Returns every adopted speaker within the caller's effective Use,
         *     including Use inherited from rooms and speaker groups, online or
         *     Offline (FR-PERM-004, FR-DISC-005, FR-DISC-007). Administrators see
         *     all adopted speakers.
         */
        get: operations["listSpeakers"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/speakers/{speakerId}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                speakerId: components["parameters"]["SpeakerId"];
            };
            cookie?: never;
        };
        /** Read a speaker */
        get: operations["getSpeaker"];
        put?: never;
        post?: never;
        /**
         * Remove an adopted speaker
         * @description Works online or offline (FR-SPKR-004). If the speaker is in an active
         *     session, that session is ended first; for a room or group session the
         *     caller also needs Use on that target (FR-SPKR-005, D-036), otherwise
         *     `403 forbidden`. Revokes the node credential and removes the speaker
         *     from every room, group and grant. The response reports the ended
         *     session's stop result when there was one. When a reachable member
         *     refuses its cleanup, the session is kept and the speaker is not
         *     removed: `502 node_refused` naming the refusing speakers (D-159).
         */
        delete: operations["removeSpeaker"];
        options?: never;
        head?: never;
        /**
         * Change a speaker's name, description, room or saved volume
         * @description Partial update: omitted fields stay unchanged; `roomId: null` means
         *     "no room"; `description: null` or `""` clears it (IR-SPKR-001).
         *     Applied atomically per field set (NFR-SPKR-001).
         *
         *     - `name`, `description`, `savedVolume`: Manage on the speaker
         *       (FR-SPKR-002, FR-AUDIO-005).
         *     - `roomId`: Manage on the speaker and on every affected room, and no
         *       active session targeting an affected room (`409 target_playing`,
         *       FR-SPKR-003). Changing the room clears the speaker's plan position.
         *
         *     A saved volume is applied at once (FR-AUDIO-005): in an active
         *     session it becomes the speaker's individual level, scaled by the
         *     unchanged master, and the answer carries it in `sessionVolume`. A
         *     changed `savedVolume` of an offline speaker is refused with
         *     `409 speaker_offline`, naming the speaker. The value is stored even
         *     when the speaker does not confirm the new level; it then takes it
         *     with its next renewal or session.
         *
         *     A refused request changes nothing. Errors include `409 name_taken`;
         *     an unknown `roomId` is `400 validation_failed`; a caller with Use but
         *     not Manage gets `403 forbidden`.
         */
        patch: operations["updateSpeaker"];
        trace?: never;
    };
    "/speakers/{speakerId}/outputs": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                speakerId: components["parameters"]["SpeakerId"];
            };
            cookie?: never;
        };
        /**
         * List the audio outputs a speaker offers
         * @description Asks the node, bounded by the node-call limit (NFR-PLAY-002).
         */
        get: operations["listSpeakerOutputs"];
        /**
         * Select a speaker's audio output
         * @description Only while the speaker is idle (`409 speaker_not_idle`, FR-PLAY-008). Errors include `400 output_unknown`.
         */
        put: operations["selectSpeakerOutput"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/speakers/{speakerId}/session-volume": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                speakerId: components["parameters"]["SpeakerId"];
            };
            cookie?: never;
        };
        get?: never;
        /**
         * Set a playing speaker's individual level for its current session
         * @description Applies to the active session the speaker currently belongs to,
         *     whatever its origin. The caller needs only Use on the speaker,
         *     direct or inherited (FR-AUDIO-009). The request needs no session ID,
         *     and the response reveals none when the caller has no Use on the
         *     session's origin (FR-PLAY-007).
         *
         *     The level is temporary. The saved volume is not overwritten and is
         *     restored when the session ends. In a room or group session the
         *     output is the individual level × master (FR-AUDIO-010).
         *
         *     Errors: `409 speaker_offline` (the speaker is offline),
         *     `409 session_not_active` (the speaker is in no active session, or
         *     its session is stopping or ending). For a speaker that was just
         *     added and is not prepared yet, the level is stored, the answer is
         *     `200`, and the speaker joins at that level (2.0.0, D-268). A refused or undelivered change
         *     is never reported as applied.
         */
        put: operations["setSpeakerSessionVolume"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/speakers/{speakerId}/logs": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                speakerId: components["parameters"]["SpeakerId"];
            };
            cookie?: never;
        };
        /**
         * Read a speaker's most recent stored log lines
         * @description Read-only view of lines the server already stores (FR-APP-015,
         *     FR-OPS-013); it does not contact the node. Redaction and retention
         *     rules apply. Content is plain text to be rendered as text.
         */
        get: operations["getSpeakerLogs"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/speakers/{speakerId}/media-path-test": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                speakerId: components["parameters"]["SpeakerId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Test a speaker's media path
         * @description Tests, stage by stage, whether the server reaches the speaker's node
         *     and whether the node receives a stream from the media server
         *     (NFR-AUDIO-002, D-214, ADR 0120). It makes no sound, needs no
         *     session and does not disturb one that runs. It does not prove that
         *     the speaker is audible, nor playback quality or synchronization.
         *
         *     A stage that fails is part of the `200` result, never `502` or
         *     `504`; stages after it are `not_tested`. An offline speaker is
         *     tested too. The answer comes within two node-call limits
         *     (NFR-PLAY-002). A second request for the same speaker while a test
         *     runs gets the result of that test. The result is not stored.
         */
        post: operations["testSpeakerMediaPath"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/floors": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** List the floors of the house */
        get: operations["listFloors"];
        /**
         * Put the floors in another order
         * @description `floorIds` names every floor exactly once, the lowest first. A list that no longer fits, for example because
         *     another administrator added a floor, answers `400 validation_failed` and changes nothing.
         */
        put: operations["setFloorOrder"];
        /**
         * Add a floor on top of the others
         * @description Errors include `409 name_taken`.
         */
        post: operations["createFloor"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/floors/{floorId}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                floorId: components["parameters"]["FloorId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        post?: never;
        /**
         * Delete a floor
         * @description Its rooms stay, without a floor and without a place (FR-ROOM-011).
         */
        delete: operations["deleteFloor"];
        options?: never;
        head?: never;
        /**
         * Rename a floor
         * @description Errors include `409 name_taken`.
         */
        patch: operations["updateFloor"];
        trace?: never;
    };
    "/house/places": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        /**
         * Arrange rooms on their floor and change their size
         * @description Changes the places, and where `size` is given the plans, of the rooms it names and of no other room, all or none. A room that is not on `floorId` any
         *     more is skipped, because another device moved it meanwhile. An unknown floor or room answers
         *     `400 validation_failed`. Overlapping places are taken: how rooms make way is up to the picture (ADR 0189).
         *
         *     A room that only moves takes its speakers along. When `size` changes a room that has a place and a plan, its
         *     speakers stay where they stand in the house, and one that would stand outside goes to the nearest wall. A room
         *     without a place keeps its speakers at the same distance from its middle. A room without a plan gets one.
         */
        patch: operations["setRoomPlaces"];
        trace?: never;
    };
    "/rooms": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** List the rooms the caller can see */
        get: operations["listRooms"];
        put?: never;
        /**
         * Create a room
         * @description Errors include `409 name_taken`.
         */
        post: operations["createRoom"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/rooms/{roomId}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                roomId: components["parameters"]["RoomId"];
            };
            cookie?: never;
        };
        /** Read a room with its member speakers */
        get: operations["getRoom"];
        put?: never;
        post?: never;
        /**
         * Delete a room
         * @description Ends any active session targeting the room first (FR-ROOM-009), then
         *     deletes the room and its grants and clears its speakers' assignments
         *     in one transaction (FR-ROOM-003, NFR-ROOM-001). Speakers stay adopted.
         *     When a reachable member refuses its cleanup, the session is kept and
         *     the room is not deleted: `502 node_refused` naming the refusing
         *     speakers (D-159).
         */
        delete: operations["deleteRoom"];
        options?: never;
        head?: never;
        /**
         * Change a room's name, description, symbol or floor
         * @description Partial update (IR-ROOM-001). Errors include `409 name_taken`; a refused change leaves the room unchanged (FR-ROOM-002). A room that changes its floor loses its place (FR-ROOM-012).
         */
        patch: operations["updateRoom"];
        trace?: never;
    };
    "/rooms/{roomId}/members": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                roomId: components["parameters"]["RoomId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Add speakers to or remove speakers from a room
         * @description The room-view entry point for speaker assignment (FR-ROOM-008). Same
         *     checks as `updateSpeaker` with `roomId`: Manage on each speaker and
         *     each affected room (including a speaker's previous room), and no
         *     active session targeting an affected room (`409 target_playing`).
         *     Applied atomically; a refusal changes nothing.
         */
        post: operations["changeRoomMembers"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/rooms/{roomId}/plan": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                roomId: components["parameters"]["RoomId"];
            };
            cookie?: never;
        };
        /**
         * Read the room plan with speaker positions
         * @description Positions are included only for member speakers the caller can see. `404 not_found` when the room has no plan.
         */
        get: operations["getRoomPlan"];
        /**
         * Create or resize the room plan
         * @description Shrinking the plan clears positions that fall outside it (data model,
         *     `speaker_positions`). The plan's origin `(0, 0)` is its bottom-left
         *     corner: `x` runs to the right and `y` upwards (D-206).
         */
        put: operations["putRoomPlan"];
        post?: never;
        /** Delete the room plan and its positions */
        delete: operations["deleteRoomPlan"];
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/rooms/{roomId}/plan/positions/{speakerId}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                roomId: components["parameters"]["RoomId"];
                speakerId: components["parameters"]["SpeakerId"];
            };
            cookie?: never;
        };
        get?: never;
        /**
         * Set or move a speaker's position on this room's plan
         * @description The position must lie inside the plan (`400 validation_failed`).
         *     `404 not_found` when the caller cannot see the room or the speaker,
         *     or the room has no plan. `409 speaker_not_in_room` when the speaker
         *     is not assigned to this room, for example because another device
         *     moved it meanwhile (FR-SPKR-009, D-206).
         */
        put: operations["setRoomSpeakerPosition"];
        post?: never;
        /**
         * Clear a speaker's position on this room's plan
         * @description `404 not_found` when the caller cannot see the room or the speaker,
         *     or the room has no plan. `409 speaker_not_in_room` when the speaker
         *     is not assigned to this room (D-206).
         */
        delete: operations["clearRoomSpeakerPosition"];
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/speaker-groups": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** List the speaker groups the caller can see */
        get: operations["listSpeakerGroups"];
        put?: never;
        /**
         * Create a speaker group
         * @description Administrators may create a group with or without members. A standard
         *     user needs Manage on every initial member and at least one member,
         *     and receives direct Use and Manage on the new group in the same
         *     transaction (FR-GRP-001). Errors include `409 name_taken`.
         */
        post: operations["createSpeakerGroup"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/speaker-groups/{speakerGroupId}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                speakerGroupId: components["parameters"]["SpeakerGroupId"];
            };
            cookie?: never;
        };
        /** Read a speaker group with its complete member list */
        get: operations["getSpeakerGroup"];
        put?: never;
        post?: never;
        /**
         * Delete a speaker group
         * @description Ends any active session targeting the group first; members stay adopted (FR-GRP-003). When a reachable member refuses its cleanup, the session is kept and the group is not deleted, `502 node_refused` naming the refusing speakers (D-159).
         */
        delete: operations["deleteSpeakerGroup"];
        options?: never;
        head?: never;
        /**
         * Change a group's metadata or membership
         * @description Partial update. Membership changes only through `addSpeakerIds` and
         *     `removeSpeakerIds` (IR-GRP-001); they need Manage on the group and on
         *     every affected speaker (FR-GRP-005), members must be adopted, and
         *     they are refused with `409 target_playing` while a session targets
         *     the group (FR-GRP-004). The whole request is applied in one
         *     transaction or not at all (NFR-GRP-001).
         */
        patch: operations["updateSpeakerGroup"];
        trace?: never;
    };
    "/spotify": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Read the state of the Spotify Connect experiment
         * @description Says whether the server runs with the experiment, whether a key is
         *     set, what the receiver software does, and which speakers and rooms
         *     are visible (2.4.0, D-279, FR-AUDIO-004). The key itself is never
         *     returned. Without the experiment `enabled` is false and the rest is
         *     empty; the other operations then answer `404 not_found`.
         */
        get: operations["getSpotifySettings"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/spotify/key": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        /**
         * Store the Spotify Soloist API key
         * @description Stores or replaces the key that an administrator created with their
         *     own Spotify account (2.4.0, D-279, ADR 0168). With
         *     `acceptTerms: true` the administrator accepts Spotify's terms and
         *     lets the server download Spotify Soloist from Spotify and renew it.
         *     The server cannot tell whether Spotify accepts the key: Soloist
         *     reports that only when someone connects.
         */
        put: operations["setSpotifyKey"];
        post?: never;
        /**
         * Remove the Spotify Soloist API key
         * @description Removes the key and every stored Spotify sign-in, ends the running
         *     Spotify sessions and hides every speaker and room from Spotify
         *     (2.4.0, D-279). The visibility choices stay for a later key.
         *     Repeating the call changes nothing.
         */
        delete: operations["deleteSpotifyKey"];
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/speakers/{speakerId}/spotify-visibility": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                speakerId: components["parameters"]["SpeakerId"];
            };
            cookie?: never;
        };
        get?: never;
        /**
         * Show or hide a speaker in Spotify
         * @description Decides whether the speaker appears as a device in the Spotify apps
         *     on the LAN (2.4.0, D-279, FR-AUDIO-004). It appears only while a key
         *     is set and the speaker is free and online. Hiding it while Spotify
         *     plays on it ends that session. Repeating the call changes nothing.
         *     `404 not_found` also when the server runs without the experiment.
         */
        put: operations["setSpeakerSpotifyVisibility"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/rooms/{roomId}/spotify-visibility": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                roomId: components["parameters"]["RoomId"];
            };
            cookie?: never;
        };
        get?: never;
        /**
         * Show or hide a room in Spotify
         * @description Decides whether the room appears as a device in the Spotify apps
         *     on the LAN (2.4.0, D-279, FR-AUDIO-004). It appears only while a key
         *     is set and the room is free and online. Hiding it while Spotify
         *     plays on it ends that session. Repeating the call changes nothing.
         *     `404 not_found` also when the server runs without the experiment.
         */
        put: operations["setRoomSpotifyVisibility"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/playback/sessions": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** List the active sessions whose origin the caller can use */
        get: operations["listPlaybackSessions"];
        put?: never;
        /**
         * Start playback on a speaker, room or speaker group
         * @description Validates the source before contacting any node
         *     (`400 source_unsupported`, FR-PLAY-009). Rejects the whole start if
         *     any requested speaker is in an active session, even offline
         *     (`409 speaker_busy` with `details.speakerIds`, FR-PLAY-005). A group
         *     with no members is `409 group_empty`; a target with no online member
         *     is `409 no_online_member`; an offline individual speaker is
         *     `409 speaker_offline` (FR-PLAY-006).
         *
         *     Room and group starts admit only online members and list the skipped
         *     ones. The answer comes once every admitted output has confirmed it is
         *     prepared (NFR-PLAY-001); it does not wait for the audio source
         *     (NFR-PLAY-002, IR-PLAY-003): a Bluetooth session typically answers in
         *     `sourceStatus: waiting`. A node failure during preparation ends the
         *     start with `502 node_refused` or `504 node_timeout` after
         *     compensating the prepared nodes; existing playback is unchanged.
         *
         *     For a file source, the caller must also have effective Use on the
         *     library, which must be enabled and available (FR-AUDIO-013). An
         *     administrator without a library grant of their own needs it published
         *     too, and gets `409 library_unavailable` otherwise; a library grant
         *     opens an unpublished one to its holder (FR-AUDIO-014, D-176). A
         *     folder is queued in the order `sort` names, or in a random order
         *     with `shuffle: true`, which also starts the session with shuffle on;
         *     the order `sort` names is then the original order (FR-AUDIO-014,
         *     FR-AUDIO-020). A file is queued alone, or with
         *     `continueFolder: true` followed by the files after it in its folder
         *     (1.26.0, D-264).
         */
        post: operations["startPlayback"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/playback/sessions/{sessionId}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                sessionId: components["parameters"]["SessionId"];
            };
            cookie?: never;
        };
        /** Read a session's state, members, volumes and file progress */
        get: operations["getPlaybackSession"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/playback/sessions/{sessionId}/stop": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                sessionId: components["parameters"]["SessionId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Stop a session
         * @description Any administrator or user with Use on the session's origin
         *     may stop it, regardless of who started it (FR-PLAY-002, D-036).
         *     Records terminal stopping intent, orchestrates cleanup on the
         *     coordinator and all admitted outputs within the node-call limit,
         *     ends the backend session and releases reservations. Members that do
         *     not confirm are reported as unconfirmed, not as silent (D-048).
         *     A reachable member that refuses its cleanup keeps its reservation in a
         *     terminal stopping session and is reported as refused; the others are
         *     released. Stopping an already stopping session retries the cleanup of
         *     the members it still holds and returns the new result (D-159).
         */
        post: operations["stopPlayback"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/playback/sessions/{sessionId}/targets": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                sessionId: components["parameters"]["SessionId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Add a speaker, room or speaker group to a running playback
         * @description 1.19.0 (D-245, FR-PLAY-013). The session plays on and the place's
         *     speakers that are not in it yet join it. When all are in it already
         *     the answer is the unchanged session. Offline speakers of a room or
         *     group go to `skippedSpeakerIds`.
         *
         *     The answer does not wait for the speakers: a new member is `starting`
         *     until it plays, starts at its saved volume times the master, and
         *     shows `output_fault` or `recovering` while a failed join is tried
         *     again. A session on one speaker gets the master volume 100.
         *
         *     A speaker in another playback answers `409 speaker_busy`. With
         *     `details.sessionIds` the caller may take the speakers over: repeat
         *     the request with `takeOver: true`. Without it at least one of them
         *     belongs to a playback the caller may not stop, or that is starting or
         *     stopping, and `details.speakerIds` lists those. With
         *     `takeOverSessionIds` only the playbacks the user was asked about
         *     lose speakers (2.0.0, D-268): when another one holds a speaker of
         *     the place by now, the answer is `409 speaker_busy` again, with every
         *     playback concerned in `details.sessionIds`. After a takeover the
         *     other playback goes on in its remaining speakers; it ends when no
         *     online one remains or it loses the speaker that receives its phone.
         *
         *     Other errors: `409 session_not_active`, `409 speaker_offline`,
         *     `409 no_online_member`, `409 group_empty`, and
         *     `503 audio_engine_unavailable`. Nothing changes on any error.
         *     A Spotify session keeps its speakers: `409 wrong_source` (2.4.0, D-279).
         */
        post: operations["addPlaybackTarget"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/playback/sessions/{sessionId}/targets/remove": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                sessionId: components["parameters"]["SessionId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Take a speaker, room or speaker group out of a running playback
         * @description 1.19.0 (D-245, FR-PLAY-013). The place's speakers leave the session
         *     and the others play on. When none of them is in it the answer is the
         *     unchanged session with no `members`. The speakers are free at once and
         *     return to their saved volume; `members` tells which confirmed that
         *     they are silent. One that did not is bounded by NFR-AUDIO-006.
         *
         *     When no speaker that joined through the origin remains, the session
         *     belongs to the place that has been in it longest: `origin`,
         *     `originName` and the rights change. `session` is null when the caller
         *     has no Use on that place.
         *
         *     `409 member_required`: no online speaker would remain (stop the
         *     session instead), or the place holds the speaker that receives the
         *     phone (`sourceSpeakerId`). Other errors: `409 session_not_active`, and
         *     `503` when other changes of places keep it from being done now.
         *     A Spotify session keeps its speakers: `409 wrong_source` (2.4.0, D-279).
         */
        post: operations["removePlaybackTarget"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/playback/sessions/{sessionId}/master-volume": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                sessionId: components["parameters"]["SessionId"];
            };
            cookie?: never;
        };
        get?: never;
        /**
         * Set a room or group session's master volume
         * @description Recomputes each member's output as individual level × master
         *     (FR-AUDIO-010). Individual levels and saved volumes stay. A session
         *     on one speaker to which nothing was added has no master; such a
         *     request answers `400 validation_failed`.
         */
        put: operations["setMasterVolume"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/playback/sessions/{sessionId}/pause": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                sessionId: components["parameters"]["SessionId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Pause a session
         * @description Keeps the current item, position and reservations (FR-AUDIO-017).
         *     For a Spotify session (2.4.0) the control goes to Spotify; `200` means
         *     Spotify took it, and the state follows as a session event.
         *     `409 control_unavailable` means that Spotify does not take it now or
         *     did not confirm it, also because its service cannot be reached; an
         *     unconfirmed control may still take effect.
         *     For a Bluetooth session (1.18.0, D-243, FR-AUDIO-023) the control goes
         *     to the phone. `200` means the phone confirmed the pause; the session in the
         *     answer is as it was read, and the phone's state and song follow as
         *     session events. `409 control_unavailable`: the phone does not take
         *     the control now (`controls`). `504 phone_no_response`: the phone did
         *     not confirm it within 3 seconds. Right behind a resume
         *     the phone has not confirmed, a phone that still reports paused after
         *     the 3 seconds counts as confirmed.
         */
        post: operations["pausePlayback"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/playback/sessions/{sessionId}/resume": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                sessionId: components["parameters"]["SessionId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Resume a paused session
         * @description Continues at the retained position after current authority and
         *     synchronization checks (FR-AUDIO-017). For a Spotify session
         *     see `pausePlayback` (2.4.0).
         *     `409 library_unavailable`: the file could not be checked in time, or
         *     its library cannot be read now (2.3.0, D-282); the session stays
         *     paused.
         *     For a Bluetooth session (1.18.0, D-243, FR-AUDIO-023) the control goes
         *     to the phone. `200` means the phone confirmed that it plays; the session in the
         *     answer is as it was read, and the phone's state and song follow as
         *     session events. `409 control_unavailable`: the phone does not take
         *     the control now (`controls`). `504 phone_no_response`: the phone did
         *     not confirm it within 3 seconds. Right behind a pause
         *     the phone has not confirmed, a phone that still reports playing after
         *     the 3 seconds counts as confirmed.
         */
        post: operations["resumePlayback"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/playback/sessions/{sessionId}/seek": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                sessionId: components["parameters"]["SessionId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Move a file session to a position in its current file
         * @description Moves the current item to `positionMs` (1.13.0, D-231, ADR 0103).
         *     A connected session continues from there after the same checks as
         *     `resumePlayback`; a paused session stays paused and later resumes
         *     there. The current item, the queue and the repeat mode do not
         *     change; the incarnation advances once. Previous's 3-second rule then
         *     counts from the new position.
         *     Only a file whose duration is known can be moved
         *     (`file.mediaDurationMs`): otherwise `409 seek_unavailable`. A
         *     position at or after the duration answers `400 validation_failed`
         *     with the field `positionMs` and the problem `out_of_range`.
         *     Non-file sessions answer `409 wrong_source`; a session that is not
         *     active answers `409 session_not_active`.
         *     `409 library_unavailable`: the file could not be checked in time, or
         *     its library cannot be read now (2.3.0, D-282); nothing changed. When the file no longer opens, the session continues
         *     as `resumePlayback` does over such an item.
         */
        post: operations["seekPlayback"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/playback/sessions/{sessionId}/next": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                sessionId: components["parameters"]["SessionId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Advance a file or Bluetooth session to the next item
         * @description Advances to the next item that opens, skipping failed ones with
         *     `lastItemError`. At the final item with repeat `off` this initiates
         *     normal ending; the response then shows `lifecycle` `stopping` or
         *     `ending`. With repeat `all` or `one` the queue continues from its
         *     first item instead, and normal ending starts only when no item of one
         *     lap opens (FR-AUDIO-017). A file whose duration is known advances the
         *     same way by itself at its end; with repeat `one` it then plays again.
         *     When the queue continues from its first item with shuffle on, it takes
         *     a new random order, whose first item is not the one that last played
         *     when two items differ; with shuffle off it takes the original order.
         *     A continuation that changes the order advances `queueRevision`.
         *     `409 library_unavailable`: no item could be checked in time, or none
         *     opened and a library cannot be read now (2.3.0, D-282); nothing
         *     changed.
         *     `409 stale_queue_revision` (`details.currentQueueRevision`): the
         *     request carried a `queueRevision` and the queue has changed since
         *     (1.12.0, D-230); nothing changed. Re-read the session and the queue
         *     before pressing Next again, so a Next that would now end the playback
         *     is not sent unseen. Without `queueRevision` the advance is bound to
         *     the incarnation only, as before.
         *     `409 stale_incarnation` whose `currentIncarnation` equals the one sent
         *     means queue edits interrupted the advance repeatedly: re-read the
         *     session and retry.
         *     For a Bluetooth session (1.18.0, D-243, FR-AUDIO-023) the control goes
         *     to the phone. `200` means the phone plays another song; the session in the
         *     answer is as it was read, and the phone's state and song follow as
         *     session events. It never ends the session. `queueRevision`
         *     is refused with `400 validation_failed` (`not_allowed`). `409 control_unavailable`: the phone does not take
         *     the control now (`controls`). `504 phone_no_response`: the phone did
         *     not confirm it within 3 seconds.
         *     For a Spotify session see `pausePlayback` (2.4.0); the song follows as
         *     a session event.
         */
        post: operations["nextQueueItem"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/playback/sessions/{sessionId}/previous": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                sessionId: components["parameters"]["SessionId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Go back in a file or Bluetooth session
         * @description Restarts the current item when its position is above 3 seconds or it
         *     is the first one; otherwise the nearest earlier item that opens
         *     becomes current at position 0, and the items passed are pending
         *     again. It never wraps backwards. When neither an earlier item nor the
         *     current one opens, the items after it are tried as in
         *     `nextQueueItem`. The source status is kept: a paused session stays
         *     paused (FR-AUDIO-017). The queue's order and revision do
         *     not change, unless trying later items continues from the first item as
         *     in `nextQueueItem`.
         *     `409 library_unavailable`: no item could be checked in time, or none
         *     opened and a library cannot be read now (2.3.0, D-282); nothing
         *     changed.
         *     `409 stale_incarnation` whose `currentIncarnation` equals the one sent
         *     means queue edits interrupted the advance repeatedly: re-read the
         *     session and retry.
         *     For a Bluetooth session (1.18.0, D-243, FR-AUDIO-023) the command goes
         *     to the phone, which decides between the start of the song and the
         *     song before. `200` means it was sent: a phone does not report that it
         *     started the same song again, so there is no `phone_no_response` here.
         *     `409 control_unavailable`: the phone does not take the control now.
         *     For a Spotify session see `pausePlayback` (2.4.0); the song follows as
         *     a session event, and Spotify decides between the start of the
         *     song and the song before.
         */
        post: operations["previousQueueItem"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/playback/sessions/{sessionId}/play-item": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                sessionId: components["parameters"]["SessionId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Play a chosen item of a file session's queue
         * @description Makes the item at `position` current at position 0 and plays it
         *     (1.16.0, D-238), whether it lies before or after the current item;
         *     the current item itself starts again. The queue goes on from there:
         *     the items after the chosen one are pending. The queue's order, its
         *     revision, the shuffle state and the repeat mode do not change; the
         *     incarnation advances once. A paused session starts playing.
         *     `400 item_unsupported`: the file at `position` cannot be opened
         *     (unreadable, unsupported or damaged). Nothing changed: the current
         *     item keeps playing, or stays paused, and no other item is tried.
         *     A `position` outside the queue answers `400 validation_failed` with
         *     the field `position` and the problem `out_of_range`.
         *     `409 stale_queue_revision` (`details.currentQueueRevision`): the
         *     queue has changed since the caller read it, so `position` may name
         *     another item; nothing changed.
         *     Non-file sessions answer `409 wrong_source`; a session that is not
         *     active answers `409 session_not_active`.
         *     `409 library_unavailable`: the file could not be checked in time, or
         *     its library cannot be read now (2.3.0, D-282); nothing changed.
         */
        post: operations["playQueueItem"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/playback/sessions/{sessionId}/repeat": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                sessionId: components["parameters"]["SessionId"];
            };
            cookie?: never;
        };
        get?: never;
        /**
         * Set the repeat mode of a file session
         * @description Non-file sessions answer `409 wrong_source`. Setting the mode the
         *     session already has changes nothing and keeps the incarnation
         *     (FR-AUDIO-017). The mode never moves queue items.
         */
        put: operations["setRepeatMode"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/playback/sessions/{sessionId}/sleep": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                sessionId: components["parameters"]["SessionId"];
            };
            cookie?: never;
        };
        get?: never;
        /**
         * End a playback by itself after some time
         * @description The playback of any source gets quieter in the last 20 seconds and is
         *     then stopped, as `stopPlayback` does. A new time replaces the one
         *     before; null takes it away. The levels shown stay, and so does the
         *     incarnation. The timer is not kept over a restart of the server.
         */
        put: operations["setSleepTimer"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/playback/sessions/{sessionId}/queue": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                sessionId: components["parameters"]["SessionId"];
            };
            cookie?: never;
        };
        /** Read a file session's ordered queue */
        get: operations["getQueue"];
        put?: never;
        /**
         * Append, reorder, shuffle or remove pending queue items
         * @description One edit per request, bound to the session incarnation and the queue
         *     revision (`409 stale_incarnation`, `409 stale_queue_revision`,
         *     IR-AUDIO-003). Only pending items (after the current one) can be
         *     moved or removed; the current item never changes (FR-AUDIO-014).
         *     Appended items come from enabled, available libraries the caller has
         *     effective Use on, for an administrator published ones only
         *     (`409 library_unavailable`, as for a start): one file, or the supported files of one folder and
         *     of all its subfolders, chosen and ordered as for a start (1.21.0,
         *     D-251, see `StartPlaybackRequest`), or in a random order with
         *     `shuffle: true`. They go to the end and never change the shuffle state.
         *     The `shuffle` edit switches shuffle on or off (see the schema). A move
         *     with shuffle off also moves the item in the original order.
         */
        post: operations["editQueue"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/playback/sessions/{sessionId}/covers/{coverId}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                sessionId: components["parameters"]["SessionId"];
                coverId: components["schemas"]["Id"];
            };
            cookie?: never;
        };
        /**
         * Read the cover of the song a phone plays
         * @description Serves the picture named by `bluetoothTrack.coverId` (1.18.0, D-243,
         *     FR-AUDIO-023, ADR 0125) or `spotifyTrack.coverId` (2.4.0, D-279,
         *     FR-AUDIO-004), as the phone or Spotify sent it: JPEG or PNG by its
         *     first bytes, at most 512 KiB. Every picture has its own `coverId`,
         *     so its URL never shows another one. The interface requests only IDs
         *     it was given. The response carries `X-Content-Type-Options: nosniff`,
         *     an `ETag` and `Cache-Control: private, max-age=300`; a matching
         *     `If-None-Match` answers `304`. A cover that is no longer the current
         *     one, a session that ended and a session the caller cannot see answer
         *     `404 not_found`.
         */
        get: operations["getSessionCover"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/playback/sessions/{sessionId}/bluetooth-pairing/{attemptId}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                sessionId: components["parameters"]["SessionId"];
                attemptId: components["schemas"]["Id"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Confirm or reject a Bluetooth pairing comparison
         * @description Only the session's starter may answer, during the initial source
         *     wait (FR-AUDIO-002, ADR 0077, D-194). The answer is bound to the
         *     attempt and the session incarnation. The server relays it to the
         *     session's capture node: a refusal answers `502 node_refused` and a
         *     timeout `504 node_timeout`, and the attempt stays open until it
         *     expires so the starter can answer again (D-160).
         *
         *     An attempt lasts at most 30 seconds from the node's detection, and
         *     a newer request from the phone replaces it. An answer to an attempt
         *     that is over (expired, replaced or already answered) is
         *     `409 pairing_attempt_expired`: the phone has to ask again. An
         *     attempt the server never knew is `404 not_found`.
         *
         *     Accepting confirms only the starter's side: the attempt's `status`
         *     becomes `accepted` until the phone's user confirms too, and the
         *     session's source becomes `connected` when the phone's audio
         *     arrives. A decline, or a phone that declines or gives up, makes the
         *     `status` `failed` until the attempt's `expiresAt` or a newer attempt.
         *     Every member and the session's live view follow through the usual
         *     session events.
         */
        post: operations["answerBluetoothPairing"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/monitoring": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Read how the server, database, playback and speakers are doing
         * @description The current state as the server itself knows it, and the course of a few values over the chosen range (2.5.0,
         *     ADR 0183). The course comes from an optional store beside the server; without one, or while it does not answer,
         *     `history` is false and `series` is empty, and the current state is complete all the same. The answer names no
         *     user or song, and speakers only by their ID.
         */
        get: operations["getMonitoring"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/logs": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Read the logs of all parts and speakers in one list
         * @description The newest lines that fit, newest first, from the optional log store beside the server (2.5.0, ADR 0187). Without
         *     one, or while it does not answer, `available` is false and `items` is empty. Text is plain text to be rendered as
         *     text; values shaped like a secret are replaced.
         */
        get: operations["getLogs"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/logs/counts": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Count the warnings and errors in the logs over time
         * @description How many warnings and errors there were in each step of the range, for each part and speaker that had one (2.5.0,
         *     ADR 0187). Without the log store, or while it does not answer, `available` is false and `items` is empty.
         */
        get: operations["getLogCounts"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/music": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Read the start page of the music
         * @description What the index of the songs holds, for the libraries the caller can play from now:
         *     the counts, how far the index is, and the newest and last heard albums. The files stay the
         *     truth; the index follows them in the background.
         */
        get: operations["getMusicOverview"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/music/albums": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List albums
         * @description Albums by name, one per library. `artist` is an artist ID, `genre` a name.
         */
        get: operations["listMusicAlbums"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/music/artists": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List artists
         * @description Artists by name.
         */
        get: operations["listMusicArtists"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/music/genres": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List genres and decades
         * @description Genres by the number of their songs, and the decades of the songs with a year.
         */
        get: operations["listMusicGenres"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/music/listening": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Get what the caller listened to
         * @description The caller's own songs heard in a time, counted by day or month, by the hour of the day, and by song, album and
         *     artist. A song counts with its whole length once it was heard, so times are close, not exact.
         */
        get: operations["getMusicListening"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/music/lyrics": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Get the words of a song
         * @description The words from the file of the same name that ends in `.lrc`, else from the tags of the song.
         *     For a song without either, the server asks LRCLIB when an administrator switched that on (`onlineLyrics`, ADR 0188).
         *     A song without words, or whose words could not be asked for, answers no lines.
         */
        get: operations["getMusicLyrics"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/music/song": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Get one song of the index
         * @description What the lists say about it, for a place that knows only the file, such as the playing song, and where the file is. A file that the index does
         *     not have yet is not found.
         */
        get: operations["getMusicSong"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/music/songs": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List the songs of a selection
         * @description The same songs in the same order that a playback of this selection plays.
         */
        get: operations["listMusicSongs"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/music/search": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Search songs, albums, artists and playlists
         * @description The best few of each kind for what was typed so far. When nothing holds the words, the closest words the music knows
         *     are searched instead, and `searched` says which.
         */
        get: operations["searchMusic"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/music/favourites": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        /**
         * Mark songs as favourites or take the mark away
         * @description Favourites belong to the caller. Songs the index does not hold are left out.
         */
        put: operations["setMusicFavourites"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/music/tags": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        /**
         * Correct what the lists show for songs
         * @description Stored in motif; the files stay as they are. A member that is left out stays as it is, an empty
         *     text or a 0 goes back to what the file says, and `reset` does so for all of them. For songs of
         *     libraries the caller manages; the others are left out, and
         *     404 says that none is left.
         */
        put: operations["setMusicTags"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/music/tags/each": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        /**
         * Correct several songs, each in its own way
         * @description Like `setMusicTags`, with one change for each group of songs; the last one wins for a song that is named twice.
         *     It takes over what `getMusicTidy` proposes.
         */
        put: operations["setMusicTagsEach"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/music/tags/undo": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Take the last correction back
         * @description The last `setMusicTags`, `setMusicTagsEach` or `renameMusic` of the caller within the last hour, for the libraries the caller manages.
         *     The songs and automatic playlists are as before it. 404 says that there is nothing to take back.
         */
        post: operations["undoMusicTags"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/music/names": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        /**
         * Give an artist or a genre another name in all songs
         * @description Stored like `setMusicTags`, for every song of the libraries the caller manages; guests of a song
         *     ("A feat. B") stay. A name that is there already takes the songs in, which puts together what `getMusicTidy`
         *     finds in several spellings. 404 says that no song has one of the names.
         */
        put: operations["renameMusic"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/music/missing": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        post?: never;
        /**
         * Forget the songs whose files are away
         * @description For the libraries the caller manages. The songs `getMusicTidy` lists as missing leave the index with their favourites,
         *     playlist entries, plays and corrections; without this they wait 90 days for their files. A file that comes back later is a new song.
         */
        delete: operations["forgetMissingMusic"];
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/music/copies": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        /**
         * Keep one of several copies of a song in the lists
         * @description For the libraries the caller manages; groups of other libraries are left out. The files stay. The copies leave every list, and their
         *     favourites, playlist entries and plays become those of the kept song. When the kept song can no longer be played, its copies are back.
         */
        put: operations["hideMusicCopies"];
        post?: never;
        /**
         * Bring hidden copies back into the lists
         * @description For the libraries the caller manages. Favourites, playlist entries and plays stay with the song that was kept.
         */
        delete: operations["showMusicCopies"];
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/music/playlists": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List the caller's playlists and the shared ones
         * @description The caller's own playlists first, each group by name.
         */
        get: operations["listPlaylists"];
        put?: never;
        /**
         * Create a playlist
         * @description With `selection` it starts with these songs, at most 5000. With `rules` it fills itself: its songs are found anew each time it is read.
         */
        post: operations["createPlaylist"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/music/playlists/preview": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * See which songs rules find
         * @description The first songs a playlist with these rules has for the caller now, with the number and length of all of them. Nothing is stored.
         */
        post: operations["previewPlaylistRules"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/music/playlists/{playlistId}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                playlistId: components["parameters"]["PlaylistId"];
            };
            cookie?: never;
        };
        get?: never;
        /**
         * Rename or share a playlist
         * @description Only the owner's own playlist, else `404 not_found`. `rules` changes the rules of a playlist that has some; for another one it answers `400 validation_failed`.
         */
        put: operations["updatePlaylist"];
        post?: never;
        /**
         * Delete a playlist
         * @description Only the owner's own playlist, else `404 not_found`. No song is deleted.
         */
        delete: operations["deletePlaylist"];
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/music/playlists/file": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Make a playlist from a playlist file
         * @description Reads the lines of an `.m3u` or `.m3u8` file and finds their songs in the libraries of the caller: by file name and folders, whatever the
         *     file type and the place of the music on the other device, else by the artist and title of the `#EXTINF` line. Songs that are not found are
         *     named. When none is found, no playlist is made.
         */
        post: operations["importPlaylist"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/music/playlists/{playlistId}/file": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                playlistId: components["parameters"]["PlaylistId"];
            };
            cookie?: never;
        };
        /**
         * Read a playlist as a playlist file
         * @description The songs as the text of an `.m3u8` file, with their paths from the folder of the library. In that folder, other players find the songs by it.
         */
        get: operations["exportPlaylist"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/music/playlists/{playlistId}/songs": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                playlistId: components["parameters"]["PlaylistId"];
            };
            cookie?: never;
        };
        get?: never;
        /**
         * Put a playlist in another order or take songs out
         * @description `order` names the places of the songs that stay, in their new order. A list that no longer fits answers `400 validation_failed`.
         */
        put: operations["setPlaylistOrder"];
        /**
         * Add songs to a playlist
         * @description At its end; at most 5000 songs in all, the others are left out. A playlist with rules takes none: `400 validation_failed`.
         */
        post: operations["addPlaylistSongs"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/music/letters": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Read where each letter begins in a list
         * @description Of `listMusicAlbums`, `listMusicArtists` or the view `allSongs` of `listMusicSongs` in the order `sort`, to jump
         *     to a letter in a long list.
         */
        get: operations["getMusicLetters"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/music/tidy": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Read what could be tidied in the libraries
         * @description Songs without title, artist or album, albums without a cover or with songs missing between those that are there, songs that seem to be there twice and files that cannot be played, of the libraries the caller manages.
         */
        get: operations["getMusicTidy"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/music/settings": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** Read the settings for the music of the whole house */
        get: operations["getMusicSettings"];
        /**
         * Change the settings for the music of the whole house
         * @description What is left out stays as it is.
         */
        put: operations["setMusicSettings"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/music/rescan": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Read all libraries again now
         * @description For the libraries the caller manages; it runs in the background.
         */
        post: operations["rescanMusic"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/libraries": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List audio libraries
         * @description Administrators see every configured library with its administrative
         *     fields. Other eligible users see the libraries they have effective
         *     Use on, without `rootPath` or mount details (FR-AUDIO-013):
         *     published, enabled, available libraries, and the libraries they
         *     hold a grant on, whatever their publication or availability.
         *     Every library carries the caller's `rights`. Users with neither a
         *     Use grant on a playback target nor a library grant get
         *     `403 forbidden`.
         *
         *     `availability` is the result of the server's last check. The server
         *     checks when a library is created or updated, on every browse and
         *     every file start, and in a background job. There is no operation to
         *     ask for a check. When the result changes, the server emits a
         *     `resource_changed` event for the `library` to administrators and,
         *     for a published library, to the users who can use it (D-207).
         *
         *     `newestCovers` (1.22.0, D-252, ADR 0141; for every caller since
         *     1.23.0, D-256, ADR 0146) comes from the server's last look at the
         *     library's folders. The answer never waits for that look: a request
         *     starts a new one in the background for the libraries it lists when
         *     the last is too old, and a changed result emits a `resource_changed`
         *     event for the `library` to those who see the library.
         */
        get: operations["listLibraries"];
        put?: never;
        /**
         * Configure a library from a server folder or a mounted NAS share
         * @description New libraries are unpublished (D-075). The server never mounts
         *     shares; a `nas_mount` library names the mount source the server
         *     expects at `rootPath` (FR-AUDIO-015). A `server_folder` library may
         *     omit `rootPath`; the server then creates the library's folder on
         *     its own storage and answers `serverCreated: true` (ADR 0063). A
         *     `rootPath` inside that storage answers `400 validation_failed`.
         *     Errors include `409 name_taken`.
         *     Field problems (`400 validation_failed`, D-207): `/name`
         *     `required` (no body), `too_short`, `too_long`; `/kind`
         *     `unknown_value`; `/rootPath` `required`, `invalid_format`,
         *     `too_long`, `credentials_not_allowed`, `inside_data_root`,
         *     `unavailable`; `/expectedMountSource` `required`, `too_long`,
         *     `credentials_not_allowed`.
         */
        post: operations["createLibrary"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/libraries/{libraryId}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                libraryId: components["parameters"]["LibraryId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        post?: never;
        /**
         * Remove a library configuration
         * @description Refused with `409 library_in_use` while queued; `details.sessionIds`
         *     names every blocking session (1.8.0, D-207). A library with a
         *     typed root keeps its files (FR-AUDIO-015). A server-created
         *     library is deleted together with its folder and files and needs
         *     `deleteFiles=true`; without it the answer is
         *     `400 validation_failed` and nothing changes (FR-AUDIO-019). Its
         *     grants and saved orders go with it (DR-PERM-002, DR-AUDIO-004).
         */
        delete: operations["deleteLibrary"];
        options?: never;
        head?: never;
        /**
         * Rename, re-point, enable/disable or unpublish a library
         * @description A rename keeps the library's identity (FR-AUDIO-012). Changing
         *     `rootPath`, `expectedMountSource` or `enabled`, or unpublishing
         *     (`published: false`), is refused with `409 library_in_use` while a
         *     queue references the library (1.11.1, D-229). Publishing uses
         *     `publishLibrary`; `published: false` unpublishes.
         *     A server-created library cannot change `rootPath`
         *     (`400 validation_failed`). `409 library_in_use` names every
         *     blocking session in `details.sessionIds` (1.8.0, D-207).
         *     Field problems (`400 validation_failed`, D-207): `/name`
         *     `required` (nothing to change), `too_short`, `too_long`;
         *     `/published` `unknown_value`; `/rootPath` `invalid_format`,
         *     `too_long`, `credentials_not_allowed`, `inside_data_root`,
         *     `unavailable` and, on a server-created library, `not_changeable`;
         *     `/expectedMountSource` `required`, `too_long`,
         *     `credentials_not_allowed`.
         */
        patch: operations["updateLibrary"];
        trace?: never;
    };
    "/libraries/{libraryId}/publish": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                libraryId: components["parameters"]["LibraryId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Publish a library to its shared audience
         * @description The interface must state the audience first: every signed-in user
         *     with at least one current Use grant on any playback target
         *     (FR-AUDIO-012, D-075). The request confirms that statement.
         */
        post: operations["publishLibrary"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/libraries/{libraryId}/items": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                libraryId: components["parameters"]["LibraryId"];
            };
            cookie?: never;
        };
        /**
         * List the entries of one folder in a library
         * @description Lists the direct entries of the library root or of the folder given
         *     by `folderId`, never recursively. Access is confined to the
         *     configured root, including symlink resolution; item IDs are opaque
         *     and never reveal host paths (FR-AUDIO-013). A caller without
         *     effective Use on the library is answered `404 not_found`; the
         *     answer does not say whether the library or the folder is missing
         *     (D-207).
         *     An absent or wrong mount answers `409 library_unavailable`
         *     (FR-AUDIO-015). Administrators and grant holders may browse
         *     unpublished libraries. A folder image (`cover`, `folder` or
         *     `front`, JPEG or PNG) is not listed as an entry; it is named by
         *     `coverItemId` (FR-AUDIO-021).
         */
        get: operations["browseLibrary"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/libraries/{libraryId}/items/{itemId}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                libraryId: components["parameters"]["LibraryId"];
                itemId: components["parameters"]["LibraryItemId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        post?: never;
        /**
         * Remove one file or one empty folder from a library
         * @description Removes the file, the folder image or the empty folder named by
         *     `itemId` (FR-AUDIO-019). Codes: `400 validation_failed` (field
         *     `itemId`) for a folder that still has entries, `409 library_in_use`
         *     while a queue references the file, `409 library_read_only` for a NAS
         *     library or a root that is not writable, `409 library_unavailable`.
         *     A saved order that names the item ignores it from then on. Emits a
         *     `library` change event.
         */
        delete: operations["deleteLibraryItem"];
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/libraries/{libraryId}/files": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                libraryId: components["parameters"]["LibraryId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Upload one file into a library folder
         * @description Stores one file in the library root or in the folder given by
         *     `folderId` (FR-AUDIO-018, ADR 0063). The body is the raw file as
         *     `application/octet-stream` with a required `Content-Length`; this
         *     operation is the stated exception to the JSON and 1 MiB request
         *     rules. A missing `Content-Length` or another content type answers
         *     `400 invalid_request` or `400 invalid_content_type`.
         *
         *     The server accepts audio in the supported profile (FR-AUDIO-011)
         *     and a JPEG or PNG image, which becomes a folder image (FR-AUDIO-021).
         *     It judges the content, not the extension of `name`. Anything else
         *     answers `400 item_unsupported`. A refused or interrupted upload
         *     leaves nothing behind, and an existing entry is never overwritten.
         *
         *     Codes: `400 validation_failed` (field `name`: more than one path
         *     segment, a control character, a leading dot, over 255 bytes, or a
         *     relative path over 960 bytes), `409 name_taken`, `409 library_read_only`,
         *     `409 library_unavailable`, `413 body_too_large` (over the configured
         *     maximum upload size), `507 storage_full`. `429 rate_limited` is also
         *     answered while the configured number of concurrent uploads is in
         *     progress. Emits a `library` change event.
         */
        post: operations["uploadLibraryFile"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/libraries/{libraryId}/folders": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                libraryId: components["parameters"]["LibraryId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Create a folder in a library
         * @description Creates one folder in the library root or in `parentFolderId`
         *     (FR-AUDIO-019). The name follows the rules of `uploadLibraryFile`.
         *     Codes: `400 validation_failed`, `409 name_taken`,
         *     `409 library_read_only`, `409 library_unavailable`. Emits a
         *     `library` change event.
         */
        post: operations["createLibraryFolder"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/libraries/{libraryId}/order": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                libraryId: components["parameters"]["LibraryId"];
            };
            cookie?: never;
        };
        get?: never;
        /**
         * Save or reset the manual order of one folder
         * @description Replaces the saved order of the library root or of `folderId` with
         *     `itemIds`; an empty list resets the folder to filename order
         *     (FR-AUDIO-020, DR-AUDIO-004). The order is the server's own data, so
         *     this works for every library kind, read-only and NAS libraries
         *     included. The list may name a part of the folder's entries; the
         *     others follow in filename order. An ID that is not an entry of that
         *     folder, or one named twice, answers `400 validation_failed`.
         *     `409 library_unavailable` when the folder cannot be read. Emits a
         *     `library` change event.
         */
        put: operations["setLibraryFolderOrder"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/libraries/{libraryId}/covers/{itemId}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                libraryId: components["parameters"]["LibraryId"];
                itemId: components["parameters"]["LibraryItemId"];
            };
            cookie?: never;
        };
        /**
         * Read the cover image an item ID stands for
         * @description Serves the image named by a `coverItemId` (FR-AUDIO-021, ADR 0064):
         *     a folder image file, or the picture embedded in an audio file
         *     (FLAC, MP3, M4A). The interface requests only IDs it was given as
         *     `coverItemId` or in `newestCovers`. The image is JPEG or PNG by its content and at most
         *     10 MiB. Without `size` it is the stored picture, unchanged. With
         *     `size=small` (1.20.0, D-247) it is the same picture in the same
         *     format, scaled down so that its shorter side is 512 pixels and
         *     never enlarged; where the server cannot make a smaller one, or it
         *     would save nothing, the answer is the stored picture. Each size has
         *     its own `ETag`. The response carries
         *     `X-Content-Type-Options: nosniff`, an `ETag` and
         *     `Cache-Control: private, max-age=300`; a matching `If-None-Match`
         *     answers `304`. An unknown `size` answers `400 invalid_request`. An item without a servable picture, and a library
         *     the caller cannot use, answer `404 not_found`.
         */
        get: operations["getLibraryCover"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/events": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Server-Sent Events stream of change notifications
         * @description One stream per browser tab (ADR 0012). Each event has an `id`
         *     (monotonically increasing), an `event` name and a JSON `data` line
         *     with the `ChangeEvent` shape. A keep-alive comment is sent every 15
         *     seconds. With `Last-Event-ID`, missed events from a short in-memory
         *     window are replayed; after a gap or a server restart the server
         *     sends `resync` and the interface reloads its views. The stream closes
         *     when the session ends or is revoked, after sending `signed_out`.
         *     At most 10 streams may be open at once per sign-in session by
         *     default (configurable); one more answers `429 too_many_streams`.
         *     Open streams count against the per-session limits of NFR-SEC-001.
         *     Events are filtered by the user's current rights and never carry
         *     data the user could not read through REST. The web interface must
         *     reflect state changes within 5 seconds (FR-PLAY-010).
         *     A new stream while the database is unavailable answers
         *     `503 database_unavailable`.
         */
        get: operations["streamEvents"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/health/ready": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Report whether the server can serve requests
         * @description Unauthenticated (FR-OPS-008). Reveals no configuration, version numbers or addresses.
         */
        get: operations["getReadiness"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
}
export type webhooks = Record<string, never>;
export interface components {
    schemas: {
        /** @description Compared case-insensitively; stored with its capitalization (FR-AUTH-002, DR-AUTH-001). */
        Username: string;
        /** @description At least eight characters, no space U+0020 (FR-AUTH-010). The upper bound limits hashing cost. */
        NewPassword: string;
        Password: string;
        /** @description At least 64 bits of entropy (FR-AUTH-012). Format, for example grouped base32, is fixed by the implementation and shown once. */
        ResetCode: string;
        /** @description The secret token from a signup or recovery link. The web interface removes it from the address bar after reading it (FR-APP-010). */
        LinkToken: string;
        /** @description Key from the built-in avatar set listed by `listAvatars` (D-105, D-108). No uploads. */
        Avatar: string | null;
        LoginRequest: {
            username: string;
            password: components["schemas"]["Password"];
        };
        DeviceTokenRequest: {
            username: string;
            password: components["schemas"]["Password"];
            /** @description What the user sees in their profile, such as "Home Assistant". Trimmed; a blank one is `400 validation_failed`. */
            name: string;
        };
        IssuedDeviceToken: {
            id: components["schemas"]["Id"];
            /** @description The credential. The server keeps only a keyed hash of it (ADR 0010). */
            readonly token: string;
        };
        SignupRequest: {
            token: components["schemas"]["LinkToken"];
            username: components["schemas"]["Username"];
            password: components["schemas"]["NewPassword"];
        };
        ResetCodeRecoveryRequest: {
            username: string;
            resetCode: string;
            newPassword: components["schemas"]["NewPassword"];
        };
        LinkRecoveryRequest: {
            token: components["schemas"]["LinkToken"];
            newPassword: components["schemas"]["NewPassword"];
        };
        PasswordChangeRequest: {
            currentPassword: components["schemas"]["Password"];
            newPassword: components["schemas"]["NewPassword"];
        };
        PasswordConfirmation: {
            currentPassword: components["schemas"]["Password"];
        };
        ResetCodeOnly: {
            resetCode: components["schemas"]["ResetCode"];
        };
        AccountWithResetCode: {
            user: components["schemas"]["User"];
            resetCode: components["schemas"]["ResetCode"];
        };
        User: {
            id: components["schemas"]["Id"];
            username: components["schemas"]["Username"];
            avatar: components["schemas"]["Avatar"];
            isAdmin: boolean;
            createdAt: components["schemas"]["Timestamp"];
            /** @description Present only for administrator callers (FR-AUTH-008). */
            userGroups?: components["schemas"]["UserGroupRef"][];
        };
        Me: components["schemas"]["User"] & {
            /** @description Number of the caller's live sessions (NFR-AUTH-004). */
            sessionCount: number;
        };
        /** @description One of the caller's sign-in sessions (FR-AUTH-016). Carries no credential. */
        AuthSession: {
            id: components["schemas"]["Id"];
            /** @description Derived from the User-Agent header at sign-in. Render as text. */
            deviceLabel: string | null;
            createdAt: components["schemas"]["Timestamp"];
            /** @description Last successful refresh, or sign-in time if never refreshed. */
            lastRefreshedAt: components["schemas"]["Timestamp"];
            current: boolean;
        };
        /** @description A program signed in with a token of its own (2.1.0, D-272, FR-AUTH-017). Carries no credential. */
        DeviceToken: {
            id: components["schemas"]["Id"];
            /** @description The name the program gave itself. Render as text. */
            name: string;
            createdAt: components["schemas"]["Timestamp"];
            /** @description Exact to about an hour; the creation time if never used. */
            lastUsedAt: components["schemas"]["Timestamp"];
        };
        /** @description A phone the caller paired with one speaker (1.24.0, D-253, FR-AUDIO-024). Carries no Bluetooth address. */
        RememberedPhone: {
            id: components["schemas"]["Id"];
            /** @description The name the phone gives itself; null when it gave none. Render as text. */
            name: string | null;
            /** @description Null while the caller may not see the speaker. */
            speaker: components["schemas"]["SpeakerRef"] | null;
            pairedAt: components["schemas"]["Timestamp"];
            /** @description The latest playback this phone connected to on that speaker. */
            lastUsedAt: components["schemas"]["Timestamp"];
        };
        MeUpdate: {
            avatar?: components["schemas"]["Avatar"];
        };
        InvitationCreate: {
            /** @description Trimmed; at least one character that is not white space (2.0.0, D-271). */
            note?: string;
        };
        Invitation: {
            id: components["schemas"]["Id"];
            /** @description What the administrator wrote to tell the invitations apart, such as "for Mum" (2.0.0, D-271). Only administrators see it; the invited person does not. Absent when there is none. */
            note?: string;
            /** @description Issuing administrator; null if that account was deleted. */
            createdBy?: components["schemas"]["UserRef"] | null;
            createdAt: components["schemas"]["Timestamp"];
            expiresAt: components["schemas"]["Timestamp"];
            /** @enum {string} */
            state: "valid" | "expired" | "revoked" | "redeemed";
            redeemedBy?: components["schemas"]["UserRef"] | null;
        };
        IssuedLink: {
            /**
             * Format: uri
             * @description The full single-use link with its secret token, at the address the request came from (its `Origin`). Returned only once, in this response.
             */
            link: string;
            expiresAt: components["schemas"]["Timestamp"];
        };
        UserRef: {
            id: components["schemas"]["Id"];
            username: components["schemas"]["Username"];
        };
        UserGroupRef: {
            id: components["schemas"]["Id"];
            name: components["schemas"]["Name"];
        };
        UserGroup: {
            id: components["schemas"]["Id"];
            name: components["schemas"]["Name"];
            isDefault: boolean;
            memberCount: number;
        };
        UserGroupDetail: components["schemas"]["UserGroup"] & {
            members: components["schemas"]["UserRef"][];
            grants: components["schemas"]["GrantsByKind"];
        };
        UserGroupCreate: {
            name: components["schemas"]["Name"];
        };
        /** @description Use on the item; `manage` adds Manage (D-014). */
        Grant: {
            itemId: components["schemas"]["Id"];
            manage: boolean;
        };
        GrantSet: {
            /** @description Item IDs must be unique. */
            grants: components["schemas"]["Grant"][];
        };
        GrantsByKind: {
            speakers: components["schemas"]["Grant"][];
            rooms: components["schemas"]["Grant"][];
            speakerGroups: components["schemas"]["Grant"][];
            libraries: components["schemas"]["Grant"][];
        };
        EffectiveRight: {
            itemId: components["schemas"]["Id"];
            name: components["schemas"]["Name"];
            use: boolean;
            manage: boolean;
            /** @description Where the rights come from (FR-PERM-003, FR-PERM-007). */
            via: {
                /** @enum {string} */
                source: "administrator" | "direct" | "userGroup" | "room" | "speakerGroup";
                /** @description Whether this source gives Use (1.8.0, D-206). */
                use: boolean;
                /** @description Whether this source gives Manage (1.8.0, D-206). */
                manage: boolean;
                /** @description The user group, room or speaker group the right comes from. */
                id?: components["schemas"]["Id"];
            }[];
        };
        UserRights: {
            userId: components["schemas"]["Id"];
            isAdmin: boolean;
            direct: components["schemas"]["GrantsByKind"];
            effective: {
                speakers: components["schemas"]["EffectiveRight"][];
                rooms: components["schemas"]["EffectiveRight"][];
                speakerGroups: components["schemas"]["EffectiveRight"][];
                /**
                 * @description Rights held through library grants, with `via` sources `administrator`,
                 *     `direct` and `userGroup`. Use that comes only from publication is not
                 *     listed (FR-PERM-010).
                 */
                libraries: components["schemas"]["EffectiveRight"][];
            };
        };
        /** @description The caller's effective rights on this item (FR-APP-003). */
        CallerRights: {
            use: boolean;
            manage: boolean;
        };
        SpeakerRef: {
            id: components["schemas"]["Id"];
            name: components["schemas"]["Name"];
            online: boolean;
        };
        /**
         * @description A symbol from the fixed set for rooms, speaker groups and (2.0.0, D-269) libraries (1.14.0, D-236, ADR 0118). The value names the drawn
         *     object; the web interface owns the drawing.
         * @enum {string}
         */
        EntitySymbol: "house" | "sofa" | "bed" | "cooking_pot" | "dining" | "bath" | "desk" | "plant" | "sun" | "stairs_down" | "stairs_up" | "car" | "tools" | "dumbbell" | "book" | "tv" | "gamepad" | "toy_brick" | "washing_machine" | "door" | "flame" | "waves" | "coffee" | "music";
        RoomRef: {
            id: components["schemas"]["Id"];
            name: components["schemas"]["Name"];
        };
        /** @description One representation for list items, reads and update responses (IR-SPKR-001). */
        Speaker: {
            id: components["schemas"]["Id"];
            name: components["schemas"]["Name"];
            description: components["schemas"]["Description"];
            roomAssignment: components["schemas"]["RoomAssignment"];
            /** @description Online state under NFR-DISC-001. False means Offline. */
            online: boolean;
            /** @description Administrators only (FR-SPKR-001, FR-DISC-005). */
            lastHeartbeatAt?: components["schemas"]["Timestamp"] | null;
            /**
             * @description Administrators only (FR-DISC-003, D-210, D-227). The latest refused claim of this adopted speaker's
             *     identity: a call made with the speaker's node key but with a wrong credential or none, from any address,
             *     or a repeated credential request after the credential was used. Present while the claim is younger than
             *     7 days; absent or `null` otherwise and for every other caller. A newer claim replaces the older one; the
             *     server records at most one claim per speaker per minute. The speaker's state is unchanged. Added in 1.10.0.
             */
            identityConflict?: components["schemas"]["IdentityConflict"] | null;
            savedVolume: components["schemas"]["Percent"];
            /** @description The selected output, if any (FR-PLAY-008). */
            outputId?: components["schemas"]["OutputId"] | null;
            playback: components["schemas"]["PlaybackSummary"];
            rights: components["schemas"]["CallerRights"];
        };
        /** @description A refused identity claim on an adopted speaker (FR-DISC-003). Added in 1.10.0. */
        IdentityConflict: {
            at: components["schemas"]["Timestamp"];
            /** @description Source address of the claim, taken from the transport connection (NFR-DISC-004). */
            address: string;
        };
        /**
         * @description The speaker's room as the caller may see it (FR-SPKR-001).
         *     `assigned`: the room is visible to the caller. `none`: the speaker
         *     has no room; the interface shows "No room". `hidden`: the speaker is
         *     in a room the caller cannot see; the interface shows neither a room
         *     name nor "No room".
         */
        RoomAssignment: {
            /** @constant */
            state: "assigned";
            room: components["schemas"]["RoomRef"];
        } | {
            /** @constant */
            state: "none";
        } | {
            /** @constant */
            state: "hidden";
        };
        SpeakerUpdate: {
            name?: components["schemas"]["Name"];
            description?: components["schemas"]["Description"];
            /** @description `null` clears the assignment. */
            roomId?: components["schemas"]["Id"] | null;
            savedVolume?: components["schemas"]["Percent"];
        };
        PendingSpeaker: {
            id: components["schemas"]["Id"];
            placeholderName: string;
            /** @description The node identity taken from its TLS key, which node setup also shows (ADR 0015, FR-DISC-003). Added in 1.1.0. */
            nodeIdentity: components["schemas"]["KeyFingerprint"];
            /** @description Address taken from the transport connection (NFR-DISC-004). Shown to help the administrator identify the node. */
            address: string;
            firstSeenAt: components["schemas"]["Timestamp"];
            /** @description Null when node setup has not shown a code yet or the code expired. */
            pairingCodeExpiresAt: components["schemas"]["Timestamp"] | null;
        };
        AdoptRequest: {
            /** @description The code shown by the node; compared without regard to letter case and hyphens. */
            pairingCode: string;
            name: components["schemas"]["Name"];
            roomId?: components["schemas"]["Id"] | null;
        };
        /** @description Output identifier as reported by the node. */
        OutputId: string;
        SpeakerOutputs: {
            outputs: {
                id: components["schemas"]["OutputId"];
                label: string;
            }[];
            selectedOutputId: components["schemas"]["OutputId"] | null;
        };
        /** @description Result of `testSpeakerMediaPath` (NFR-AUDIO-002). */
        MediaPathTest: {
            /** @description When the test ended. */
            testedAt: components["schemas"]["Timestamp"];
            /**
             * @description The server's authenticated connection to the node (ADR 0015).
             *     - `authentication_failed`: the node answered with another key, refused the server's key or holds no credential.
             *     - `invalid_answer`: the node answered something the Node API does not allow.
             * @enum {string}
             */
            controlChannel: "reachable" | "unreachable" | "timeout" | "authentication_failed" | "invalid_answer";
            /**
             * @description The node's connection to the media server's port. `not_tested`
             *     also when the node's software does not know the test.
             * @enum {string}
             */
            mediaPort: "reachable" | "unreachable" | "timeout" | "not_tested";
            /**
             * @description - `connected`: the media server saw the node's media client, and the client received the stream header.
             *     - `not_connected`: one of the two is missing.
             *     - `unknown`: the media server did not answer the server.
             * @enum {string}
             */
            mediaClient: "connected" | "not_connected" | "not_tested" | "unknown";
            /**
             * @description Whether the media server and the node's media client are the same release (CON-AUDIO-001).
             * @enum {string}
             */
            engineVersions: "match" | "mismatch" | "unknown";
            serverEngineVersion: string | null;
            nodeEngineVersion: string | null;
        };
        /**
         * @description A point on a room plan. The origin `(0, 0)` is the plan's bottom-left
         *     corner; `x` runs to the right and `y` upwards (D-206).
         */
        PlanPosition: {
            x: number;
            y: number;
        };
        SpeakerLogLines: {
            speakerId: components["schemas"]["Id"];
            lines: {
                receivedAt: components["schemas"]["Timestamp"];
                /** @enum {string} */
                level: "debug" | "info" | "warning" | "error";
                text: string;
            }[];
        };
        /** @description One representation for list items, reads, creation and update responses (IR-ROOM-001, D-031). */
        Room: {
            id: components["schemas"]["Id"];
            name: components["schemas"]["Name"];
            description: components["schemas"]["Description"];
            /** @description The chosen symbol; `null` while none is chosen, absent means the same. Meanwhile the web interface suggests one from the name (1.14.0, D-236). */
            symbol?: components["schemas"]["EntitySymbol"] | null;
            /** @description The floor it stands on; `null` for none, absent means the same (2.8.0, D-288). */
            floorId?: components["schemas"]["Id"] | null;
            /** @description Where an administrator put it on its floor; `null` while nobody did, absent means the same (2.8.0, D-288). */
            place?: components["schemas"]["RoomPlace"] | null;
            /** @description Current member speakers with online state (FR-ROOM-004). Use on the room grants Use on its members (FR-PERM-007). */
            members: components["schemas"]["SpeakerRef"][];
            hasPlan: boolean;
            playback: components["schemas"]["PlaybackSummary"];
            rights: components["schemas"]["CallerRights"];
        };
        RoomCreate: {
            name: components["schemas"]["Name"];
            description?: components["schemas"]["Description"];
            /** @description Omitted or `null`: none chosen (1.14.0, D-236). */
            symbol?: components["schemas"]["EntitySymbol"] | null;
            /** @description Omitted or `null`: none. An unknown floor answers `400 validation_failed` (2.8.0, D-288). */
            floorId?: components["schemas"]["Id"] | null;
        };
        RoomUpdate: {
            name?: components["schemas"]["Name"];
            description?: components["schemas"]["Description"];
            /** @description `null` clears the choice (1.14.0, D-236). */
            symbol?: components["schemas"]["EntitySymbol"] | null;
            /** @description `null` takes it off its floor. An unknown floor answers `400 validation_failed` (2.8.0, D-288). */
            floorId?: components["schemas"]["Id"] | null;
        };
        /**
         * @description The middle of the room in centimetres from the axis that all floors share, seen from the front of the house:
         *     `x` runs to the right and `z` to the front. It stays the same when the size of the room changes (ADR 0189).
         */
        RoomPlace: {
            x: number;
            z: number;
        };
        Floor: {
            id: components["schemas"]["Id"];
            name: components["schemas"]["Name"];
        };
        FloorList: {
            /** @description The lowest first. */
            items: components["schemas"]["Floor"][];
        };
        FloorName: {
            name: components["schemas"]["Name"];
        };
        FloorOrder: {
            floorIds: components["schemas"]["Id"][];
        };
        RoomPlacesChange: {
            /** @description `null`: the rooms without a floor. */
            floorId: components["schemas"]["Id"] | null;
            /** @description A room may appear once. */
            places: {
                roomId: components["schemas"]["Id"];
                /** @description `null` gives the room back to the automatic arrangement. */
                place: components["schemas"]["RoomPlace"] | null;
                size?: components["schemas"]["RoomPlanSize"];
            }[];
        };
        /** @description A speaker may not appear in both lists. */
        MembershipChange: {
            addSpeakerIds?: components["schemas"]["Id"][];
            removeSpeakerIds?: components["schemas"]["Id"][];
        };
        /** @description Plain rectangle in centimetres (D-105). */
        RoomPlanSize: {
            width: number;
            height: number;
        };
        /**
         * @description The room's plan rectangle and its placed speakers (D-105). Spelled
         *     out rather than `allOf` the strict request schemas `RoomPlanSize`
         *     and `PlanPosition`, whose `additionalProperties: false` would reject
         *     every plan (1.1.1, D-153). The origin `(0, 0)` is the bottom-left
         *     corner; `x` runs to the right and `y` upwards (D-206).
         */
        RoomPlan: {
            roomId: components["schemas"]["Id"];
            width: number;
            height: number;
            positions: {
                speakerId: components["schemas"]["Id"];
                x: number;
                y: number;
            }[];
        };
        /** @description One response shape for every group operation (IR-GRP-001). */
        SpeakerGroup: {
            id: components["schemas"]["Id"];
            name: components["schemas"]["Name"];
            description: components["schemas"]["Description"];
            /** @description The chosen symbol; `null` while none is chosen, absent means the same. Meanwhile the web interface suggests one from the name (1.14.0, D-236). */
            symbol?: components["schemas"]["EntitySymbol"] | null;
            /** @description The complete current member list (FR-GRP-006). */
            members: components["schemas"]["SpeakerRef"][];
            playback: components["schemas"]["PlaybackSummary"];
            rights: components["schemas"]["CallerRights"];
        };
        SpeakerGroupCreate: {
            name: components["schemas"]["Name"];
            description?: components["schemas"]["Description"];
            /** @description Omitted or `null`: none chosen (1.14.0, D-236). */
            symbol?: components["schemas"]["EntitySymbol"] | null;
            speakerIds?: components["schemas"]["Id"][];
        };
        SpeakerGroupUpdate: {
            name?: components["schemas"]["Name"];
            description?: components["schemas"]["Description"];
            /** @description `null` clears the choice (1.14.0, D-236). */
            symbol?: components["schemas"]["EntitySymbol"] | null;
            addSpeakerIds?: components["schemas"]["Id"][];
            removeSpeakerIds?: components["schemas"]["Id"][];
        };
        /** @enum {string} */
        TargetKind: "speaker" | "room" | "speakerGroup";
        Target: {
            kind: components["schemas"]["TargetKind"];
            id: components["schemas"]["Id"];
        };
        /**
         * @description Playback state of a speaker, room or group for a caller with Use
         *     (FR-PLAY-007). `playing` means an active reservation, not confirmed
         *     audible output. `busy` means the item's speakers are reserved by a
         *     session whose origin the caller cannot use; `sessionId` and `origin`
         *     are then omitted.
         */
        PlaybackSummary: {
            /** @enum {string} */
            state: "idle" | "starting" | "playing" | "busy";
            sessionId?: components["schemas"]["Id"];
            origin?: components["schemas"]["Target"];
            /**
             * @description Speakers only, present while the speaker is in an active session
             *     (`playing` or `busy`). The speaker's individual session level and
             *     resulting output (FR-AUDIO-009, FR-AUDIO-010). Shown even when the
             *     origin is hidden, because Use on the speaker permits adjusting it.
             */
            sessionVolume?: {
                individualVolume: components["schemas"]["Percent"];
                outputVolume: components["schemas"]["Percent"];
            };
        };
        /**
         * @description `spotify` is reserved for the optional experiment (D-023) and currently answers `400 source_unsupported`.
         * @enum {string}
         */
        SourceKind: "bluetooth" | "file" | "spotify";
        AddPlaybackTargetRequest: {
            target: components["schemas"]["Target"];
            /**
             * @description Take speakers that play something else out of their playback.
             * @default false
             */
            takeOver: boolean;
            /**
             * @description Only with `takeOver: true`, else `400 validation_failed` with
             *     `not_allowed`. The playbacks that may lose speakers: the
             *     `details.sessionIds` of the refusal the user confirmed
             *     (2.0.0, D-268). Omitted: every playback the caller may stop. An
             *     ended or unknown session in the list is ignored.
             */
            takeOverSessionIds?: components["schemas"]["Id"][];
        };
        RemovePlaybackTargetRequest: {
            target: components["schemas"]["Target"];
        };
        RemovePlaybackTargetResult: {
            /** @description Null when the caller has no Use on the session's new origin. */
            session: components["schemas"]["PlaybackSession"] | null;
            /** @description The speakers that left. `refused` is released too. */
            members: components["schemas"]["MemberStopResult"][];
        };
        StartPlaybackRequest: {
            target: components["schemas"]["Target"];
            source: {
                /** @constant */
                kind: "bluetooth";
            } | {
                /** @constant */
                kind: "file";
                libraryId: components["schemas"]["Id"];
                /** @description A file or a folder. Absent means the library root. */
                itemId?: components["schemas"]["ItemId"];
                /** @description Folders, the root, and a file with `continueFolder`. The order of the files and of the subfolders within each folder (FR-AUDIO-020). Default `default`. */
                sort?: components["schemas"]["LibrarySort"];
                /** @description Folders and the root only. `true` queues the files in a random order and starts with shuffle on; `sort` is then the original order. Absent means false. */
                shuffle?: boolean;
                /**
                 * @description A file only (1.26.0, D-264); ignored for a folder and the root. `true` queues the file and the
                 *     supported files after it directly in its folder, in the order `sort` names, without subfolders
                 *     and at most 5000 in all. The files before it are not queued. Absent means false: the file alone.
                 */
                continueFolder?: boolean;
            } | {
                /** @constant */
                kind: "spotify";
            } | {
                /** @constant */
                kind: "music";
                selection: components["schemas"]["MusicSelection"];
                /** @description The song to begin with; the ones after it follow. Absent or not in the selection means the first. */
                startAt?: components["schemas"]["MusicSongRef"];
                /** @description `true` plays the songs in a random order, `startAt` first, and starts with shuffle on. */
                shuffle?: boolean;
            };
        };
        IncarnationBinding: {
            /** @description The session incarnation the caller last read; a stale value answers `409 stale_incarnation` (IR-AUDIO-003, D-067). */
            incarnation: number;
        };
        /** @description The body of `seekPlayback` (1.13.0, D-231). */
        SeekRequest: {
            /** @description The session incarnation the caller last read; a stale value answers `409 stale_incarnation` (IR-AUDIO-003, D-067). */
            incarnation: number;
            /** @description The new position in the current file, in milliseconds; below `file.mediaDurationMs`. */
            positionMs: number;
        };
        /** @description The binding of `nextQueueItem` (1.12.0, D-230). */
        NextBinding: {
            /** @description The session incarnation the caller last read; a stale value answers `409 stale_incarnation` (IR-AUDIO-003, D-067). */
            incarnation: number;
            /** @description Optional. The queue revision the caller last read; when the queue has changed since, the request answers `409 stale_queue_revision` and nothing changes (IR-AUDIO-003, D-230). */
            queueRevision?: number;
        };
        /** @description The body of `playQueueItem` (1.16.0, D-238). */
        PlayItemRequest: {
            /** @description The session incarnation the caller last read; a stale value answers `409 stale_incarnation` (IR-AUDIO-003, D-067). */
            incarnation: number;
            /** @description The queue revision `position` was read from; when the queue has changed since, the request answers `409 stale_queue_revision` and nothing changes (IR-AUDIO-003). */
            queueRevision: number;
            /** @description The `QueueItem.position` of the item to play. */
            position: number;
        };
        /**
         * @description `off`: the session ends after the last item. `all`: the queue
         *     continues from its first item. `one`: the current item plays again
         *     at its end; `nextQueueItem` still moves on, as with `all`
         *     (FR-AUDIO-017).
         * @enum {string}
         */
        RepeatMode: "off" | "all" | "one";
        RepeatChange: {
            /** @description As in `IncarnationBinding`. */
            incarnation: number;
            mode: components["schemas"]["RepeatMode"];
        };
        SleepTimer: {
            /** @description From now on. Null for no timer. */
            minutes: number | null;
        };
        VolumeChange: {
            incarnation: number;
            volume: components["schemas"]["Percent"];
        };
        SessionMember: {
            speaker: components["schemas"]["SpeakerRef"];
            /** @description Whether the caller has Use on the speaker, which `setSpeakerSessionVolume` needs (2.0.0, D-268). It says nothing about whether the speaker can take a level now. */
            readonly canSetVolume: boolean;
            /**
             * @description Member status (FR-PLAY-007, FR-PLAY-011, FR-PLAY-012).
             *     `starting`: also a speaker that was just added (FR-PLAY-013).
             *     `recovering`: rejoining after loss, silent until reconciled.
             *     `stop_unconfirmed`: the node did not confirm cleanup (D-048).
             * @enum {string}
             */
            status: "starting" | "playing" | "recovering" | "offline" | "output_fault" | "stopping" | "stop_unconfirmed";
            individualVolume: components["schemas"]["Percent"];
            /** @description Resulting output, individual × master where the session has one (FR-AUDIO-010). */
            outputVolume: components["schemas"]["Percent"];
        };
        PlaybackSession: {
            id: components["schemas"]["Id"];
            /** @description Whether the caller has Use on the session's origin, which the operations on the session need, `setMasterVolume` included (2.0.0, D-268). */
            readonly canControl: boolean;
            /** @description Increases on every session state change (D-067). A new Bluetooth song is none (`bluetoothTrack`). */
            incarnation: number;
            /** @description The place whose Use rights count for the session. The place it was started on, until that is taken out (1.19.0, D-245). */
            origin: components["schemas"]["Target"];
            /** @description The name of the origin (1.8.0, D-206). */
            readonly originName: string;
            /**
             * @description Why the session is ending (1.8.0, D-207). Present when
             *     `lifecycle` is `stopping` or `ending`. `stopped`: a user stopped
             *     it, or a removal ended it. `queue_finished`: the last file ended
             *     or was skipped. `wait_expired`: no source connected within the
             *     initial wait, or a Spotify session was paused for 10 minutes (2.4.0,
             *     D-279). `source_lost`: the Bluetooth phone did not return
             *     within the grace time, or the library of a file session was not
             *     readable for 10 minutes (2.3.0, D-282). `source_error`: the source failed, which
             *     includes the loss of the capturing node or of every member, and
             *     a start that failed while a member still refuses its cleanup. The
             *     server keeps no record of an ended session (D-048, D-224): a
             *     client that wants to show the reason afterwards keeps the last
             *     one it read.
             * @enum {string}
             */
            readonly endReason?: "stopped" | "queue_finished" | "source_error" | "source_lost" | "wait_expired";
            source: {
                kind: components["schemas"]["SourceKind"];
                displayName: string;
            };
            /**
             * @description `stopping` and `ending` are terminal; no transition back to `active` (FR-PLAY-011).
             * @enum {string}
             */
            lifecycle: "starting" | "active" | "stopping" | "ending";
            /**
             * @description `waiting`: initial source wait, deadline in `sourceDeadlineAt`
             *     (2 minutes by default, D-044). `reconnect_wait`: Bluetooth phone
             *     grace, 60 seconds (FR-AUDIO-016), or a file session whose library
             *     cannot be read, at most 10 minutes (2.3.0, D-282): it goes on by
             *     itself, and only Stop is taken. Both have their deadline in
             *     `sourceDeadlineAt`. `paused`: file session paused, or
             *     the phone is connected and does not play (1.18.0, D-243), or Spotify
             *     is paused, with the end of its 10 minutes in `sourceDeadlineAt`
             *     (2.4.0, D-279).
             *     `source_error`: the source failed; ending follows.
             * @enum {string}
             */
            sourceStatus: "waiting" | "connected" | "paused" | "reconnect_wait" | "source_error";
            sourceDeadlineAt?: components["schemas"]["Timestamp"] | null;
            /** @description When the playback ends by itself (2.5.0, `setSleepTimer`). Absent without a sleep timer. */
            readonly sleepAt?: components["schemas"]["Timestamp"];
            /**
             * @description The transport controls the session takes now, for a caller with
             *     Use on its origin (1.18.0, D-243, FR-AUDIO-023): `pausePlayback`,
             *     `resumePlayback`, `nextQueueItem` and `previousQueueItem`. For a
             *     file session all four while it is connected or paused; for a
             *     Bluetooth session those the phone's player takes, and for a
             *     Spotify session those Spotify takes (2.4.0). Empty while the
             *     source waits, reconnects or failed, and once the session is
             *     `stopping` or `ending`. The interface offers
             *     only these. Stop is always possible and not listed.
             */
            readonly controls?: ("pause" | "resume" | "next" | "previous")[];
            /** @description Null for a session on one speaker to which nothing was added (FR-AUDIO-010, D-245). */
            masterVolume?: components["schemas"]["Percent"] | null;
            members: components["schemas"]["SessionMember"][];
            /** @description Speakers that were offline when their place started or was added and were not admitted; they never auto-join (FR-PLAY-006, FR-PLAY-012). */
            skippedSpeakerIds: components["schemas"]["Id"][];
            /** @description Bluetooth sessions only, the speaker the phone connects to. It cannot be taken out of the session (1.19.0, D-245). */
            sourceSpeakerId?: components["schemas"]["Id"];
            startedBy?: components["schemas"]["UserRef"] | null;
            startedAt: components["schemas"]["Timestamp"];
            /** @description File sessions only. */
            file?: {
                queueRevision: number;
                currentPosition: number;
                currentFileName: string;
                /** @description The name of the library that holds the current file (2.0.0, D-270). Present when the caller has effective Use on the library. */
                readonly libraryName?: string;
                /** @description The names of the folders that hold the current file, outermost first; empty for a file in the library root (2.0.0, D-270). Present when the caller has effective Use on the library. */
                readonly folderNames?: string[];
                /** @description The title tag of the current file, taken when it was queued (1.11.0, D-228, ADR 0096). Absent when the file has none the server could read; show the file name then. */
                currentTitle?: string;
                /** @description The artist tag of the current file, taken when it was queued (1.11.0, D-228). Absent when the file has none the server could read. */
                currentArtist?: string;
                /** @description The number of items in the queue, played ones included. */
                itemCount: number;
                repeatMode: components["schemas"]["RepeatMode"];
                /** @description Whether shuffle is on (FR-AUDIO-014). */
                shuffle: boolean;
                /** @description Only in the answer to `startPlayback` (1.21.0, D-251). True when the folder or library, or the folder a file continues with (1.26.0), holds more than 5000 files, so files beyond that are not in the queue. Absent otherwise. */
                readonly limited?: boolean;
                /** @description The current file's cover (FR-AUDIO-021). Present when it has one and the caller has effective Use on the library. Read it with `getLibraryCover`. */
                cover?: {
                    libraryId: components["schemas"]["Id"];
                    itemId: components["schemas"]["ItemId"];
                };
                /**
                 * @description The position when the answer was built, never above
                 *     `mediaDurationMs`. It advances in real time while
                 *     `sourceStatus` is `connected`; a client may advance it
                 *     locally and aligns it again on each read.
                 */
                mediaPositionMs?: number | null;
                /** @description The current file's duration (FR-AUDIO-022). Absent or null when it is not known; such a file still advances at its end, which the source reports (D-187). */
                mediaDurationMs?: number | null;
                /** @description Per-item error without host paths (IR-AUDIO-003), for example an unreadable item that was skipped. */
                lastItemError?: {
                    position: number;
                    fileName: string;
                    /** @description The skipped file's title tag, when it has one (1.11.0, D-228). */
                    title?: string;
                    /** @enum {string} */
                    code: "unreadable" | "unsupported" | "corrupt";
                } | null;
            };
            /**
             * @description The current pairing attempt of a Bluetooth session in its initial source wait (FR-AUDIO-002, ADR 0077). Shown only to the starter.
             *     `status` (1.6.0, D-194): `awaiting_answer` until the starter answers; `accepted` once the starter confirmed and the phone's
             *     user has still to confirm, until the source connects; `failed` when the starter declined or the phone declined or gave up,
             *     until `expiresAt` or a newer attempt. `null` when no attempt is current.
             */
            bluetoothPairing?: {
                attemptId: components["schemas"]["Id"];
                comparisonCode: string;
                expiresAt: components["schemas"]["Timestamp"];
                /** @enum {string} */
                status: "awaiting_answer" | "accepted" | "failed";
            } | null;
            bluetoothTrack?: components["schemas"]["BluetoothTrack"];
            spotifyTrack?: components["schemas"]["SpotifyTrack"];
        };
        /**
         * @description The song, episode or chapter a Spotify session plays (2.4.0, D-279, FR-AUDIO-004). Shown to everyone who may read the
         *     session, always with Spotify's logo and, where `url` is given, a link to it, as Spotify's Developer Policy asks.
         *     Absent while Spotify names nothing and once the session is `stopping` or `ending`. A new song is announced on the
         *     event stream like every session change, but does not raise `incarnation`.
         */
        SpotifyTrack: {
            title: string;
            /** @description The artists or the show, joined with a comma. Absent when Spotify gives none. */
            artist?: string;
            /** @description Absent when Spotify gives none. */
            album?: string;
            /** @description The page of the item at Spotify. Absent when the item has none, as for an advertisement. */
            url?: string;
            /**
             * @description The cover, read with `getSessionCover`. It may come later than the title, as another change of the session, and goes
             *     with the song. Absent when Spotify gives none or it could not be fetched.
             */
            coverId?: components["schemas"]["Id"];
        };
        /** @description The Spotify Connect experiment as an administrator sees it (2.4.0, D-279). */
        SpotifySettings: {
            /** @description Whether the server was installed with the experiment. */
            enabled: boolean;
            keySet: boolean;
            /** @description Spotify Soloist, the receiver software the server downloads from Spotify. */
            receiver: {
                /**
                 * @description `none`: no key yet, so nothing was downloaded. `downloading`: the first download runs. `ready`: it can run.
                 *     `error`: it could not be downloaded or started. `expired`: the build passed its 90 days and no newer one could be
                 *     fetched. `unavailable`: the server does not reach the receiver service.
                 * @enum {string}
                 */
                state: "none" | "downloading" | "ready" | "error" | "expired" | "unavailable";
                /** @description Present once a build is installed. */
                version?: string;
                /** @description When the installed build stops working. The server renews it well before. */
                expiresAt?: components["schemas"]["Timestamp"];
            };
            /** @description The speakers and rooms made visible, speakers first, each kind ordered by name. */
            targets: {
                target: components["schemas"]["Target"];
                name: string;
                /**
                 * @description `visible`: Spotify apps can choose it. `playing`: a Spotify session runs on it. `busy`: hidden while another
                 *     session uses it or one of its speakers. `offline`: hidden while none of its speakers is online. `stopped`: hidden
                 *     because the receiver does not run (see `receiver`).
                 * @enum {string}
                 */
                state: "visible" | "playing" | "busy" | "offline" | "stopped";
            }[];
        };
        SpotifyKeyRequest: {
            /** @description Never returned and never logged. */
            key: string;
            /**
             * @description The administrator accepts Spotify's terms and the download from Spotify.
             * @constant
             */
            acceptTerms: true;
        };
        SpotifyVisibility: {
            visible: boolean;
        };
        /**
         * @default hour
         * @enum {string}
         */
        MonitoringRange: "hour" | "day" | "week";
        /** @description The state of the server, as an administrator sees it (2.5.0, ADR 0183). */
        Monitoring: {
            /**
             * Format: date-time
             * @description When the state was read.
             */
            at: string;
            range: components["schemas"]["MonitoringRange"];
            server: {
                version: string;
                /** Format: date-time */
                startedAt: string;
                /**
                 * Format: int64
                 * @description The memory the server process holds.
                 */
                memoryBytes: number;
                /** @description Its use of the processor since the read before, where 100 is one core. Absent until there are two reads. */
                cpuPercent?: number;
                /** @description Open live-update streams. */
                openPages: number;
            };
            /** @description The App API requests of the last five minutes, without streams and uploads. */
            requests: {
                count: number;
                /** @description Answers with a 5xx status. */
                failed: number;
                /** @description Absent without a request. */
                medianMs?: number;
                /** @description 95 of 100 answers took at most this long. Absent without a request. */
                p95Ms?: number;
            };
            database: {
                reachable: boolean;
                /** @description How long it took to answer a ping. */
                answerMs?: number;
                /** Format: int64 */
                sizeBytes?: number;
                connectionsInUse: number;
                connectionsMax: number;
            };
            playback: {
                /** @description Whether files can be played (the audio engine answers). */
                engineReady: boolean;
                sessions: number;
                playing: number;
                /** @description The sessions of each source that has one. */
                bySource: {
                    /** @enum {string} */
                    source: "bluetooth" | "file" | "spotify";
                    sessions: number;
                }[];
                /**
                 * Format: int64
                 * @description Files begun since the server started.
                 */
                songsStarted: number;
                /**
                 * Format: int64
                 * @description Files skipped because they could not be played, since the server started.
                 */
                songsFailed: number;
            };
            speakers: {
                /** @description Adopted speakers. */
                total: number;
                online: number;
                /** @description The speakers that are adopted now, each with its course over the range. Absent without a store. */
                course?: components["schemas"]["SpeakerCourse"][];
            };
            /** @description The machine the server runs on, as far as it can see it. With Docker Desktop that is the virtual machine of Docker. */
            host: {
                /** @description How busy all its cores are together. Absent until there are two reads. */
                cpuPercent?: number;
                cores?: number;
                /**
                 * Format: int64
                 * @description What programs hold. The cache of files does not count.
                 */
                memoryUsedBytes?: number;
                /** Format: int64 */
                memoryTotalBytes?: number;
                /**
                 * Format: int64
                 * @description Of the disk with motif's data.
                 */
                diskUsedBytes?: number;
                /** Format: int64 */
                diskTotalBytes?: number;
                /** @description The warmest sensor of the processor. Absent on a machine that shows none. */
                temperatureCelsius?: number;
                /** Format: date-time */
                startedAt?: string;
            };
            /** @description Whether the log store answers. Absent when none is set. */
            logs?: boolean;
            libraries: {
                /** @description Enabled libraries. */
                total: number;
                /** @description Those whose folder could not be read at the last check. */
                unavailable: number;
            };
            /** @description Whether the store answered. */
            history: boolean;
            series: components["schemas"]["MonitoringSeries"][];
        };
        /**
         * @description One value over the range: `values[i]` belongs to `from` plus `i` times `stepSeconds`, and is null where nothing
         *     was measured. `speakersOnline` is the lowest and `playing` the highest number within each step.
         */
        MonitoringSeries: {
            /** @enum {string} */
            name: "memoryBytes" | "cpuPercent" | "answerMedianMs" | "answerP95Ms" | "playing" | "speakersOnline" | "hostCpuPercent" | "hostMemoryPercent" | "hostTemperature";
            /** Format: date-time */
            from: string;
            stepSeconds: number;
            values: (number | null)[];
        };
        /** @description The share of each step in which a speaker was online, 0 to 1, on the steps of `series`; null where nothing was measured. */
        SpeakerCourse: {
            speakerId: components["schemas"]["Id"];
            values: (number | null)[];
        };
        /**
         * @description A part of motif: `audio` is the media server and the decoder, `monitoring` the stores and the collector.
         * @enum {string}
         */
        LogSource: "server" | "database" | "audio" | "spotify" | "monitoring" | "speaker";
        /**
         * @default info
         * @enum {string}
         */
        LogLevel: "debug" | "info" | "warning" | "error";
        /** @description The place of a line, for `before` and `after`. */
        LogCursor: string;
        LogPage: {
            available: boolean;
            items: components["schemas"]["LogEntry"][];
            /** @description Whether further lines match that did not fit. */
            more: boolean;
        };
        LogEntry: {
            cursor: components["schemas"]["LogCursor"];
            /**
             * Format: date-time
             * @description When it was written; for a speaker, when the server received it.
             */
            at: string;
            source: components["schemas"]["LogSource"];
            speakerId?: components["schemas"]["Id"];
            level: components["schemas"]["LogLevel"];
            text: string;
            /** @description The part of the program that wrote it. */
            component?: string;
            /** @description More about it, as `key=value`. */
            details?: string;
        };
        LogCounts: {
            available: boolean;
            /** Format: date-time */
            from: string;
            stepSeconds: number;
            items: components["schemas"]["LogCount"][];
        };
        /** @description The warnings and errors of a part or a speaker; `warnings[i]` belongs to `from` plus `i` times `stepSeconds`. */
        LogCount: {
            source: components["schemas"]["LogSource"];
            speakerId?: components["schemas"]["Id"];
            warnings: number[];
            errors: number[];
        };
        /**
         * @description The song the phone of a Bluetooth session plays, as the phone names it (1.15.0, D-237, FR-PLAY-007). Shown to everyone
         *     who may read the session. Absent while no phone is connected, when the phone gives neither a title nor an artist, and
         *     once the session is `stopping` or `ending`.
         *     A new song is announced on the event stream like every session change, but does not raise `incarnation`.
         */
        BluetoothTrack: {
            /** @description Absent when the phone gives none. */
            title?: string;
            /** @description Absent when the phone gives none. */
            artist?: string;
            /**
             * @description The song's cover, read with `getSessionCover` (1.18.0, D-243, FR-AUDIO-023). It comes later than the title, once the
             *     picture can be read, as another change of the session, and goes with the song. Absent when the phone gives none.
             */
            coverId?: components["schemas"]["Id"];
        };
        MemberStopResult: {
            speakerId: components["schemas"]["Id"];
            /** @enum {string} */
            result: "confirmed" | "unconfirmed" | "refused";
        };
        /** @description The backend session has ended, unless a reachable member refused its cleanup, which keeps a terminal stopping session holding only those members (D-159). Members that did not confirm cleanup are reported and released; their physical silence is not claimed (D-048). */
        StopResult: {
            sessionId: components["schemas"]["Id"];
            members: components["schemas"]["MemberStopResult"][];
        };
        RemovalResult: {
            /** @description The session that was ended before the removal, if any. */
            stoppedSession: components["schemas"]["StopResult"] | null;
        };
        QueueItem: {
            position: number;
            libraryId: components["schemas"]["Id"];
            itemId: components["schemas"]["ItemId"];
            fileName: string;
            /** @description The title tag of the file, taken when it was queued or, in a long queue, shortly after (1.11.0, D-228, ADR 0096, ADR 0148); a `queue` event tells of it without a new queue revision. Absent when the file has none the server could read, or not yet; show the file name then. */
            title?: string;
            /** @description The artist tag of the file, taken as `title` is (1.11.0, D-228). Absent when the file has none the server could read, or not yet. */
            artist?: string;
            /** @description The item's cover in the same library, taken as `title` is (FR-AUDIO-021, DR-AUDIO-003). Present when one was found and the caller has effective Use on the library. */
            coverItemId?: components["schemas"]["ItemId"];
            /** @description The library's name (1.8.0, D-207). Present when the caller has effective Use on the library. */
            readonly libraryName?: string;
            /** @description The names of the folders that hold the file, outermost first; empty for a file in the library root (1.8.0, D-207). Present when the caller has effective Use on the library. */
            readonly folderNames?: string[];
            /**
             * @description Set when the item was skipped because it could not be played (1.8.0, D-207). Cleared when the item plays later.
             * @enum {string}
             */
            readonly error?: "unreadable" | "unsupported" | "corrupt";
        };
        Queue: {
            sessionId: components["schemas"]["Id"];
            incarnation: number;
            queueRevision: number;
            currentPosition: number;
            /** @description Whether shuffle is on (FR-AUDIO-014). */
            shuffle: boolean;
            /** @description The whole queue. Played and skipped items stay, so positions are absolute (D-207). */
            items: components["schemas"]["QueueItem"][];
            /** @description Only in the answer to an `append` edit (1.8.0, D-207). The number of items the edit appended. */
            readonly added?: number;
            /** @description Only in the answer to an `append` edit (1.8.0, D-207). The number of the files in the folder and its subfolders that were not appended because they are not supported or could not be read. Files left out by the limit are not counted. */
            readonly skipped?: number;
            /** @description Only in the answer to an `append` edit (1.21.0, D-251). True when the folder and its subfolders hold more than 5000 files, so files beyond that were not appended. Absent otherwise. */
            readonly limited?: boolean;
        };
        QueueEdit: {
            incarnation: number;
            queueRevision: number;
            edit: {
                /** @constant */
                op: "append";
                libraryId: components["schemas"]["Id"];
                itemId: components["schemas"]["ItemId"];
                /** @description Folders only. The order of the files and of the subfolders within each folder (FR-AUDIO-020). Default `default`. */
                sort?: components["schemas"]["LibrarySort"];
                /** @description Folders only. `true` appends the folder's files in a random order instead; `sort` is then ignored. Absent means false. */
                shuffle?: boolean;
            } | {
                /** @constant */
                op: "move";
                fromPosition: number;
                toPosition: number;
            } | {
                /** @constant */
                op: "remove";
                position: number;
            } | {
                /** @constant */
                op: "shuffle";
                enabled?: boolean;
            } | {
                /** @constant */
                op: "add";
                selection: components["schemas"]["MusicSelection"];
                /** @description `true` puts them right after the current item, absent or false at the end. */
                next?: boolean;
                /** @description `true` adds them in a random order. */
                shuffle?: boolean;
            };
        };
        /**
         * @description Which songs. `forgotten` were heard before, but not in the last 60 days.
         * @enum {string}
         */
        MusicView: "allSongs" | "songs" | "album" | "artist" | "genre" | "decade" | "playlist" | "favourites" | "recentlyAdded" | "recentlyPlayed" | "mostPlayed" | "neverPlayed" | "forgotten";
        /** @enum {string} */
        MusicSort: "title" | "artist" | "album" | "added" | "year" | "duration" | "plays";
        MusicSongRef: {
            libraryId: components["schemas"]["Id"];
            itemId: components["schemas"]["ItemId"];
        };
        MusicLyrics: {
            /** @description Every line has the time it is sung at. */
            timed: boolean;
            lines: components["schemas"]["MusicLyricsLine"][];
            /**
             * @description The service on the internet the words come from. Absent for words from the song's own files.
             * @enum {string}
             */
            source?: "lrclib";
        };
        MusicLyricsLine: {
            /** @description When the line is sung, from the start of the song. Only when `timed`; the lines are in this order. */
            atMs?: number;
            /** @description Empty for a pause. */
            text: string;
        };
        /** @description Songs named by what a list shows, so what is seen is what plays. */
        MusicSelection: {
            view: components["schemas"]["MusicView"];
            /** @description The album, artist or playlist ID, the genre, or the first year of the decade, for the view that needs one. */
            key?: string;
            search?: string;
            sort?: components["schemas"]["MusicSort"];
            /** @description For `view` `songs`, exactly these, in this order. */
            songs?: components["schemas"]["MusicSongRef"][];
        };
        MusicSong: {
            libraryId: components["schemas"]["Id"];
            itemId: components["schemas"]["ItemId"];
            /** @description The title, or the file name without one. */
            title: string;
            /** @description Empty when the file names none. */
            artist: string;
            artistId: string;
            /** @description Empty when the file names none. */
            album: string;
            /** @description Empty without an album. */
            albumId: string;
            genre?: string;
            year?: number;
            trackNumber?: number;
            discNumber?: number;
            durationMs?: number;
            coverItemId?: components["schemas"]["ItemId"];
            favourite: boolean;
            /** @description How often the caller heard it. */
            plays: number;
            /** Format: date-time */
            addedAt: string;
            /** @description Where the file is; in the answers of `getMusicSong` and `getMusicTidy` only. */
            folderNames?: string[];
            /** @description How large the file is; in the answers of `getMusicSong` and `getMusicTidy` only. */
            sizeBytes?: number;
            proposal?: components["schemas"]["MusicProposal"];
        };
        /**
         * @description What the names of the file and its folders say about a song that lacks details; in `getMusicTidy` only, and
         *     only what the song lacks. Absent when they say nothing. The caller decides; nothing is stored by itself.
         */
        MusicProposal: {
            title?: string;
            artist?: string;
            album?: string;
            year?: number;
            trackNumber?: number;
        };
        MusicAlbum: {
            id: string;
            libraryId: components["schemas"]["Id"];
            title: string;
            /** @description Empty for an album of several artists. */
            artist: string;
            artistId: string;
            year?: number;
            genre?: string;
            songs: number;
            durationMs: number;
            coverItemId?: components["schemas"]["ItemId"];
            /**
             * @description In `getMusicTidy`, of an album without a cover: the folder that holds all its songs and no other album. A picture
             *     uploaded there as `cover.jpg` becomes its cover. Left out where there is no such folder.
             */
            folderId?: components["schemas"]["ItemId"];
        };
        MusicCover: {
            libraryId: components["schemas"]["Id"];
            itemId: components["schemas"]["ItemId"];
        };
        MusicArtist: {
            id: string;
            name: string;
            albums: number;
            songs: number;
            covers: components["schemas"]["MusicCover"][];
        };
        MusicAlbumPage: {
            items: components["schemas"]["MusicAlbum"][];
            total: number;
        };
        MusicArtistPage: {
            items: components["schemas"]["MusicArtist"][];
            total: number;
        };
        MusicSongPage: {
            items: components["schemas"]["MusicSong"][];
            total: number;
            /** @description Of all songs of the selection. */
            durationMs: number;
        };
        MusicGenre: {
            name: string;
            songs: number;
            albums: number;
            covers: components["schemas"]["MusicCover"][];
        };
        /**
         * @description Songs heard more than a year ago are forgotten.
         * @enum {string}
         */
        MusicPeriod: "last30Days" | "last12Months";
        MusicListening: {
            /** @description How many songs were heard. */
            plays: number;
            durationMs: number;
            /** @description The time heard per day (`last30Days`) or month (`last12Months`), the oldest first, without gaps. */
            steps: components["schemas"]["MusicListeningStep"][];
            /** @description The milliseconds heard in each hour of the day. */
            hours: number[];
            /** @description The most heard ones. `albums` and `songs` of an artist count what was heard. */
            artists: {
                artist: components["schemas"]["MusicArtist"];
                plays: number;
            }[];
            /** @description The most heard ones. `songs` and `durationMs` of an album count what was heard. */
            albums: {
                album: components["schemas"]["MusicAlbum"];
                plays: number;
            }[];
            /** @description The most heard ones; `plays` counts this time only. */
            songs: components["schemas"]["MusicSong"][];
        };
        MusicListeningStep: {
            /**
             * Format: date
             * @description Its first day.
             */
            day: string;
            durationMs: number;
        };
        MusicGenres: {
            genres: components["schemas"]["MusicGenre"][];
            /** @description `name` is the first year. */
            decades: components["schemas"]["MusicGenre"][];
        };
        MusicMix: {
            view: components["schemas"]["MusicView"];
            key?: string;
            songs: number;
            covers: components["schemas"]["MusicCover"][];
        };
        MusicOverview: {
            songs: number;
            albums: number;
            artists: number;
            genres: number;
            playlists: number;
            /** @description The index is being brought up to date now. */
            reading: boolean;
            /** @description Songs looked at so far, while `reading`. */
            read?: number;
            mixes: components["schemas"]["MusicMix"][];
            newestAlbums: components["schemas"]["MusicAlbum"][];
            lastAlbums: components["schemas"]["MusicAlbum"][];
        };
        MusicSearch: {
            songs: components["schemas"]["MusicSong"][];
            albums: components["schemas"]["MusicAlbum"][];
            artists: components["schemas"]["MusicArtist"][];
            playlists: components["schemas"]["Playlist"][];
            /** @description What was searched instead of the words typed, which nothing holds. */
            searched?: string;
        };
        MusicFavouriteChange: {
            songs: components["schemas"]["MusicSongRef"][];
            favourite: boolean;
        };
        MusicTagChange: {
            songs: components["schemas"]["MusicSongRef"][];
            title?: string;
            artist?: string;
            album?: string;
            albumArtist?: string;
            genre?: string;
            year?: number;
            trackNumber?: number;
            reset?: boolean;
        };
        Playlist: {
            id: components["schemas"]["Id"];
            name: string;
            own: boolean;
            /** @description Everyone can see and play it; songs of libraries they cannot use are left out. */
            shared: boolean;
            /** @description Of a playlist that is not the caller's own. */
            ownerName?: string;
            songs: number;
            durationMs: number;
            covers: components["schemas"]["MusicCover"][];
            rules?: components["schemas"]["PlaylistRules"];
        };
        /**
         * @description Which songs a playlist that fills itself has. A song has to meet every rule that is there. What was heard and the
         *     favourites are those of the caller, so a shared playlist differs from reader to reader.
         */
        PlaylistRules: {
            /** @description Words of the title, artist or album. */
            words?: string;
            /** @description One of these. */
            genres?: string[];
            /** @description None of `genres` instead; songs without a genre stay. */
            exceptGenres?: boolean;
            yearFrom?: number;
            yearTo?: number;
            /** @description Only favourites. */
            favourites?: boolean;
            /** @description Added in the last so many days. */
            addedDays?: number;
            /** @description Not heard in the last so many days. */
            unheardDays?: number;
            /** @description Heard at least so often. */
            plays?: number;
            order: components["schemas"]["PlaylistRulesOrder"];
            /** @description So many songs at most, the first in this order. */
            most: number;
        };
        /**
         * @description `mixed` is another mix every day.
         * @enum {string}
         */
        PlaylistRulesOrder: "mixed" | "added" | "mostPlayed" | "longestUnheard" | "artist";
        PlaylistCreate: {
            name: string;
            shared?: boolean;
            selection?: components["schemas"]["MusicSelection"];
            rules?: components["schemas"]["PlaylistRules"];
        };
        PlaylistUpdate: {
            name: string;
            shared: boolean;
            rules?: components["schemas"]["PlaylistRules"];
        };
        PlaylistAddition: {
            selection: components["schemas"]["MusicSelection"];
        };
        PlaylistOrder: {
            order: number[];
        };
        PlaylistFile: {
            name: string;
            /** @description The lines of the file. */
            text: string;
        };
        PlaylistImport: {
            playlist?: components["schemas"]["Playlist"];
            /** @description The first songs that were not found, as the file names them. */
            missing: string[];
            missingTotal: number;
        };
        MusicSettings: {
            /**
             * @description The server asks LRCLIB (lrclib.net) for the words of a song that has none in its files, and sends it the title, the
             *     artist and the length of the song (ADR 0188). Off until an administrator switches it on.
             */
            onlineLyrics: boolean;
        };
        MusicSettingsChange: {
            onlineLyrics?: boolean;
        };
        MusicLetters: {
            items: {
                /** @description A to Z, `#` for what comes before them and `…` for what comes after. */
                letter: string;
                /** @description How many entries come before the first with this letter. */
                at: number;
            }[];
        };
        /** @enum {string} */
        MusicNameKind: "artist" | "genre";
        /** @description One artist or genre whose name is written in several ways ("The Beatles", "Beatles, The"). */
        MusicSpelling: {
            kind: components["schemas"]["MusicNameKind"];
            /** @description The most common first. */
            names: {
                name: string;
                songs: number;
            }[];
        };
        MusicTidy: {
            spellings: components["schemas"]["MusicSpelling"][];
            spellingsTotal: number;
            untagged: components["schemas"]["MusicSong"][];
            untaggedTotal: number;
            coverless: components["schemas"]["MusicAlbum"][];
            coverlessTotal: number;
            duplicates: components["schemas"]["MusicSong"][][];
            duplicatesTotal: number;
            unplayable: components["schemas"]["MusicSong"][];
            unplayableTotal: number;
            /** @description Songs whose files were not there at the last look, the newest loss first. No other list shows them until the files are back. */
            missing: components["schemas"]["MusicSong"][];
            missingTotal: number;
            /** @description Songs hidden behind another copy (`hideMusicCopies`). */
            copies: components["schemas"]["MusicSong"][];
            copiesTotal: number;
            /** @description Albums that lack songs, by the numbers of those that are there. */
            gaps: components["schemas"]["MusicAlbumGap"][];
            gapsTotal: number;
        };
        MusicAlbumGap: {
            album: components["schemas"]["MusicAlbum"];
            discs: components["schemas"]["MusicDiscGap"][];
        };
        MusicDiscGap: {
            /** @description Absent when the album has one disc. */
            disc?: number;
            /** @description The numbers without a song, up to the last song that is there. */
            trackNumbers: number[];
        };
        /** @description Opaque library item reference. Never a host path (FR-AUDIO-013). At most 256 characters before 2.2.0 (D-281, ADR 0180). */
        ItemId: string;
        Library: {
            id: components["schemas"]["Id"];
            name: components["schemas"]["Name"];
            published: boolean;
            /** @description The symbol an administrator chose; `null` while none is chosen, absent means the same (2.0.0, D-269). */
            symbol?: components["schemas"]["EntitySymbol"] | null;
            rights: components["schemas"]["CallerRights"];
            /**
             * @description Whether the caller can upload, create folders and remove items now: the caller has
             *     Manage, the library is a `server_folder` and its root was writable at the last
             *     check (FR-AUDIO-018). The operations re-check.
             */
            canUpload: boolean;
            /** @enum {string} */
            availability: "unknown" | "available" | "unavailable";
            /**
             * @description Administrators only.
             * @enum {string}
             */
            kind?: "server_folder" | "nas_mount";
            /** @description Administrators only. Absolute path inside the server container. */
            rootPath?: string;
            /** @description Administrators only. The server created the library's folder; deleting the library deletes its files (FR-AUDIO-019). */
            serverCreated?: boolean;
            /** @description Administrators only. Whether the root was writable at the last availability check. Always false for `nas_mount`. */
            writable?: boolean;
            /** @description Administrators only. */
            expectedMountSource?: string | null;
            /** @description Administrators only. */
            enabled?: boolean;
            availabilityCheckedAt?: components["schemas"]["Timestamp"] | null;
            /**
             * @description For everyone the library is listed for (1.22.0, D-252; 1.23.0, D-256). The items whose covers stand for the library's
             *     newest albums, newest first; read each with `getLibraryCover`. An album is a folder
             *     that directly holds an audio file, the library root included; the newest is the one
             *     whose folder changed last. Albums without a cover are passed over. It can be out of
             *     date, so a cover may answer `404 not_found`. Omitted when there is none, while the
             *     server has not looked yet, and while the library is not available.
             */
            newestCovers?: components["schemas"]["ItemId"][];
        };
        LibraryCreate: {
            name: components["schemas"]["Name"];
            /** @enum {string} */
            kind: "server_folder" | "nas_mount";
            /** @description Required for `nas_mount`. Optional for `server_folder`; when omitted, the server creates the folder (FR-AUDIO-012). */
            rootPath?: string;
            /** @description Required for `nas_mount`. */
            expectedMountSource?: string | null;
            /** @default true */
            enabled: boolean;
            /** @description Optional; `null` or absent chooses none (2.0.0, D-269). */
            symbol?: components["schemas"]["EntitySymbol"] | null;
        };
        LibraryUpdate: {
            name?: components["schemas"]["Name"];
            rootPath?: string;
            expectedMountSource?: string | null;
            enabled?: boolean;
            /** @description `null` clears the choice (2.0.0, D-269). */
            symbol?: components["schemas"]["EntitySymbol"] | null;
            /**
             * @description Unpublish. Publishing goes through `publishLibrary`.
             * @constant
             */
            published?: false;
        };
        LibraryEntry: {
            itemId: components["schemas"]["ItemId"];
            /** @description Display file or folder name. */
            name: string;
            /** @enum {string} */
            type: "folder" | "file";
            /** @description Files only. Whether the file appears to be in the supported profile (FR-AUDIO-011); the decisive check happens on open. */
            supported?: boolean;
            /** @description The title tag of the file, files only; also absent when the listing's probe budget was used up before this entry (1.11.0, D-228, ADR 0096). Absent when the file has none the server could read; show the file name then. */
            title?: string;
            /** @description The artist tag of the file, files only; also absent when the listing's probe budget was used up before this entry (1.11.0, D-228). Absent when the file has none the server could read. */
            artist?: string;
            /** @description When the file or folder was last changed; for an uploaded file, the time of the upload. Drives the `newest` sort. */
            modifiedAt?: components["schemas"]["Timestamp"];
            /**
             * @description The entry's cover (FR-AUDIO-021). For a folder, that folder's cover. For a file, the
             *     image of the folder it is in, otherwise the file's own embedded picture. Omitted when
             *     there is none, or when the time for covers ran out before this entry; the folder's
             *     `coversIncomplete` is then true.
             */
            coverItemId?: components["schemas"]["ItemId"];
        };
        /** @description One path segment of at most 255 bytes (192 before 2.2.0, D-281). The server refuses separators, control characters and a leading dot (ADR 0063). */
        LibraryEntryName: string;
        /**
         * @description `default`: the folder's saved order where one exists, entries not named in it following
         *     in filename order, and filename order otherwise. `name`: filename order:
         *     accents and umlauts beside their base letter, numbers by their value ("2" before "10"),
         *     upper and lower case alike, the original name as tie-break (2.1.1, D-280). `newest`: `modifiedAt` descending, then
         *     name. Folders come before files in every sort (FR-AUDIO-020).
         * @enum {string}
         */
        LibrarySort: "default" | "name" | "newest";
        /**
         * @description The size of a cover (1.20.0, D-247, ADR 0130). `small`: scaled down so that the shorter
         *     side is 512 pixels, never enlarged.
         * @enum {string}
         */
        CoverSize: "small";
        LibraryUpload: {
            itemId: components["schemas"]["ItemId"];
            name: string;
            /**
             * @description `cover`: the file was stored as an image. It is the folder image when its name is `cover`, `folder` or `front`; it is never listed as an entry.
             * @enum {string}
             */
            role: "audio" | "cover";
        };
        LibraryFolderCreate: {
            /** @description Null for the library root. */
            parentFolderId: components["schemas"]["ItemId"] | null;
            name: components["schemas"]["LibraryEntryName"];
        };
        LibraryFolderOrderUpdate: {
            /** @description Null for the library root. */
            folderId: components["schemas"]["ItemId"] | null;
            /** @description Entries of that folder in the wanted order, each once. Empty resets the order. */
            itemIds: components["schemas"]["ItemId"][];
        };
        LibraryFolder: {
            libraryId: components["schemas"]["Id"];
            /** @description Null for the library root. */
            folderId: components["schemas"]["ItemId"] | null;
            /** @description Null for the library root and for a folder directly in the root; `folderId` tells the two apart (D-207). */
            parentFolderId?: components["schemas"]["ItemId"] | null;
            /**
             * @description `custom` when the folder has a saved order (FR-AUDIO-020).
             * @enum {string}
             */
            order: "name" | "custom";
            /** @description The sort these entries are in. */
            sort: components["schemas"]["LibrarySort"];
            /** @description The folder's cover (FR-AUDIO-021). Omitted when there is none. */
            coverItemId?: components["schemas"]["ItemId"];
            /**
             * @description Present with `coverItemId`. `image` means a folder image file, which `deleteLibraryItem` can remove; `embedded` means a picture inside the audio file the ID names.
             * @enum {string}
             */
            coverKind?: "image" | "embedded";
            /**
             * @description True when the time for covers ran out, so entries may lack a cover they have (1.26.0, D-265,
             *     FR-AUDIO-021, ADR 0158). Reading the folder again continues the search. Absent otherwise.
             */
            coversIncomplete?: boolean;
            entries: components["schemas"]["LibraryEntry"][];
        };
        /**
         * @description Notification only (ADR 0012). Types:
         *     `resource_changed` and `resource_deleted` (re-read or drop the
         *     resource), `resync` (reload all views), `signed_out` (the session
         *     ended; the stream closes).
         */
        ChangeEvent: {
            /** @enum {string} */
            type: "resource_changed" | "resource_deleted" | "resync" | "signed_out";
            /** @enum {string} */
            resourceType?: "speaker" | "pendingSpeaker" | "room" | "roomPlan" | "floor" | "speakerGroup" | "playbackSession" | "queue" | "user" | "userGroup" | "invitation" | "library" | "rights";
            resourceId?: components["schemas"]["Id"];
        };
        Readiness: {
            ready: boolean;
            /** @enum {string} */
            database: "reachable" | "unreachable";
        };
        /**
         * Format: uuid
         * @description Opaque server-generated identifier (UUIDv7). Clients must not parse it.
         * @example 0193a5f2-7c1e-7b2a-9f00-3c4d5e6f7a8b
         */
        Id: string;
        /**
         * Format: date-time
         * @description RFC 3339 timestamp in UTC.
         */
        Timestamp: string;
        /**
         * @description Display name. The server trims surrounding whitespace before
         *     validation and storage; uniqueness is case-insensitive and the stored
         *     value keeps its capitalization (DR-ROOM-001, DR-SPKR-001, DR-GRP-001,
         *     DR-PERM-003).
         */
        Name: string;
        /**
         * @description Error catalogue (IR-SEC-002). Each code maps to exactly one HTTP status
         *     (IR-SEC-003), given in `x-motif-status`. Speaker-node specific codes are
         *     added for `node-api.yaml` and `client-api.yaml` through this list,
         *     starting with version 1.1.0.
         */
        ErrorCode: string & ("invalid_request" | "invalid_content_type" | "validation_failed" | "password_policy" | "invitation_invalid" | "recovery_link_invalid" | "pairing_code_invalid" | "source_unsupported" | "output_unknown" | "item_unsupported" | "role_unsupported" | "unauthenticated" | "access_expired" | "invalid_credentials" | "forbidden" | "wrong_password" | "origin_rejected" | "not_found" | "username_taken" | "name_taken" | "last_administrator" | "default_group_protected" | "speaker_busy" | "member_required" | "target_playing" | "speaker_not_idle" | "group_empty" | "no_online_member" | "speaker_offline" | "session_not_active" | "stale_incarnation" | "stale_queue_revision" | "wrong_source" | "seek_unavailable" | "control_unavailable" | "stale_track" | "pairing_attempt_expired" | "library_unavailable" | "library_in_use" | "library_read_only" | "speaker_not_in_room" | "speaker_not_pending" | "administrator_recovery" | "speaker_not_adopted" | "credential_already_claimed" | "output_unavailable" | "media_client_version_mismatch" | "administrator_self_delete" | "storage_full" | "body_too_large" | "rate_limited" | "throttled" | "too_many_streams" | "internal_error" | "cleanup_failed" | "node_refused" | "database_unavailable" | "audio_engine_unavailable" | "spotify_unavailable" | "node_timeout" | "phone_no_response");
        /** @description Optional machine-readable context. Only the members relevant to the code are present. */
        ErrorDetails: {
            /** @description Per-field validation problems (`validation_failed`, `password_policy`). */
            fields?: {
                /** @description JSON pointer into the request body, for example `/name`. */
                field: string;
                /**
                 * @description Short machine-readable problem (1.6.1, D-208). The central server (App and Client API) sends:
                 *     `required` (missing or null), `too_short` and `too_long` (a length bound), `contains_space` and
                 *     `invalid_characters` (password and username policy), `unknown_member` (not defined by the schema),
                 *     `not_allowed` (a body where none is taken, or a value the operation refuses at that place), `empty`
                 *     (an object without members where at least one is needed), `unknown_value` (not one of a fixed set
                 *     the server defines), `unknown_room`, `unknown_user`, `unknown_item` and `unknown_speaker` (no such
                 *     item, or one the caller cannot see), `duplicate` (a repeated item of a unique array),
                 *     `out_of_range` (a number outside its range), `invalid_format` (a string that does not match its
                 *     pattern), `in_both_lists` (a speaker both added and removed), `credentials_not_allowed` (a library
                 *     root or mount source that carries credentials), `unavailable` (a library root that is not readable
                 *     now), `inside_data_root` (a library root inside the server's data root), `not_changeable` (the fixed
                 *     root of a server-created library), `not_empty` (a folder that still has entries), `not_in_folder`
                 *     (an item that is not an entry of the folder), `unsupported_image` (1.8.0: a picture that is neither
                 *     JPEG nor PNG by its first bytes).
                 *     A speaker node (Node API) sends: `required`, `unknown_member`, `not_allowed`, `out_of_range`,
                 *     `invalid_format`, `invalid_type` (the wrong JSON type), `invalid_value` (a value the node does not
                 *     accept), `session_mismatch` (a transport naming another session), `unsupported_host` (a media host
                 *     the node cannot reach).
                 *     A client treats an unknown value as a generic problem of the field.
                 *     A node answers a string outside its length with `invalid_format` when the field has a pattern and
                 *     with `out_of_range` when it has none (1.10.1, D-268). `field` is a JSON pointer into the body; for a
                 *     query parameter it is the parameter's name, such as `limit`.
                 */
                problem: string;
            }[];
            /**
             * @description Speakers the error is about: busy speakers (`speaker_busy`), nodes
             *     that refused or timed out (`node_refused`, `node_timeout`, IR-PLAY-002).
             */
            speakerIds?: components["schemas"]["Id"][];
            /**
             * @description The conflicting playback session, present only when the caller has
             *     Use on that session's origin (FR-PLAY-007, FR-GRP-004).
             */
            sessionId?: components["schemas"]["Id"];
            /**
             * @description 1.6.0: every playback session that blocks the change, on
             *     `library_in_use` from the administrator-only operations
             *     `updateLibrary` and `deleteLibrary` (D-207). 1.9.0: on
             *     `speaker_busy` from `addPlaybackTarget`, the playbacks a takeover
             *     would take speakers from; present only when the caller may do it
             *     (D-245).
             */
            sessionIds?: components["schemas"]["Id"][];
            /** @description For 429 and 503 answers. Mirrors the `Retry-After` header. */
            retryAfterSeconds?: number;
            /** @description For `stale_incarnation`, the session's current incarnation. */
            currentIncarnation?: number;
            /** @description For `stale_queue_revision`, the queue's current revision. */
            currentQueueRevision?: number;
        };
        /** @description The single error envelope of every motif HTTP API (IR-SEC-001). */
        ErrorResponse: {
            error: {
                code: components["schemas"]["ErrorCode"];
                /** @description Human-readable English explanation. Never contains secrets, host paths or credentials. */
                message: string;
                details?: components["schemas"]["ErrorDetails"];
            };
        };
        /**
         * @description `sha256:` plus the lowercase hex SHA-256 of a public key (SPKI).
         *     Used for node identities and the server control key (ADR 0015).
         * @example sha256:9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08
         */
        KeyFingerprint: string;
        /** @description Optional free-text description. `null` or an empty string clears it in an update. */
        Description: string | null;
        /** @description Integer percentage (volumes, DR-AUDIO-001). */
        Percent: number;
    };
    responses: {
        /**
         * @description The control was accepted and applied to the backend session. The
         *     session shows the accepted state (for example `paused`); it does not
         *     claim confirmed audible output (IR-AUDIO-003). For a Bluetooth session
         *     the phone's new state follows as a session event (FR-AUDIO-023).
         */
        SessionControlAccepted: {
            headers: {
                [name: string]: unknown;
            };
            content: {
                "application/json": components["schemas"]["PlaybackSession"];
            };
        };
        /** @description Invalid input: `invalid_request`, `invalid_content_type`, `validation_failed` or an operation-specific 400 code. */
        BadRequest: {
            headers: {
                [name: string]: unknown;
            };
            content: {
                "application/json": components["schemas"]["ErrorResponse"];
            };
        };
        /** @description `forbidden` or `origin_rejected`. */
        Forbidden: {
            headers: {
                [name: string]: unknown;
            };
            content: {
                "application/json": components["schemas"]["ErrorResponse"];
            };
        };
        /** @description `rate_limited`, `throttled` or `too_many_streams`. */
        TooManyRequests: {
            headers: {
                /** @description Seconds until a retry can succeed. */
                "Retry-After"?: number;
                [name: string]: unknown;
            };
            content: {
                "application/json": components["schemas"]["ErrorResponse"];
            };
        };
        /** @description `unauthenticated` or `access_expired`. */
        Unauthenticated: {
            headers: {
                [name: string]: unknown;
            };
            content: {
                "application/json": components["schemas"]["ErrorResponse"];
            };
        };
        /** @description A 409 code listed in the operation description. */
        Conflict: {
            headers: {
                [name: string]: unknown;
            };
            content: {
                "application/json": components["schemas"]["ErrorResponse"];
            };
        };
        /** @description `not_found`. Also answered for items outside the caller's rights (FR-PERM-004). */
        NotFound: {
            headers: {
                [name: string]: unknown;
            };
            content: {
                "application/json": components["schemas"]["ErrorResponse"];
            };
        };
        /** @description `node_refused`. */
        BadGateway: {
            headers: {
                [name: string]: unknown;
            };
            content: {
                "application/json": components["schemas"]["ErrorResponse"];
            };
        };
        /** @description `node_timeout`, or `phone_no_response` for a control of a Bluetooth session. */
        GatewayTimeout: {
            headers: {
                [name: string]: unknown;
            };
            content: {
                "application/json": components["schemas"]["ErrorResponse"];
            };
        };
        /** @description `database_unavailable`, `audio_engine_unavailable` or `spotify_unavailable`. */
        ServiceUnavailable: {
            headers: {
                "Retry-After"?: number;
                [name: string]: unknown;
            };
            content: {
                "application/json": components["schemas"]["ErrorResponse"];
            };
        };
        /** @description `body_too_large`. */
        PayloadTooLarge: {
            headers: {
                [name: string]: unknown;
            };
            content: {
                "application/json": components["schemas"]["ErrorResponse"];
            };
        };
        /** @description `storage_full`. */
        InsufficientStorage: {
            headers: {
                [name: string]: unknown;
            };
            content: {
                "application/json": components["schemas"]["ErrorResponse"];
            };
        };
    };
    parameters: {
        UserId: components["schemas"]["Id"];
        UserGroupId: components["schemas"]["Id"];
        SpeakerId: components["schemas"]["Id"];
        FloorId: components["schemas"]["Id"];
        RoomId: components["schemas"]["Id"];
        SpeakerGroupId: components["schemas"]["Id"];
        /** @description A sign-in session, not a playback session. */
        AuthSessionId: components["schemas"]["Id"];
        DeviceTokenId: components["schemas"]["Id"];
        PlaylistId: components["schemas"]["Id"];
        /** @description A phone remembered for the caller on one speaker. */
        RememberedPhoneId: components["schemas"]["Id"];
        SessionId: components["schemas"]["Id"];
        LibraryId: components["schemas"]["Id"];
        LibraryItemId: components["schemas"]["ItemId"];
        ItemKind: "speakers" | "rooms" | "speaker-groups" | "libraries";
    };
    requestBodies: never;
    headers: {
        /**
         * @description Sets `__Host-motif_access` and `__Host-motif_refresh`, each with
         *     `HttpOnly; Secure; SameSite=Strict; Path=/`. The refresh cookie's
         *     `Max-Age` equals the refresh idle lifetime.
         */
        SetSessionCookies: string;
        /** @description Clears both session cookies (`Max-Age=0`). */
        ClearSessionCookies: string;
        /** @description Path of the created resource. */
        Location: string;
    };
    pathItems: never;
}
export type $defs = Record<string, never>;
export interface operations {
    login: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["LoginRequest"];
            };
        };
        responses: {
            /** @description Signed in. Both cookies are set. */
            200: {
                headers: {
                    "Set-Cookie": components["headers"]["SetSessionCookies"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Me"];
                };
            };
            400: components["responses"]["BadRequest"];
            /** @description `invalid_credentials`. */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorResponse"];
                };
            };
            403: components["responses"]["Forbidden"];
            429: components["responses"]["TooManyRequests"];
        };
    };
    refreshSession: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Rotated. Both cookies are replaced. */
            204: {
                headers: {
                    "Set-Cookie": components["headers"]["SetSessionCookies"];
                    [name: string]: unknown;
                };
                content?: never;
            };
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
        };
    };
    logout: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Signed out. Both cookies are cleared. */
            204: {
                headers: {
                    "Set-Cookie": components["headers"]["ClearSessionCookies"];
                    [name: string]: unknown;
                };
                content?: never;
            };
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
        };
    };
    createDeviceToken: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["DeviceTokenRequest"];
            };
        };
        responses: {
            /** @description The token, shown only here. */
            201: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["IssuedDeviceToken"];
                };
            };
            400: components["responses"]["BadRequest"];
            /** @description `invalid_credentials`. */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorResponse"];
                };
            };
            403: components["responses"]["Forbidden"];
            429: components["responses"]["TooManyRequests"];
        };
    };
    revokeCurrentDeviceToken: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Revoked. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
        };
    };
    signup: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["SignupRequest"];
            };
        };
        responses: {
            /** @description Account created. */
            201: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AccountWithResetCode"];
                };
            };
            400: components["responses"]["BadRequest"];
            403: components["responses"]["Forbidden"];
            409: components["responses"]["Conflict"];
        };
    };
    recoverWithResetCode: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["ResetCodeRecoveryRequest"];
            };
        };
        responses: {
            /** @description Password replaced. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ResetCodeOnly"];
                };
            };
            400: components["responses"]["BadRequest"];
            /** @description `invalid_credentials`. */
            401: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorResponse"];
                };
            };
            403: components["responses"]["Forbidden"];
            429: components["responses"]["TooManyRequests"];
        };
    };
    recoverWithLink: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["LinkRecoveryRequest"];
            };
        };
        responses: {
            /** @description Password replaced. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ResetCodeOnly"];
                };
            };
            400: components["responses"]["BadRequest"];
            403: components["responses"]["Forbidden"];
        };
    };
    getMe: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Profile of the caller. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Me"];
                };
            };
            401: components["responses"]["Unauthenticated"];
        };
    };
    updateMe: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["MeUpdate"];
            };
        };
        responses: {
            /** @description Updated profile. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Me"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
        };
    };
    listMySessions: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The caller's sessions, most recently refreshed first. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": {
                        items: components["schemas"]["AuthSession"][];
                    };
                };
            };
            401: components["responses"]["Unauthenticated"];
        };
    };
    endMySession: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description A sign-in session, not a playback session. */
                authSessionId: components["parameters"]["AuthSessionId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Ended. When it was the current session, both cookies are cleared. */
            204: {
                headers: {
                    "Set-Cookie": components["headers"]["ClearSessionCookies"];
                    [name: string]: unknown;
                };
                content?: never;
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    listMyDeviceTokens: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The caller's device tokens, most recently used first. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": {
                        items: components["schemas"]["DeviceToken"][];
                    };
                };
            };
            401: components["responses"]["Unauthenticated"];
        };
    };
    revokeMyDeviceToken: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                deviceTokenId: components["parameters"]["DeviceTokenId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Revoked. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    listMyBluetoothPhones: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The caller's remembered phones, most recently used first. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": {
                        items: components["schemas"]["RememberedPhone"][];
                    };
                };
            };
            401: components["responses"]["Unauthenticated"];
        };
    };
    forgetMyBluetoothPhone: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description A phone remembered for the caller on one speaker. */
                phoneId: components["parameters"]["RememberedPhoneId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Forgotten. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    endMyOtherSessions: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description All other sessions ended. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
        };
    };
    listAvatars: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Avatar keys in display order. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": {
                        items: {
                            key: string;
                            /** @description English accessible name for the image (NFR-APP-002). */
                            label: string;
                        }[];
                    };
                };
            };
            401: components["responses"]["Unauthenticated"];
        };
    };
    changeMyPassword: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["PasswordChangeRequest"];
            };
        };
        responses: {
            /** @description Password changed. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            429: components["responses"]["TooManyRequests"];
        };
    };
    deleteMyAccount: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["PasswordConfirmation"];
            };
        };
        responses: {
            /** @description Account deleted. Both cookies are cleared. */
            204: {
                headers: {
                    "Set-Cookie": components["headers"]["ClearSessionCookies"];
                    [name: string]: unknown;
                };
                content?: never;
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            409: components["responses"]["Conflict"];
            429: components["responses"]["TooManyRequests"];
        };
    };
    listUsers: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description All accounts, ordered by username. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": {
                        items: components["schemas"]["User"][];
                    };
                };
            };
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
        };
    };
    getUser: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                userId: components["parameters"]["UserId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The account. `userGroups` is present for administrators only. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["User"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            404: components["responses"]["NotFound"];
        };
    };
    deleteUser: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                userId: components["parameters"]["UserId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Deleted. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    setAdministratorStatus: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                userId: components["parameters"]["UserId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": {
                    isAdmin: boolean;
                };
            };
        };
        responses: {
            /** @description Updated account. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["User"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    endUserSessions: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                userId: components["parameters"]["UserId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description All sessions ended. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    issueRecoveryLink: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                userId: components["parameters"]["UserId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Link issued. */
            201: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["IssuedLink"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    getUserRights: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                userId: components["parameters"]["UserId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Direct grants and effective rights. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["UserRights"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            404: components["responses"]["NotFound"];
        };
    };
    replaceUserGrants: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                userId: components["parameters"]["UserId"];
                itemKind: components["parameters"]["ItemKind"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["GrantSet"];
            };
        };
        responses: {
            /** @description The stored set. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["GrantSet"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    listInvitations: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Invitations, newest first. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": {
                        items: components["schemas"]["Invitation"][];
                    };
                };
            };
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
        };
    };
    createInvitation: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: {
            content: {
                "application/json": components["schemas"]["InvitationCreate"];
            };
        };
        responses: {
            /** @description Invitation issued. */
            201: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Invitation"] & components["schemas"]["IssuedLink"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
        };
    };
    revokeInvitation: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                invitationId: components["schemas"]["Id"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The revoked invitation. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Invitation"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    listUserGroups: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description All user groups. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": {
                        items: components["schemas"]["UserGroup"][];
                    };
                };
            };
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
        };
    };
    createUserGroup: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["UserGroupCreate"];
            };
        };
        responses: {
            /** @description Created. */
            201: {
                headers: {
                    Location: components["headers"]["Location"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["UserGroup"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            409: components["responses"]["Conflict"];
        };
    };
    getUserGroup: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                userGroupId: components["parameters"]["UserGroupId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The group. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["UserGroupDetail"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    deleteUserGroup: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                userGroupId: components["parameters"]["UserGroupId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Deleted. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    renameUserGroup: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                userGroupId: components["parameters"]["UserGroupId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["UserGroupCreate"];
            };
        };
        responses: {
            /** @description Updated group. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["UserGroup"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    replaceUserGroupMembers: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                userGroupId: components["parameters"]["UserGroupId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": {
                    userIds: components["schemas"]["Id"][];
                };
            };
        };
        responses: {
            /** @description The group with its new membership. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["UserGroupDetail"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    replaceUserGroupGrants: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                userGroupId: components["parameters"]["UserGroupId"];
                itemKind: components["parameters"]["ItemKind"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["GrantSet"];
            };
        };
        responses: {
            /** @description The stored set. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["GrantSet"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    listPendingSpeakers: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Pending speakers, oldest first. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": {
                        items: components["schemas"]["PendingSpeaker"][];
                        /** @description Fingerprint of the server control key that node setup shows for comparison (ADR 0015). Added in 1.1.0. */
                        serverControlFingerprint: components["schemas"]["KeyFingerprint"];
                    };
                };
            };
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
        };
    };
    adoptSpeaker: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                speakerId: components["parameters"]["SpeakerId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["AdoptRequest"];
            };
        };
        responses: {
            /** @description The adopted speaker. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Speaker"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    rejectSpeaker: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                speakerId: components["parameters"]["SpeakerId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Rejected. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    listSpeakers: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Speakers, ordered by name. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": {
                        items: components["schemas"]["Speaker"][];
                    };
                };
            };
            401: components["responses"]["Unauthenticated"];
        };
    };
    getSpeaker: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                speakerId: components["parameters"]["SpeakerId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The speaker. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Speaker"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            404: components["responses"]["NotFound"];
        };
    };
    removeSpeaker: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                speakerId: components["parameters"]["SpeakerId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Removed. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["RemovalResult"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            502: components["responses"]["BadGateway"];
        };
    };
    updateSpeaker: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                speakerId: components["parameters"]["SpeakerId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["SpeakerUpdate"];
            };
        };
        responses: {
            /** @description The updated speaker. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Speaker"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    listSpeakerOutputs: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                speakerId: components["parameters"]["SpeakerId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Outputs and the selected one. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SpeakerOutputs"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            404: components["responses"]["NotFound"];
            /** @description `speaker_offline`. */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorResponse"];
                };
            };
            502: components["responses"]["BadGateway"];
            504: components["responses"]["GatewayTimeout"];
        };
    };
    selectSpeakerOutput: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                speakerId: components["parameters"]["SpeakerId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": {
                    outputId: components["schemas"]["OutputId"];
                };
            };
        };
        responses: {
            /** @description Outputs with the new selection. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SpeakerOutputs"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
            502: components["responses"]["BadGateway"];
            504: components["responses"]["GatewayTimeout"];
        };
    };
    setSpeakerSessionVolume: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                speakerId: components["parameters"]["SpeakerId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": {
                    volume: components["schemas"]["Percent"];
                };
            };
        };
        responses: {
            /** @description The speaker with its new session levels in `playback.sessionVolume`. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Speaker"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
            502: components["responses"]["BadGateway"];
            504: components["responses"]["GatewayTimeout"];
        };
    };
    getSpeakerLogs: {
        parameters: {
            query?: {
                limit?: number;
            };
            header?: never;
            path: {
                speakerId: components["parameters"]["SpeakerId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Newest lines last. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SpeakerLogLines"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    testSpeakerMediaPath: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                speakerId: components["parameters"]["SpeakerId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The result of the test. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["MediaPathTest"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    listFloors: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The floors, the lowest first. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["FloorList"];
                };
            };
            401: components["responses"]["Unauthenticated"];
        };
    };
    setFloorOrder: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["FloorOrder"];
            };
        };
        responses: {
            /** @description The floors in their new order. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["FloorList"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
        };
    };
    createFloor: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["FloorName"];
            };
        };
        responses: {
            /** @description Created. */
            201: {
                headers: {
                    Location: components["headers"]["Location"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Floor"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            409: components["responses"]["Conflict"];
        };
    };
    deleteFloor: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                floorId: components["parameters"]["FloorId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Deleted. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    updateFloor: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                floorId: components["parameters"]["FloorId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["FloorName"];
            };
        };
        responses: {
            /** @description The renamed floor. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Floor"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    setRoomPlaces: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["RoomPlacesChange"];
            };
        };
        responses: {
            /** @description All rooms of that floor, ordered by name. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": {
                        items: components["schemas"]["Room"][];
                    };
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
        };
    };
    listRooms: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Rooms, ordered by name. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": {
                        items: components["schemas"]["Room"][];
                    };
                };
            };
            401: components["responses"]["Unauthenticated"];
        };
    };
    createRoom: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["RoomCreate"];
            };
        };
        responses: {
            /** @description Created. */
            201: {
                headers: {
                    Location: components["headers"]["Location"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Room"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            409: components["responses"]["Conflict"];
        };
    };
    getRoom: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                roomId: components["parameters"]["RoomId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The room. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Room"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            404: components["responses"]["NotFound"];
        };
    };
    deleteRoom: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                roomId: components["parameters"]["RoomId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Deleted. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["RemovalResult"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            502: components["responses"]["BadGateway"];
        };
    };
    updateRoom: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                roomId: components["parameters"]["RoomId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["RoomUpdate"];
            };
        };
        responses: {
            /** @description The updated room. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Room"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    changeRoomMembers: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                roomId: components["parameters"]["RoomId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["MembershipChange"];
            };
        };
        responses: {
            /** @description The updated room. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Room"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    getRoomPlan: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                roomId: components["parameters"]["RoomId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The plan. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["RoomPlan"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            404: components["responses"]["NotFound"];
        };
    };
    putRoomPlan: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                roomId: components["parameters"]["RoomId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["RoomPlanSize"];
            };
        };
        responses: {
            /** @description The stored plan. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["RoomPlan"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    deleteRoomPlan: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                roomId: components["parameters"]["RoomId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Deleted, or there was no plan. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    setRoomSpeakerPosition: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                roomId: components["parameters"]["RoomId"];
                speakerId: components["parameters"]["SpeakerId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["PlanPosition"];
            };
        };
        responses: {
            /** @description Stored position. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["PlanPosition"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    clearRoomSpeakerPosition: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                roomId: components["parameters"]["RoomId"];
                speakerId: components["parameters"]["SpeakerId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Cleared, or there was no position. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    listSpeakerGroups: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Groups, ordered by name, each with its complete member list. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": {
                        items: components["schemas"]["SpeakerGroup"][];
                    };
                };
            };
            401: components["responses"]["Unauthenticated"];
        };
    };
    createSpeakerGroup: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["SpeakerGroupCreate"];
            };
        };
        responses: {
            /** @description Created. */
            201: {
                headers: {
                    Location: components["headers"]["Location"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SpeakerGroup"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            409: components["responses"]["Conflict"];
        };
    };
    getSpeakerGroup: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                speakerGroupId: components["parameters"]["SpeakerGroupId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The group. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SpeakerGroup"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            404: components["responses"]["NotFound"];
        };
    };
    deleteSpeakerGroup: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                speakerGroupId: components["parameters"]["SpeakerGroupId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Deleted. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["RemovalResult"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            502: components["responses"]["BadGateway"];
        };
    };
    updateSpeakerGroup: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                speakerGroupId: components["parameters"]["SpeakerGroupId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["SpeakerGroupUpdate"];
            };
        };
        responses: {
            /** @description The updated group. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SpeakerGroup"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    getSpotifySettings: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The settings. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SpotifySettings"];
                };
            };
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
        };
    };
    setSpotifyKey: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["SpotifyKeyRequest"];
            };
        };
        responses: {
            /** @description The settings after the change. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SpotifySettings"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            503: components["responses"]["ServiceUnavailable"];
        };
    };
    deleteSpotifyKey: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The key is gone. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            503: components["responses"]["ServiceUnavailable"];
        };
    };
    setSpeakerSpotifyVisibility: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                speakerId: components["parameters"]["SpeakerId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["SpotifyVisibility"];
            };
        };
        responses: {
            /** @description The visibility as stored. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SpotifyVisibility"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    setRoomSpotifyVisibility: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                roomId: components["parameters"]["RoomId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["SpotifyVisibility"];
            };
        };
        responses: {
            /** @description The visibility as stored. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SpotifyVisibility"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    listPlaybackSessions: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Active sessions visible to the caller. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": {
                        items: components["schemas"]["PlaybackSession"][];
                    };
                };
            };
            401: components["responses"]["Unauthenticated"];
        };
    };
    startPlayback: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["StartPlaybackRequest"];
            };
        };
        responses: {
            /** @description Session started. */
            201: {
                headers: {
                    Location: components["headers"]["Location"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["PlaybackSession"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
            502: components["responses"]["BadGateway"];
            503: components["responses"]["ServiceUnavailable"];
            504: components["responses"]["GatewayTimeout"];
        };
    };
    getPlaybackSession: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                sessionId: components["parameters"]["SessionId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The session. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["PlaybackSession"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            404: components["responses"]["NotFound"];
        };
    };
    stopPlayback: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                sessionId: components["parameters"]["SessionId"];
            };
            cookie?: never;
        };
        requestBody?: {
            content: {
                "application/json": components["schemas"]["IncarnationBinding"];
            };
        };
        responses: {
            /** @description Backend session ended, or kept as a terminal stopping session holding only members that refused their cleanup (D-159). */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["StopResult"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    addPlaybackTarget: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                sessionId: components["parameters"]["SessionId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["AddPlaybackTargetRequest"];
            };
        };
        responses: {
            /** @description The session with its present members. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["PlaybackSession"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
            503: components["responses"]["ServiceUnavailable"];
        };
    };
    removePlaybackTarget: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                sessionId: components["parameters"]["SessionId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["RemovePlaybackTargetRequest"];
            };
        };
        responses: {
            /** @description The session that goes on, and what the speakers that left reported. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["RemovePlaybackTargetResult"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
            503: components["responses"]["ServiceUnavailable"];
        };
    };
    setMasterVolume: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                sessionId: components["parameters"]["SessionId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["VolumeChange"];
            };
        };
        responses: {
            /** @description The session with new levels. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["PlaybackSession"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
            502: components["responses"]["BadGateway"];
            504: components["responses"]["GatewayTimeout"];
        };
    };
    pausePlayback: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                sessionId: components["parameters"]["SessionId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["IncarnationBinding"];
            };
        };
        responses: {
            200: components["responses"]["SessionControlAccepted"];
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
            502: components["responses"]["BadGateway"];
            504: components["responses"]["GatewayTimeout"];
        };
    };
    resumePlayback: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                sessionId: components["parameters"]["SessionId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["IncarnationBinding"];
            };
        };
        responses: {
            200: components["responses"]["SessionControlAccepted"];
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
            502: components["responses"]["BadGateway"];
            503: components["responses"]["ServiceUnavailable"];
            504: components["responses"]["GatewayTimeout"];
        };
    };
    seekPlayback: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                sessionId: components["parameters"]["SessionId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["SeekRequest"];
            };
        };
        responses: {
            200: components["responses"]["SessionControlAccepted"];
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
            502: components["responses"]["BadGateway"];
            503: components["responses"]["ServiceUnavailable"];
            504: components["responses"]["GatewayTimeout"];
        };
    };
    nextQueueItem: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                sessionId: components["parameters"]["SessionId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["NextBinding"];
            };
        };
        responses: {
            200: components["responses"]["SessionControlAccepted"];
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
            502: components["responses"]["BadGateway"];
            503: components["responses"]["ServiceUnavailable"];
            504: components["responses"]["GatewayTimeout"];
        };
    };
    previousQueueItem: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                sessionId: components["parameters"]["SessionId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["IncarnationBinding"];
            };
        };
        responses: {
            200: components["responses"]["SessionControlAccepted"];
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
            502: components["responses"]["BadGateway"];
            503: components["responses"]["ServiceUnavailable"];
            504: components["responses"]["GatewayTimeout"];
        };
    };
    playQueueItem: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                sessionId: components["parameters"]["SessionId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["PlayItemRequest"];
            };
        };
        responses: {
            200: components["responses"]["SessionControlAccepted"];
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
            502: components["responses"]["BadGateway"];
            503: components["responses"]["ServiceUnavailable"];
            504: components["responses"]["GatewayTimeout"];
        };
    };
    setRepeatMode: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                sessionId: components["parameters"]["SessionId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["RepeatChange"];
            };
        };
        responses: {
            200: components["responses"]["SessionControlAccepted"];
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
            502: components["responses"]["BadGateway"];
            504: components["responses"]["GatewayTimeout"];
        };
    };
    setSleepTimer: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                sessionId: components["parameters"]["SessionId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["SleepTimer"];
            };
        };
        responses: {
            200: components["responses"]["SessionControlAccepted"];
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    getQueue: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                sessionId: components["parameters"]["SessionId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The queue. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Queue"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    editQueue: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                sessionId: components["parameters"]["SessionId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["QueueEdit"];
            };
        };
        responses: {
            /** @description The queue after the edit. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Queue"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    getSessionCover: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                sessionId: components["parameters"]["SessionId"];
                coverId: components["schemas"]["Id"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The image. */
            200: {
                headers: {
                    ETag?: string;
                    "Cache-Control"?: string;
                    [name: string]: unknown;
                };
                content: {
                    "image/jpeg": string;
                    "image/png": string;
                };
            };
            /** @description Not modified. */
            304: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            404: components["responses"]["NotFound"];
        };
    };
    answerBluetoothPairing: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                sessionId: components["parameters"]["SessionId"];
                attemptId: components["schemas"]["Id"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": {
                    incarnation: number;
                    accept: boolean;
                };
            };
        };
        responses: {
            200: components["responses"]["SessionControlAccepted"];
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            /** @description `pairing_attempt_expired`, `session_not_active` or `stale_incarnation`. */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorResponse"];
                };
            };
            502: components["responses"]["BadGateway"];
            504: components["responses"]["GatewayTimeout"];
        };
    };
    getMonitoring: {
        parameters: {
            query?: {
                /** @description How far back `series` goes. */
                range?: components["schemas"]["MonitoringRange"];
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The state now and the course of the range. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Monitoring"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
        };
    };
    getLogs: {
        parameters: {
            query?: {
                /** @description How far back. */
                range?: components["schemas"]["MonitoringRange"];
                /** @description Only lines of this part. */
                source?: components["schemas"]["LogSource"];
                /** @description Only lines of this speaker. */
                speakerId?: components["schemas"]["Id"];
                /** @description Lines of this level and the more serious ones. */
                level?: components["schemas"]["LogLevel"];
                /** @description Words that the text, the component or the details hold, in any order and case. */
                search?: string;
                /** @description The `cursor` of a line: only older ones. */
                before?: components["schemas"]["LogCursor"];
                limit?: number;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The lines, newest first. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["LogPage"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
        };
    };
    getLogCounts: {
        parameters: {
            query?: {
                /** @description How far back. */
                range?: components["schemas"]["MonitoringRange"];
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The counts. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["LogCounts"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
        };
    };
    getMusicOverview: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The overview. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["MusicOverview"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
        };
    };
    listMusicAlbums: {
        parameters: {
            query?: {
                /** @description Only entries that hold every word, whatever the case and the accents. */
                search?: string;
                /** @description Only albums with a song of this artist. */
                artist?: string;
                /** @description Only albums with a song of this genre. */
                genre?: string;
                /** @description Default `artist`; `year` and `added` newest first. */
                sort?: "title" | "artist" | "year" | "added";
                /** @description The most entries to answer. Default 100. */
                limit?: number;
                /** @description The entries to leave out before the first. Default 0. */
                offset?: number;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The albums. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["MusicAlbumPage"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
        };
    };
    listMusicArtists: {
        parameters: {
            query?: {
                /** @description Only entries that hold every word, whatever the case and the accents. */
                search?: string;
                /** @description The most entries to answer. Default 100. */
                limit?: number;
                /** @description The entries to leave out before the first. Default 0. */
                offset?: number;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The artists. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["MusicArtistPage"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
        };
    };
    listMusicGenres: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The genres. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["MusicGenres"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
        };
    };
    getMusicListening: {
        parameters: {
            query: {
                /** @description The last 30 days or the last twelve months. */
                period: components["schemas"]["MusicPeriod"];
                /** @description The time zone of the reader, such as `Europe/Berlin`. An unknown one is read as UTC. */
                zone: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description What was heard. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["MusicListening"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
        };
    };
    getMusicLyrics: {
        parameters: {
            query: {
                libraryId: components["schemas"]["Id"];
                itemId: components["schemas"]["ItemId"];
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The words. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["MusicLyrics"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    getMusicSong: {
        parameters: {
            query: {
                libraryId: components["schemas"]["Id"];
                itemId: components["schemas"]["ItemId"];
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The song. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["MusicSong"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            404: components["responses"]["NotFound"];
        };
    };
    listMusicSongs: {
        parameters: {
            query?: {
                /** @description Default `allSongs`. */
                view?: components["schemas"]["MusicView"];
                /** @description What `view` needs, see `MusicSelection.key`. */
                key?: string;
                /** @description Only entries that hold every word, whatever the case and the accents. */
                search?: string;
                /** @description Without it, the order of the view. */
                sort?: components["schemas"]["MusicSort"];
                /** @description The most entries to answer. Default 100. */
                limit?: number;
                /** @description The entries to leave out before the first. Default 0. */
                offset?: number;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The songs. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["MusicSongPage"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            404: components["responses"]["NotFound"];
        };
    };
    searchMusic: {
        parameters: {
            query: {
                /** @description The words typed. */
                q: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description What was found. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["MusicSearch"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
        };
    };
    setMusicFavourites: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["MusicFavouriteChange"];
            };
        };
        responses: {
            /** @description Stored. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
        };
    };
    setMusicTags: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["MusicTagChange"];
            };
        };
        responses: {
            /** @description Stored. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            404: components["responses"]["NotFound"];
        };
    };
    setMusicTagsEach: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": {
                    changes: components["schemas"]["MusicTagChange"][];
                };
            };
        };
        responses: {
            /** @description Stored. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            404: components["responses"]["NotFound"];
        };
    };
    undoMusicTags: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Taken back. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            401: components["responses"]["Unauthenticated"];
            404: components["responses"]["NotFound"];
        };
    };
    renameMusic: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": {
                    kind: components["schemas"]["MusicNameKind"];
                    /** @description The names to replace. */
                    names: string[];
                    name: string;
                };
            };
        };
        responses: {
            /** @description The songs have the name. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": {
                        /** @description What `listMusicSongs` calls the artist or the genre now. */
                        key: string;
                        songs: number;
                    };
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            404: components["responses"]["NotFound"];
        };
    };
    forgetMissingMusic: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Forgotten. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            401: components["responses"]["Unauthenticated"];
        };
    };
    hideMusicCopies: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": {
                    groups: {
                        libraryId: components["schemas"]["Id"];
                        keep: components["schemas"]["ItemId"];
                        copies: components["schemas"]["ItemId"][];
                    }[];
                };
            };
        };
        responses: {
            /** @description Hidden. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
        };
    };
    showMusicCopies: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Shown. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            401: components["responses"]["Unauthenticated"];
        };
    };
    listPlaylists: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The playlists. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": {
                        items: components["schemas"]["Playlist"][];
                    };
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
        };
    };
    createPlaylist: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["PlaylistCreate"];
            };
        };
        responses: {
            /** @description Created. */
            201: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Playlist"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
        };
    };
    previewPlaylistRules: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["PlaylistRules"];
            };
        };
        responses: {
            /** @description The songs. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["MusicSongPage"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
        };
    };
    updatePlaylist: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                playlistId: components["parameters"]["PlaylistId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["PlaylistUpdate"];
            };
        };
        responses: {
            /** @description The playlist. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Playlist"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            404: components["responses"]["NotFound"];
        };
    };
    deletePlaylist: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                playlistId: components["parameters"]["PlaylistId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Deleted. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            404: components["responses"]["NotFound"];
        };
    };
    importPlaylist: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["PlaylistFile"];
            };
        };
        responses: {
            /** @description What was found. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["PlaylistImport"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
        };
    };
    exportPlaylist: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                playlistId: components["parameters"]["PlaylistId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The file. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["PlaylistFile"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            404: components["responses"]["NotFound"];
        };
    };
    setPlaylistOrder: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                playlistId: components["parameters"]["PlaylistId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["PlaylistOrder"];
            };
        };
        responses: {
            /** @description The playlist. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Playlist"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            404: components["responses"]["NotFound"];
        };
    };
    addPlaylistSongs: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                playlistId: components["parameters"]["PlaylistId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["PlaylistAddition"];
            };
        };
        responses: {
            /** @description The playlist. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Playlist"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            404: components["responses"]["NotFound"];
        };
    };
    getMusicLetters: {
        parameters: {
            query: {
                list: "albums" | "artists" | "songs";
                /** @description What the list is sorted by. Default `artist` for albums and artists, `title` for songs. */
                sort?: "title" | "artist" | "album";
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The letters that are there, in the order of the list. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["MusicLetters"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
        };
    };
    getMusicTidy: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description What was found. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["MusicTidy"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
        };
    };
    getMusicSettings: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The settings. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["MusicSettings"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
        };
    };
    setMusicSettings: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["MusicSettingsChange"];
            };
        };
        responses: {
            /** @description Changed. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
        };
    };
    rescanMusic: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Asked for. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
        };
    };
    listLibraries: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Libraries, ordered by name. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": {
                        items: components["schemas"]["Library"][];
                    };
                };
            };
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
        };
    };
    createLibrary: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["LibraryCreate"];
            };
        };
        responses: {
            /** @description Created. */
            201: {
                headers: {
                    Location: components["headers"]["Location"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Library"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            409: components["responses"]["Conflict"];
        };
    };
    deleteLibrary: {
        parameters: {
            query?: {
                /** @description Confirms that the files of a server-created library are deleted with it. Absent means false. Has no effect on a library with a typed root. */
                deleteFiles?: boolean;
            };
            header?: never;
            path: {
                libraryId: components["parameters"]["LibraryId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Removed. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    updateLibrary: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                libraryId: components["parameters"]["LibraryId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["LibraryUpdate"];
            };
        };
        responses: {
            /** @description The updated library. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Library"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    publishLibrary: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                libraryId: components["parameters"]["LibraryId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": {
                    /** @constant */
                    audienceAcknowledged: true;
                };
            };
        };
        responses: {
            /** @description The published library. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Library"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    browseLibrary: {
        parameters: {
            query?: {
                /** @description Opaque ID of a folder entry. Omitted means the library root. */
                folderId?: components["schemas"]["ItemId"];
                /** @description The caller's sort for this request (FR-AUDIO-020). It is not stored. */
                sort?: components["schemas"]["LibrarySort"];
            };
            header?: never;
            path: {
                libraryId: components["parameters"]["LibraryId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The folder's direct entries in the requested sort, folders before files. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["LibraryFolder"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    deleteLibraryItem: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                libraryId: components["parameters"]["LibraryId"];
                itemId: components["parameters"]["LibraryItemId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Removed. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    uploadLibraryFile: {
        parameters: {
            query: {
                /** @description Opaque ID of the target folder. Omitted means the library root. */
                folderId?: components["schemas"]["ItemId"];
                /** @description The file name to store, one path segment. */
                name: components["schemas"]["LibraryEntryName"];
            };
            header?: never;
            path: {
                libraryId: components["parameters"]["LibraryId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/octet-stream": string;
            };
        };
        responses: {
            /** @description Stored. */
            201: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["LibraryUpload"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
            413: components["responses"]["PayloadTooLarge"];
            507: components["responses"]["InsufficientStorage"];
        };
    };
    createLibraryFolder: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                libraryId: components["parameters"]["LibraryId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["LibraryFolderCreate"];
            };
        };
        responses: {
            /** @description Created. */
            201: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["LibraryEntry"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    setLibraryFolderOrder: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                libraryId: components["parameters"]["LibraryId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["LibraryFolderOrderUpdate"];
            };
        };
        responses: {
            /** @description The folder in its default order after the change. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["LibraryFolder"];
                };
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    getLibraryCover: {
        parameters: {
            query?: {
                /** @description The size of the picture (1.20.0, D-247). Omitted means the stored picture. */
                size?: components["schemas"]["CoverSize"];
            };
            header?: never;
            path: {
                libraryId: components["parameters"]["LibraryId"];
                itemId: components["parameters"]["LibraryItemId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The image. */
            200: {
                headers: {
                    ETag?: string;
                    "Cache-Control"?: string;
                    [name: string]: unknown;
                };
                content: {
                    "image/jpeg": string;
                    "image/png": string;
                };
            };
            /** @description Not modified. */
            304: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            400: components["responses"]["BadRequest"];
            401: components["responses"]["Unauthenticated"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    streamEvents: {
        parameters: {
            query?: never;
            header?: {
                "Last-Event-ID"?: string;
            };
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The event stream. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "text/event-stream": string;
                };
            };
            401: components["responses"]["Unauthenticated"];
            429: components["responses"]["TooManyRequests"];
            503: components["responses"]["ServiceUnavailable"];
        };
    };
    getReadiness: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Ready. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Readiness"];
                };
            };
            /** @description Not ready; the database is unreachable. */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Readiness"];
                };
            };
        };
    };
}
