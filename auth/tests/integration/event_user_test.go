//go:build integration

package integration

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/ingogascher/go-service-kit/messaging"
	"github.com/ingogascher/go-service-kit/messaging/messagingtest"
	"github.com/ingogascher/go-service-kit/tokencheck"
	"github.com/ingogascher/go-service-kit/tokencheck/tokentest"

	"github.com/ingogascher/go-service-kit/auth/tests/support"
)

// 059 TC-003 — the event about a changed user names who changed him, its content the changed user (S-001, S-006).
func TestTC059_003_UserChangedNamesWhoChangedHim(t *testing.T) {
	// given: the auth service with admin and anna; a consumer records the deliveries of the user event
	b := messagingtest.FromEnv(t)
	b.Setup(t, templateRegistry(t, ""))
	logs, rec := &messagingtest.Logs{}, &messagingtest.Recorder{}
	messagingtest.Connect(t, b.Config(consumer, "", logs), logs).Subscribe(userChanged, rec.Handler(nil))
	a := support.Start(t, brokerEnv(b, "")...)
	token := adminToken(t, a)

	// when: admin deactivates anna
	w := a.Do(http.MethodPost, "/auth/users/"+tokentest.Anna.ID+"/deactivate", nil, token, "")

	// then
	if w.Code >= http.StatusBadRequest {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	messagingtest.Eventually(waitEvent, func() bool { return len(about(rec, tokentest.Anna.ID)) > 0 })
	deliveries := about(rec, tokentest.Anna.ID)
	if len(deliveries) != 1 {
		t.Fatalf("%d events about anna, want 1; log of the service:\n%s", len(deliveries), a.Logs.String())
	}
	want := messaging.User{ID: tokentest.Admin.ID, Role: tokencheck.RoleAdmin}
	if d := deliveries[0]; !d.HasUser || d.User != want {
		t.Errorf("caused by %+v (has a user: %t), want admin %+v", d.User, d.HasUser, want)
	}
	var content struct {
		Role   string `json:"role"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal(deliveries[0].Delivery.Body, &content); err != nil {
		t.Fatalf("content: %v", err)
	}
	if content.Role != tokentest.Anna.Role || content.Status != "deactivated" {
		t.Errorf("content %+v, want role and status of anna: user, deactivated", content)
	}
}
