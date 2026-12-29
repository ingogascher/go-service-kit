package overview_test

import (
	"strings"
	"testing"
)

// 050 TC-009 — the overview of an auth service names its event only at the slices that send it (S-012).
func TestTC050_009_EventOnlyWhereItIsSent(t *testing.T) {
	// given: an auth service of the module
	root := fixture(t, authsvcFixture)
	withModuleSource(t, root)

	// when: the overview is generated
	generateWith(t, root, authSchema)

	// then
	page := read(t, root, readme)
	for slice, want := range map[string]string{
		"jwks": "keine", "login": "keine", "logout": "keine", "me": "keine", "password": "keine", "refresh": "keine",
		"testusers": "`auth.user_changed.v1` (gesendet)", "usermanagement": "`auth.user_changed.v1` (gesendet)",
	} {
		block := details(page, "<b>"+slice+"</b>")
		if !strings.Contains(block, "**Events:** "+want+"\n") {
			t.Errorf("slice %s, want the events %s:\n%s", slice, want, block)
		}
	}
}
