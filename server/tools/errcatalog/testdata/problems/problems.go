// Package problems is the fixture of TestSentProblems: one way each of
// storing a problem value in a carrier.
package problems

// Wire is a carrier with JSON names, like the generated ErrorDetails item.
type Wire struct {
	Field   string `json:"field"`
	Problem string `json:"problem"`
}

// Inner is a carrier without JSON names, like the server's FieldProblem.
type Inner struct {
	Field, Problem string
}

// Kind is a named string type whose constants a conversion sends.
type Kind string

const (
	KindNone  Kind = ""
	KindShort Kind = "too_short"
	KindLong  Kind = "too_long"
)

const required = "required"

// Other has a Problem field but no Field: not a carrier.
type Other struct{ Problem string }

func Send(k Kind, dynamic string) []any {
	w := Wire{Field: "/a", Problem: "literal"}
	w.Problem = required
	in := Inner{Field: "/b", Problem: string(k)}
	w.Problem = in.Problem // a copy between carriers
	bad := Inner{Field: "/c", Problem: dynamic}
	return []any{w, in, bad, Other{Problem: dynamic}}
}
