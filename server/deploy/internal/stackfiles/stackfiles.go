// Package stackfiles names the files the local-stack tools write into a
// secrets folder, so stackinit -remove (task staging:reset) deletes exactly
// what stackinit, stackadmin and stackseed wrote there and nothing else.
package stackfiles

// The credential files of the stack's first administrator, written by
// stackadmin (task staging:up) next to stackinit's secrets in .staging/.
const (
	AdminUsernameFile = "admin-username"
	AdminPasswordFile = "admin-password"
)

// SeededFile is the marker stackseed writes after it filled the staging
// database with test data (task staging:up), so a rerun seeds nothing.
const SeededFile = "seeded"
