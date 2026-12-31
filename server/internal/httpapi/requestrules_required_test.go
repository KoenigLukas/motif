package httpapi

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"

	"github.com/KoenigLukas/motif/server/internal/config"
	"github.com/KoenigLukas/motif/server/internal/contract/appapi"
	"github.com/KoenigLukas/motif/server/internal/contract/operations"
	"github.com/KoenigLukas/motif/server/internal/contracttest"
)

// The rule must never refuse a body the contract accepts. For every
// operation's JSON request body it walks the schema and the generated Go
// type together and checks what missingMember derives from the Go type:
//
//   - a member it treats as required is in the schema's required list;
//   - a required member, array item or map value whose null it refuses is
//     not nullable;
//   - it refuses an empty object exactly for the types whose schema has
//     minProperties >= 1 (minPropertiesBodies), not for bodies that only
//     have writeOnly required members.
//
// It also checks that the walk saw required members at all, so a change of
// oapi-codegen's tagging cannot make it pass vacuously.
//
// Verifies: app-api.yaml request rules (required members), CON-SYS-001
func TestRequiredMembersMatchTheContract(t *testing.T) {
	c := contracttest.Load(t, "app-api.yaml").OpenAPI()
	types := jsonBodyTypes(reflect.TypeFor[appapi.StrictServerInterface]())
	required := 0
	var seen []string
	withMinProps := map[reflect.Type]bool{}
	for path, item := range c.Paths.Map() {
		for method, op := range item.Operations() {
			if op.RequestBody == nil || op.RequestBody.Value == nil {
				continue
			}
			media := op.RequestBody.Value.Content.Get("application/json")
			if media == nil || media.Schema == nil {
				continue
			}
			o, ok := operations.App.ByID(op.OperationID)
			if !ok {
				t.Fatalf("%s %s: operation %q not in the operation table", method, path, op.OperationID)
			}
			gt, ok := types[o.Handler]
			if !ok {
				t.Errorf("%s: no Go body type", op.OperationID)
				continue
			}
			w := &schemaWalk{t: t, op: op.OperationID, minProps: withMinProps}
			w.walk(media.Schema.Value, gt, "")
			required += w.required
			if w.required > 0 {
				seen = append(seen, op.OperationID)
			}
		}
	}
	if required == 0 || !slices.Contains(seen, "setAdministratorStatus") {
		t.Errorf("required members seen: %d in %v; want some, setAdministratorStatus among them", required, seen)
	}
	for typ := range withMinProps {
		if !minPropertiesBodies[typ] {
			t.Errorf("%v has minProperties in the contract but is not in minPropertiesBodies", typ)
		}
	}
	for typ := range minPropertiesBodies {
		if !withMinProps[typ] {
			t.Errorf("%v is in minPropertiesBodies but no request schema with minProperties uses it", typ)
		}
	}
}

type schemaWalk struct {
	t        *testing.T
	op       string
	required int
	minProps map[reflect.Type]bool // struct types whose schema has minProperties
}

// merged returns the properties, required list and minProperties of s and
// its allOf parts. A nullable object (oneOf the object and null, such as the
// place of setRoomPlaces) counts as the object.
func merged(s *openapi3.Schema) (map[string]*openapi3.Schema, []string, uint64) {
	props := map[string]*openapi3.Schema{}
	var req []string
	if len(s.OneOf) == 2 && s.OneOf[1].Value.Type.Is("null") {
		return merged(s.OneOf[0].Value)
	}
	minProps := s.MinProps
	for name, p := range s.Properties {
		props[name] = p.Value
	}
	req = append(req, s.Required...)
	for _, part := range s.AllOf {
		p, r, m := merged(part.Value)
		for k, v := range p {
			props[k] = v
		}
		req = append(req, r...)
		minProps = max(minProps, m)
	}
	return props, req, minProps
}

func nullable(s *openapi3.Schema) bool {
	return s.Nullable || (s.Type != nil && s.Type.Includes("null"))
}

func (w *schemaWalk) walk(s *openapi3.Schema, t reflect.Type, at string) {
	if s == nil {
		return
	}
	t = deref(t)
	if decodesItself(t) {
		return
	}
	switch t.Kind() {
	case reflect.Struct:
		props, req, minProps := merged(s)
		members := jsonMembers(t)
		// The empty-object rule mirrors minProperties exactly: a type with
		// minProperties is listed, and a listed type has it. A body whose
		// required members are all writeOnly has no Go-required member but
		// must not get the rule's answer either (its handler names them).
		if minProps >= 1 && len(members) > 0 {
			w.minProps[t] = true
		}
		if minPropertiesBodies[t] && minProps < 1 {
			w.t.Errorf("%s: %s refuses an empty object but the schema has no minProperties", w.op, at)
		}
		for _, m := range members {
			if !m.required {
				continue
			}
			w.required++
			if !slices.Contains(req, m.name) {
				w.t.Errorf("%s: %s/%s is required in Go but not in the schema", w.op, at, m.name)
			}
			if p := props[m.name]; p != nil && nullIsZero(m.typ) && nullable(p) {
				w.t.Errorf("%s: %s/%s refuses null but the schema allows it", w.op, at, m.name)
			}
		}
		for _, m := range members {
			w.walk(props[m.name], m.typ, at+"/"+m.name)
		}
	case reflect.Slice, reflect.Array:
		if s.Items != nil {
			if nullIsZero(t.Elem()) && nullable(s.Items.Value) {
				w.t.Errorf("%s: %s refuses null items but the schema allows them", w.op, at)
			}
			w.walk(s.Items.Value, t.Elem(), at+"/0")
		}
	case reflect.Map:
		if s.AdditionalProperties.Schema != nil {
			if nullIsZero(t.Elem()) && nullable(s.AdditionalProperties.Schema.Value) {
				w.t.Errorf("%s: %s refuses null values but the schema allows them", w.op, at)
			}
			w.walk(s.AdditionalProperties.Schema.Value, t.Elem(), at+"/*")
		}
	default:
	}
}

// newRulesFixture serves the real handlers without a database, with the fake
// sessions of newFixture: the request rules answer before any handler
// would need the database.
func newRulesFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{clock: newTestClock()}
	keyed := testKeyed(t)
	now := f.clock.Now()
	f.sessions = &fakeSessions{byHMAC: map[string]Session{
		string(keyed.Sum(aliceAccess)): {ID: aliceSessionID, UserID: aliceID, AccessExpiresAt: now.Add(15 * time.Minute)},
		string(keyed.Sum(adminAccess)): {ID: adminSessionID, UserID: adminID, AccessExpiresAt: now.Add(15 * time.Minute), IsAdmin: true},
	}}
	f.handler = NewBrowser(BrowserOptions{
		DB: fakePinger{}, Sessions: f.sessions, Keyed: keyed, Origin: testOrigin,
		Requests: config.Requests{}, Now: f.clock.Now, Logger: discard(),
	})
	f.srv, f.c = tlsServer(t, f.handler, "app-api.yaml", nil)
	f.loose = newClient(t, f.srv, "")
	f.loose.Transport = contracttest.Load(t, "app-api.yaml").Transport(t, f.loose.Transport, contracttest.Answers)
	return f
}
