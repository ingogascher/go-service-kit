package overview_test

import (
	"testing"

	"github.com/ingogascher/go-service-kit/overview"
)

// liveFixture is a service whose route table lies only in its command (cmd/livesvc), with a route for admin.
const liveFixture = "livesvc"

// 023 TC-013 — the overview of a Go service lists the route table in its command (S-009).
func TestTC023_013_RouteTableInTheCommand(t *testing.T) {
	// given: a service whose route table lies only in cmd/livesvc, with GET /live/events for admin
	root := fixture(t, liveFixture)

	// when
	generate(t, root, overview.Service)

	// then
	routes := section(read(t, root, readme), "Wege")
	if len(linesWith(routes, "| GET | /live/events | admin |")) != 1 {
		t.Errorf("no route GET /live/events with the role admin in:\n%s", routes)
	}
}
