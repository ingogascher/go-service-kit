package database_test

import (
	"testing"

	"github.com/ingogascher/go-service-kit/database/databasetest"
)

// Without values ByValues is an error, also when there is only one entity it could find (014 E-10).
func TestByValuesWithoutValues(t *testing.T) {
	// given: a repository with one book
	db := databasetest.Empty(t, databasetest.URL(t))
	if err := db.Migrator().CreateTable(&bookRow{}); err != nil {
		t.Fatalf("given: %v", err)
	}
	repository := newBooks(db)
	if err := repository.Save(t.Context(), storedBooks[0]); err != nil {
		t.Fatalf("given: %v", err)
	}

	// when
	b, found, err := repository.ByValues(t.Context(), nil)

	// then
	if err == nil || found {
		t.Errorf("answer %+v, found %t, error %v, want an error", b, found, err)
	}
}
