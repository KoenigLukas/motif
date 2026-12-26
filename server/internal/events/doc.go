// Package events is the in-process event hub behind the App API's
// Server-Sent Events stream, streamEvents (ADR 0012, CON-APP-002).
//
// The hub holds change notifications (ChangeEvent, an alias of the generated
// appapi.ChangeEvent: an event type, a resource type and a resource ID,
// never resource data) in server memory only (data-model.md). Build them
// with Changed and Deleted, which fill the generated pointer fields; the hub
// copies those fields, so publisher and subscribers never share them. It
// numbers the events, keeps a short replay window, and hands each one to the
// open streams whose subscriber its Audience admits.
//
// # Event IDs and the replay window
//
// The first event of a server run gets a cryptographically random 62-bit
// base as its ID (boot, 1 to 2^62-1), and every further event the next
// integer. The base does not depend on the wall clock, so a clock that moves
// back (a Raspberry Pi without a real-time clock starting before NTP has
// synchronised) cannot place an earlier run's ID inside the new run's range;
// a browser that reconnects with it gets resync, except with a chance of
// about run length divided by 2^62.
//
// The window holds the newest Options.ReplayEvents events, none older than
// Options.ReplayAge. A Last-Event-ID that is not a decimal integer, lies
// below boot-1 (an earlier run), lies more than one below the oldest event
// in the window, or lies after the newest ID gets resync. One equal to the
// newest ID (boot-1 while the run has no event) replays nothing; one inside
// the window or just before its oldest event (boot-1 included) gets the
// later events the subscriber may see.
//
// Subscription.Cursor is the newest ID at Subscribe. A stream that starts
// without Last-Event-ID, or with resync, sends it as an id-only frame, so the
// browser always holds an ID: reconnecting with it replays on this hub and
// resyncs after a restart (whose random base puts it outside the range of
// every earlier run).
//
// # Audiences
//
// Publish takes an Audience. It is evaluated per subscriber, at delivery and
// at replay, against the subscriber's current Identity (user, session,
// administrator flag). The constructors cover A1's resources
// (Administrators, SelfOrAdmin, OnlyUser, SignedIn, AnyOf). Rights-based
// audiences implement the same one-method interface. Admits runs under the
// hub's lock: it must be fast and do no I/O, so a rights-based audience
// carries a snapshot of the right's holders read by the publisher
// (UsersOrAdmins, built for speakers by audience.Speaker), while the
// administrator flag stays the subscriber's current one.
//
// # Use by the stream handler (A2.2)
//
//	sub, err := hub.Subscribe(events.Identity{UserID: u, SessionID: s, Admin: a}, lastEventID)
//	// err == ErrTooManyStreams: answer 429 too_many_streams.
//	// err == ErrClosed: the server is shutting down.
//	defer sub.Close() // frees the session's stream slot
//	if sub.Resync() { /* send a resync event */ }
//	if lastEventID == "" || sub.Resync() { /* send the id sub.Cursor() */ }
//	for _, ev := range sub.Replay() { /* send ev */ }
//	for {
//		select {
//		case ev := <-sub.Events(): // send ev; on a rights event for the
//			// caller: gen := sub.AdminGeneration(), re-read is_admin,
//			// then sub.SetAdminIf(gen, isAdmin).
//		case <-sub.Done():
//			// sub.Reason(): ReasonSignedOut (send signed_out, close),
//			// ReasonOverflow or ReasonShutdown (close; the browser
//			// reconnects with Last-Event-ID).
//		case <-keepAlive.C: // a comment every KeepAlive, and a session re-check
//		}
//	}
//
// Subscribe takes the replay and registers the stream under one lock, so no
// event falls between them. A session end signalled after Subscribe is never
// lost: Done stays closed. A session ended shortly before Subscribe (the race
// between authentication and Subscribe) yields a subscription that is
// already done with ReasonSignedOut. Likewise a stream that read the old
// administrator flag when it authenticated, but subscribes after
// SetUserAdmin, gets the new flag.
//
// # Use by the emitters (A2.3)
//
// After the transaction commits:
//
//	hub.Publish(events.Changed(events.ResourceUser, id), events.SelfOrAdmin(id))
//	hub.Publish(events.Deleted(events.ResourceInvitation, id), events.Administrators())
//	hub.SetUserAdmin(id, isAdmin) // before publishing the rights event
//	hub.EndSessions(sessionIDs...)
//	hub.EndUserSessions(userID)
//
// Prefer EndSessions with the session IDs whenever they are known, for
// example from the deleting query's RETURNING clause. EndUserSessions ends
// only the streams open at the call and keeps no memory, so a stream that
// subscribes in the moment after it is caught only by its next keep-alive
// session re-check.
//
// Publish never blocks on a subscriber: a subscriber whose buffer is full is
// closed with ReasonOverflow. Tests can observe a hub by subscribing to it,
// for example with an administrator identity to see published events or
// with a session to see its end.
package events
