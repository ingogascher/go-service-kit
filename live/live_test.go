package live_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ingogascher/go-service-kit/live"
	"github.com/ingogascher/go-service-kit/messaging"
	"github.com/ingogascher/go-service-kit/tokencheck"
)

// 019 TC-001 — the hub is set up only with live events that name roles of the role set (S-003).
func TestTC019_001_StartCheckOfTheLiveEvents(t *testing.T) {
	cases := []struct {
		name      string
		events    live.Events
		wantNamed string // "": set up
	}{
		{"a.b.v1 → admin", live.Events{eventAB: {tokencheck.RoleAdmin}}, ""},
		{"a.b.v1 → admin, user", live.Events{eventAB: {tokencheck.RoleAdmin, tokencheck.RoleUser}}, ""},
		{"a.b.v1 → no role", live.Events{eventAB: nil}, eventAB},
		{"a.b.v1 → chef", live.Events{eventAB: {"chef"}}, "chef"},
		{"no live event", live.Events{}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the role set of tokentest (admin, user, guest); the live events of the case
			cfg := live.Config{Events: tc.events, Roles: tokencheck.AllRoles}

			// when
			hub, err := live.New(cfg)

			// then
			if tc.wantNamed == "" && (err != nil || hub == nil) {
				t.Fatalf("not set up: %v; want set up", err)
			}
			if tc.wantNamed != "" && (err == nil || !strings.Contains(err.Error(), tc.wantNamed)) {
				t.Fatalf("error %v; want one naming %q", err, tc.wantNamed)
			}
		})
	}
}

// 019 TC-003 — a live event goes within 1 s as one message (type = the subscribed event, data = body) to the open
// channels of its roles — the type its sender gave it decides neither; a body that is no JSON is unreadable; an event
// from before the start reaches no channel (S-005, S-006, S-007).
func TestTC019_003_DeliveryOfALiveEvent(t *testing.T) { //nolint:gocyclo // one table of cases, each with its own check
	both := []tokencheck.Role{tokencheck.RoleAdmin, tokencheck.RoleUser}
	cases := []struct {
		name           string
		body           string
		sentAs         string // the type the sender gave the delivery
		occurred       time.Time
		open           []tokencheck.Role
		wantAdmin      int    // messages the admin channel gets
		wantJSON       string // "": data equal to the body; else data equal as JSON to it, no line outside data:
		wantUnreadable bool
	}{
		{"JSON, 12:00:00, admin and user open", `{"x":1}`, eventAB, noon, both, 1, "", false},
		{"JSON, 12:00:00, no channel open", `{"x":1}`, eventAB, noon, nil, 0, "", false},
		{"no JSON, 12:00:00, admin open", `kein json`, eventAB, noon, []tokencheck.Role{tokencheck.RoleAdmin}, 0, "", true},
		{"JSON with a single CR in its white space, 12:00:00, admin open", "{\"x\":\r1}", eventAB, noon, []tokencheck.Role{tokencheck.RoleAdmin}, 1, `{"x":1}`, false},
		{"JSON sent as c.d.v1, 12:00:00, admin and user open", `{"x":1}`, eventCD, noon, both, 1, "", false},
		{"JSON, 11:59:59, admin open", `{"x":1}`, eventAB, noon.Add(-time.Second), []tokencheck.Role{tokencheck.RoleAdmin}, 0, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: live events a.b.v1 → admin and c.d.v1 → user; the hub started at 12:00:00; the open channels of
			// the case (each has its keep-alive)
			clock := newClock(noon)
			v := verifier(t, clock)
			hub := newHub(t, clock, live.Events{eventAB: {tokencheck.RoleAdmin}, eventCD: {tokencheck.RoleUser}})
			channels := map[tokencheck.Role]*channel{}
			for _, role := range tc.open {
				channels[role] = open(t, hub, v, tokenOf(clock, role, 30*time.Minute))
				channels[role].waitFrames(1, wait)
			}

			// when: the delivery arrives on the subscription of a.b.v1
			err := deliverOn(hub, eventAB, delivery(tc.sentAs, tc.body, tc.occurred))

			// then
			if tc.wantUnreadable && !errors.Is(err, messaging.ErrUnreadable) {
				t.Errorf("result %v; want unreadable", err)
			}
			if !tc.wantUnreadable && err != nil {
				t.Errorf("result %v; want processed", err)
			}
			if admin := channels[tokencheck.RoleAdmin]; admin != nil {
				admin.waitMessages(tc.wantAdmin, wait)
				time.Sleep(quiet)
				got := messages(admin.received())
				if len(got) != tc.wantAdmin {
					t.Fatalf("admin got %d messages %v; want %d", len(got), got, tc.wantAdmin)
				}
				if tc.wantAdmin == 1 && tc.wantJSON == "" && (got[0].event != eventAB || got[0].data != tc.body) {
					t.Errorf("message %+v; want type %s, data %s", got[0], eventAB, tc.body)
				}
				if tc.wantAdmin == 1 && tc.wantJSON != "" && (!jsonEqual(got[0].data, tc.wantJSON) || got[0].other != 0) {
					t.Errorf("message %+v; want data equal as JSON to %s and no line outside data:", got[0], tc.wantJSON)
				}
			}
			if user := channels[tokencheck.RoleUser]; user != nil {
				time.Sleep(quiet)
				if got := messages(user.received()); len(got) != 0 {
					t.Errorf("user got %v; want no message", got)
				}
			}
		})
	}
}

// jsonEqual tells whether both texts are JSON with the same value.
func jsonEqual(a, b string) bool {
	var va, vb any
	if json.Unmarshal([]byte(a), &va) != nil || json.Unmarshal([]byte(b), &vb) != nil {
		return false
	}
	return reflect.DeepEqual(va, vb)
}

// 019 TC-004 — a keep-alive comes right after opening and at the latest every 25 s without a message; keep-alives are
// comments, no messages (S-008).
func TestTC019_004_KeepAlive(t *testing.T) {
	// given: the clock of the hub; a live channel (admin) just opened
	clock := newClock(noon)
	v := verifier(t, clock)
	hub := newHub(t, clock, live.Events{eventAB: {tokencheck.RoleAdmin}})
	c := open(t, hub, v, tokenOf(clock, tokencheck.RoleAdmin, 30*time.Minute))

	// when: the clock runs 25 s without a message, then a message comes, then it runs 24 s
	atOpen := c.waitFrames(1, wait)
	clock.Advance(25 * time.Second)
	after25s := c.waitFrames(len(atOpen)+1, wait)
	_ = deliver(hub, delivery(eventAB, `{"x":1}`, noon))
	afterMessage := c.waitFrames(len(after25s)+1, wait)
	clock.Advance(24 * time.Second)
	time.Sleep(quiet)
	after24s := c.received()

	// then
	if len(atOpen) != 1 || comments(atOpen) != 1 {
		t.Fatalf("right after opening %v; want one keep-alive comment", atOpen)
	}
	if comments(after25s) != 2 || len(messages(after25s)) != 0 {
		t.Fatalf("after 25 s %v; want a second keep-alive comment and no message", after25s)
	}
	if len(messages(afterMessage)) != 1 {
		t.Fatalf("after the message %v; want it", afterMessage)
	}
	if comments(after24s) != 2 {
		t.Fatalf("24 s after the message %v; want no further keep-alive", after24s)
	}
}

// 019 TC-005 — a live channel ends when the token it was opened with expires, also while its writer hangs on a
// connection that takes nothing more (S-009).
func TestTC019_005_EndsWhenTheTokenExpires(t *testing.T) {
	cases := []struct {
		name    string
		blocked bool
	}{
		{"writer takes", false},
		{"writer blocked (takes nothing more)", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the clock of the hub; a live channel opened with a valid token that expires in 60 s; its writer
			// as in the case
			clock := newClock(noon)
			v := verifier(t, clock)
			hub := newHub(t, clock, live.Events{eventAB: {tokencheck.RoleAdmin}})
			c := open(t, hub, v, tokenOf(clock, tokencheck.RoleAdmin, 60*time.Second))
			c.waitFrames(1, wait)
			if tc.blocked {
				c.block()
			}

			// when: the clock runs to 59 s, then to 60 s
			clock.Advance(59 * time.Second)
			endedAt59 := c.ended(quiet)
			clock.Advance(time.Second)
			endedAt60 := c.ended(wait)

			// then
			if endedAt59 {
				t.Fatal("the channel ended at 59 s; want it open")
			}
			if !endedAt60 {
				t.Fatal("the channel is still open at 60 s; want it ended")
			}
			if status := c.answer(); status != 200 {
				t.Fatalf("answer %d; want 200 (completed without an error status)", status)
			}
		})
	}
}

// 019 TC-006 — a channel whose connection takes nothing more ends with more than 64 pending messages; other channels
// stay (S-012).
func TestTC019_006_BacklogOfAChannel(t *testing.T) {
	// given: two admin channels; the writer of the first takes no message (blocked), the second takes all
	clock := newClock(noon)
	v := verifier(t, clock)
	hub := newHub(t, clock, live.Events{eventAB: {tokencheck.RoleAdmin}})
	first := open(t, hub, v, tokenOf(clock, tokencheck.RoleAdmin, 30*time.Minute))
	second := open(t, hub, v, tokenOf(clock, tokencheck.RoleAdmin, 30*time.Minute))
	first.waitFrames(1, wait)
	second.waitFrames(1, wait)
	first.block()

	// when: 64 deliveries, then a 65th (each one after the second channel got the one before)
	for i := 1; i <= 64; i++ {
		_ = deliver(hub, delivery(eventAB, `{"n":`+strconv.Itoa(i)+`}`, noon))
		second.waitMessages(i, wait)
	}
	firstEndedAt64 := first.ended(quiet)
	secondEndedAt64 := second.ended(0)
	_ = deliver(hub, delivery(eventAB, `{"n":65}`, noon))
	firstEndedAt65 := first.ended(wait)
	secondGot := second.waitMessages(65, wait)
	secondEndedAt65 := second.ended(0)

	// then
	if firstEndedAt64 || secondEndedAt64 {
		t.Fatalf("after 64: first ended %v, second ended %v; want both open", firstEndedAt64, secondEndedAt64)
	}
	if !firstEndedAt65 {
		t.Fatal("after the 65th the first channel is open; want it ended")
	}
	if secondEndedAt65 || len(secondGot) != 65 {
		t.Fatalf("after the 65th the second channel ended %v with %d messages; want open with all 65", secondEndedAt65, len(secondGot))
	}
}
