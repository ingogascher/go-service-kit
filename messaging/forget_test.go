package messaging_test

import (
	"slices"
	"testing"

	"gorm.io/gorm/clause"

	"github.com/ingogascher/go-service-kit/database/databasetest"
	"github.com/ingogascher/go-service-kit/messaging"
)

// 014 TC-002 — of the waiting events only those about the deleted person go; the others stay in their order and no
// longer name the person (S-002).
func TestTC014_002_ForgetAPersonInTheWaitingEvents(t *testing.T) {
	// given: four waiting events, two about anna, one of the others caused by her
	db := databasetest.Empty(t, databasetest.URL(t))
	if err := messaging.CreateOutboxTable(db); err != nil {
		t.Fatalf("given: %v", err)
	}
	outbox := messaging.NewOutbox(db, nil)
	anna, admin := messaging.User{ID: "anna", Role: "admin"}, messaging.User{ID: "admin", Role: "admin"}
	for _, e := range []messaging.Event{
		{ID: "1", Name: "about.gast", User: anna}, {ID: "2", Name: "about.anna", User: admin},
		{ID: "3", Name: "about.gast", User: admin}, {ID: "4", Name: "about.anna", User: anna},
	} {
		if err := outbox.Add(t.Context(), db, e); err != nil {
			t.Fatalf("given: %v", err)
		}
	}

	// when
	err := outbox.Forget(t.Context(), db, anna.ID, func(e messaging.Event) bool { return e.Name == "about.anna" })

	// then
	type waiting struct{ ID, Trace string }
	var left []waiting
	if err := db.Table(messaging.OutboxTable).Order(clause.OrderByColumn{Column: clause.Column{Name: "position"}}).Find(&left).Error; err != nil {
		t.Fatal(err)
	}
	want := []waiting{{"1", `{}`}, {"3", `{"x-user-id":"admin","x-user-role":"admin"}`}}
	if err != nil || !slices.Equal(left, want) {
		t.Errorf("waiting %v (%v), want %v", left, err, want)
	}
}
