package overview_test

import (
	"strings"
	"testing"
)

// 014 TC-008 (ersetzt 050 TC-009, the example of the events) — the overview of an auth service names its events only at
// the slices that send them (S-003).
func TestTC014_008_EventsOnlyWhereTheyAreSent(t *testing.T) {
	// given: an auth service of the module
	root := fixture(t, authsvcFixture)
	withModuleSource(t, root)

	// when: the overview is generated
	generateWith(t, root, authSchema)

	// then
	page := read(t, root, readme)
	for slice, want := range map[string]string{
		"jwks": "keine", "login": "keine", "logout": "keine", "me": "keine", "password": "keine", "refresh": "keine",
		"testusers": "`auth.user_changed.v1` (gesendet)", "usermanagement": "`auth.user_changed.v1` (gesendet), `auth.user_deleted.v1` (gesendet)",
	} {
		block := details(page, "<b>"+slice+"</b>")
		if !strings.Contains(block, "**Events:** "+want+"\n") {
			t.Errorf("slice %s, want the events %s:\n%s", slice, want, block)
		}
	}
}
