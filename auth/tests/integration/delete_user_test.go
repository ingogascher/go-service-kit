package integration

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/ingogascher/go-service-kit/auth/events"
	"github.com/ingogascher/go-service-kit/auth/tests/support"
	"github.com/ingogascher/go-service-kit/contracttest"
	"github.com/ingogascher/go-service-kit/tokencheck"
	"github.com/ingogascher/go-service-kit/tokencheck/tokentest"
)

// 014 TC-001 — who can delete whom (S-001, S-003, S-004).
func TestTC014_001_WhoCanDeleteWhom(t *testing.T) {
	cases := []struct {
		name       string
		caller     string // admin or anna
		target     string
		wantStatus int
		wantError  string
	}{
		{"admin deletes anna", "admin", tokentest.Anna.ID, http.StatusNoContent, ""},
		{"admin deletes an unknown ID", "admin", unknownID, http.StatusNotFound, "not_found"},
		{"anna deletes gast", "anna", tokentest.Gast.ID, http.StatusForbidden, "forbidden"},
		{"admin deletes himself as the last active admin", "admin", tokentest.Admin.ID, http.StatusConflict, "last_admin"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the standard users
			a := support.Start(t)
			token := callerToken(t, a, tc.caller, []string{support.StandardToken()})
			before := usersSnapshot(t, a)

			// when
			w := a.Do(http.MethodDelete, "/auth/users/"+tc.target, nil, token, "")

			// then
			if w.Code != tc.wantStatus {
				t.Fatalf("status %d %s, want %d", w.Code, w.Body, tc.wantStatus)
			}
			if tc.wantStatus != http.StatusNoContent {
				if got := support.Body(t, w)["error"]; got != tc.wantError {
					t.Errorf("error %v, want %s", got, tc.wantError)
				}
				if after := usersSnapshot(t, a); after != before {
					t.Errorf("users changed:\nbefore\n%s\nafter\n%s", before, after)
				}
				if stored := a.StoredEvents(t); len(stored) != 0 {
					t.Errorf("events %+v, want none", stored)
				}
				return
			}
			if _, listed := listUsers(t, a)[tc.target]; listed {
				t.Error("the deleted account is still in the list")
			}
			if want := (wantLine{"auth.user_deleted", tokentest.Admin.ID, "success", tc.target, ""}); !findLine(logLines(t, a), want) {
				t.Errorf("no log line %+v in\n%s", want, a.Logs)
			}
			if strings.Contains(strings.ToLower(a.Logs.String()), tokentest.Anna.Name) {
				t.Errorf("the log names anna:\n%s", a.Logs)
			}
		})
	}
}

// 014 TC-002 — what remains after deleting (S-002, S-003).
func TestTC014_002_WhatRemainsAfterDeleting(t *testing.T) {
	// given: anna is signed in, RabbitMQ is not reachable (support.BaseEnv); an event about her and one she caused as
	// admin still wait
	schema := contracttest.LoadEventFS(t, events.Files, events.UserDeleted)
	a := support.Start(t)
	admin := adminToken(t, a)
	anna := tokentest.Anna
	anna.Role = string(tokencheck.RoleAdmin)
	changeRole(t, a, admin, anna.ID, anna.Role)
	changeRole(t, a, support.Token(anna, tokentest.AnnaSession, 0), tokentest.Gast.ID, "user")

	// when
	w := a.Do(http.MethodDelete, "/auth/users/"+anna.ID, nil, admin, "")

	// then
	if w.Code != http.StatusNoContent {
		t.Fatalf("status %d %s, want 204", w.Code, w.Body)
	}
	var messages []string
	for _, e := range a.StoredEvents(t) {
		if e.Name == events.UserDeleted {
			messages = append(messages, e.Body)
		}
	}
	if len(messages) != 1 {
		t.Fatalf("%d waiting messages %s, want 1", len(messages), events.UserDeleted)
	}
	var message struct {
		UserID string `json:"user_id"`
	}
	if err := json.Unmarshal([]byte(messages[0]), &message); err != nil || message.UserID != anna.ID {
		t.Errorf("message %s (%v), want one about %s", messages[0], err, anna.ID)
	}
	if err := schema.Valid([]byte(messages[0])); err != nil {
		t.Errorf("message %s does not follow the schema: %v", messages[0], err)
	}
	rest := strings.Replace(databaseDump(t, a), messages[0], "", 1)
	for _, trace := range []string{anna.ID, anna.Name} {
		if strings.Contains(rest, trace) {
			t.Errorf("the database still contains %s:\n%s", trace, rest)
		}
	}
}

// changeRole changes the role of the user with the token of an admin.
func changeRole(t *testing.T, a *support.App, token, id, role string) {
	t.Helper()
	if w := a.Do(http.MethodPost, "/auth/users/"+id+"/role", map[string]string{"role": role}, token, ""); w.Code != http.StatusOK {
		t.Fatalf("given: role of %s: status %d", id, w.Code)
	}
}

// 014 TC-003 — who am I after a change of the account (S-005).
func TestTC014_003_WhoAmIAfterAChange(t *testing.T) {
	account := "/auth/users/" + tokentest.Anna.ID
	cases := []struct {
		name, method, path string
		body               any
	}{
		{"account deleted", http.MethodDelete, account, nil},
		{"password reset by the admin", http.MethodPost, account + "/password", map[string]string{"password": newSecret}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: anna has a valid token, then the admin changes her account
			a := support.Start(t)
			if w := a.Do(tc.method, tc.path, tc.body, adminToken(t, a), ""); !ok(w.Code) {
				t.Errorf("given: status %d", w.Code)
			}

			// when
			w := a.Do(http.MethodGet, "/auth/me", nil, support.StandardToken(), "")

			// then
			if w.Code != http.StatusUnauthorized {
				t.Errorf("status %d, want 401", w.Code)
			}
		})
	}
}
