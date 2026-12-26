package httpapi

import (
	"fmt"

	"github.com/KoenigLukas/motif/server/internal/contract/operations"
)

// Implemented operations, by operationId. Every other operation is refused
// by the router (see authorize). Each handler file registers its own
// operations from its init function, so handler files written in parallel
// never edit a shared list:
//
//	func init() { implementApp("login", "logout") }
//
// Client API handler files will do the same with
// implement(operations.Client, clientImplemented, ids).
var (
	appImplemented    = map[string]bool{}
	clientImplemented = map[string]bool{}
)

// implementApp marks App API operations as implemented. It panics at start
// on an operationId the contract does not have and on one registered twice.
func implementApp(ids ...string) { implement(operations.App, appImplemented, ids) }

func implement(api operations.API, set map[string]bool, ids []string) {
	for _, id := range ids {
		if _, ok := api.ByID(id); !ok {
			panic(fmt.Sprintf("httpapi: %s has no operation %q", api.Name, id))
		}
		if set[id] {
			panic(fmt.Sprintf("httpapi: operation %q registered twice", id))
		}
		set[id] = true
	}
}
