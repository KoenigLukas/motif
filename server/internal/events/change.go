package events

import (
	"strconv"

	"github.com/google/uuid"

	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
)

// ChangeEvent is the contract's ChangeEvent (app-api.yaml), the generated
// appapi type: the JSON of an SSE data line. ResourceType and ResourceId are
// pointers there; build events with Changed and Deleted.
type ChangeEvent = appapi.ChangeEvent

// Type is ChangeEvent.type.
type Type = appapi.ChangeEventType

// The event types of the contract.
const (
	// TypeResourceChanged: re-read the resource.
	TypeResourceChanged = appapi.ResourceChanged
	// TypeResourceDeleted: drop the resource.
	TypeResourceDeleted = appapi.ResourceDeleted
	// TypeResync: reload all views. Sent by the stream, never published.
	TypeResync = appapi.Resync
	// TypeSignedOut: the session ended; the stream closes. Sent by the
	// stream, never published.
	TypeSignedOut = appapi.SignedOut
)

// ResourceType is ChangeEvent.resourceType; its Valid method reports
// whether a value is in the contract's enum.
type ResourceType = appapi.ChangeEventResourceType

// The resource types of the contract.
const (
	ResourceSpeaker         = appapi.ChangeEventResourceTypeSpeaker
	ResourcePendingSpeaker  = appapi.ChangeEventResourceTypePendingSpeaker
	ResourceRoom            = appapi.ChangeEventResourceTypeRoom
	ResourceRoomPlan        = appapi.ChangeEventResourceTypeRoomPlan
	ResourceFloor           = appapi.ChangeEventResourceTypeFloor
	ResourceSpeakerGroup    = appapi.ChangeEventResourceTypeSpeakerGroup
	ResourcePlaybackSession = appapi.ChangeEventResourceTypePlaybackSession
	ResourceQueue           = appapi.ChangeEventResourceTypeQueue
	ResourceUser            = appapi.ChangeEventResourceTypeUser
	ResourceUserGroup       = appapi.ChangeEventResourceTypeUserGroup
	ResourceInvitation      = appapi.ChangeEventResourceTypeInvitation
	ResourceLibrary         = appapi.ChangeEventResourceTypeLibrary
	ResourceRights          = appapi.ChangeEventResourceTypeRights
)

// Changed is a resource_changed event.
func Changed(r ResourceType, id uuid.UUID) ChangeEvent {
	return ChangeEvent{Type: TypeResourceChanged, ResourceType: &r, ResourceId: &id}
}

// Deleted is a resource_deleted event.
func Deleted(r ResourceType, id uuid.UUID) ChangeEvent {
	return ChangeEvent{Type: TypeResourceDeleted, ResourceType: &r, ResourceId: &id}
}

// clone copies the pointed-to fields, so no subscriber shares them with the
// publisher.
func clone(ev ChangeEvent) ChangeEvent {
	if ev.ResourceType != nil {
		r := *ev.ResourceType
		ev.ResourceType = &r
	}
	if ev.ResourceId != nil {
		id := *ev.ResourceId
		ev.ResourceId = &id
	}
	return ev
}

// Event is a published ChangeEvent with its event ID.
type Event struct {
	ID     uint64
	Change ChangeEvent
}

// IDString is the SSE id field: the ID in decimal.
func (e Event) IDString() string { return strconv.FormatUint(e.ID, 10) }

// Identity is what an Audience is evaluated against: the subscriber's user,
// session and current administrator flag.
type Identity struct {
	UserID    uuid.UUID
	SessionID uuid.UUID
	Admin     bool
}

// Audience decides which subscribers receive an event. Admits is called
// under the hub's lock, at delivery and at replay, with the subscriber's
// current identity; it must be fast and must not do I/O or call the hub.
type Audience interface {
	Admits(Identity) bool
}

// AudienceFunc adapts a function to Audience.
type AudienceFunc func(Identity) bool

// Admits calls f.
func (f AudienceFunc) Admits(who Identity) bool { return f(who) }

// Administrators admits administrators only.
func Administrators() Audience {
	return AudienceFunc(func(who Identity) bool { return who.Admin })
}

// SelfOrAdmin admits the given user and administrators (the self_or_admin
// rule of the contract).
func SelfOrAdmin(userID uuid.UUID) Audience {
	return AudienceFunc(func(who Identity) bool { return who.Admin || who.UserID == userID })
}

// OnlyUser admits the given user only, not administrators.
func OnlyUser(userID uuid.UUID) Audience {
	return AudienceFunc(func(who Identity) bool { return who.UserID == userID })
}

// SignedIn admits every subscriber (every stream belongs to a signed-in
// session).
func SignedIn() Audience {
	return AudienceFunc(func(Identity) bool { return true })
}

// UsersOrAdmins admits the given users and administrators. It is the
// rights-based audience of items such as speakers: the publisher passes the
// users holding the right, read from the database before publishing
// (audience.Speaker), because Admits must do no I/O; the
// administrator flag is the subscriber's current one at delivery. The users
// are copied into a set, so Admits costs one map lookup.
func UsersOrAdmins(userIDs ...uuid.UUID) Audience {
	set := make(map[uuid.UUID]struct{}, len(userIDs))
	for _, id := range userIDs {
		set[id] = struct{}{}
	}
	return AudienceFunc(func(who Identity) bool {
		if who.Admin {
			return true
		}
		_, ok := set[who.UserID]
		return ok
	})
}

// AnyOf admits a subscriber that any of the audiences admits.
func AnyOf(audiences ...Audience) Audience {
	return AudienceFunc(func(who Identity) bool {
		for _, a := range audiences {
			if a != nil && a.Admits(who) {
				return true
			}
		}
		return false
	})
}
