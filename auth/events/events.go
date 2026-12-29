// Package events holds the events of the auth service as the module ships them: schema, examples and counterexamples
// of each event (events/<name>.schema.json, <name>.example*.json, <name>.counterexample-<reason>.json, as in the
// registry of a contract repository). The command contracts sync writes them into the registry of a project.
package events

import "embed"

// UserChanged is the event about a created, changed, deactivated or reactivated user.
const UserChanged = "auth.user_changed.v1"

// UserDeleted is the event about a user deleted for good.
const UserDeleted = "auth.user_deleted.v1"

// Names are the events of the module.
var Names = []string{UserChanged, UserDeleted}

// Files are the files of the events, at the root.
//
//go:embed *.json
var Files embed.FS
