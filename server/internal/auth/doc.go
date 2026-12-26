// Package auth holds the credential primitives of the App API accounts
// (milestone A1). It has no HTTP handlers and no database access; the
// handlers build on these pieces:
//
//   - Hasher: Argon2id password hashes as PHC strings with the parameters of
//     ADR 0010, a bound on concurrent hash computations, rehash detection and
//     a dummy verification for unknown users (NFR-AUTH-001, NFR-SEC-003).
//   - KeyedHash: HMAC-SHA-256 of high-entropy random secrets with the server's
//     HMAC key, compared in constant time (NFR-AUTH-002, ADR 0010).
//   - NewToken and NewResetCode: secrets from a cryptographically secure
//     random source, 256-bit tokens and 80-bit reset codes (FR-AUTH-012,
//     ADR 0011).
//   - CheckPassword and CheckUsername: the password policy (FR-AUTH-010) and
//     the username rule (DR-AUTH-001, FR-AUTH-002).
//   - SetSessionCookies and ClearSessionCookies: the two session cookies of
//     the App API contract (ADR 0011).
//
// No function of this package logs, and no error it returns contains a
// password, token, code or hash (NFR-AUTH-003).
package auth
