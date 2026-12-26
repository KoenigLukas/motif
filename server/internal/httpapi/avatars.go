package httpapi

import "slices"

// avatar is one image of the built-in avatar set (D-105, D-108): its key,
// stored in users.avatar, and its English accessible name (NFR-APP-002).
type avatar struct {
	key, label string
}

// avatars is the built-in avatar set in display order. It is fixed by the
// server release: listAvatars lists it and updateMe accepts only its keys,
// so the set can change without a contract change. A stored key that has left
// the set stays until the user picks another; the web interface then draws the
// general mark of a person. It draws one animal per key. Keys match ^[a-z0-9-]{1,32}$ (the contract's
// Avatar pattern and the CHECK constraint of users.avatar), labels are at
// most 100 characters; TestAvatarSet checks both.
var avatars = []avatar{
	{"cat", "Cat"},
	{"dog", "Dog"},
	{"fox", "Fox"},
	{"bear", "Bear"},
	{"panda", "Panda"},
	{"rabbit", "Rabbit"},
	{"owl", "Owl"},
	{"penguin", "Penguin"},
	{"frog", "Frog"},
	{"koala", "Koala"},
}

// isAvatarKey reports whether key belongs to the built-in avatar set.
func isAvatarKey(key string) bool {
	return slices.ContainsFunc(avatars, func(a avatar) bool { return a.key == key })
}
