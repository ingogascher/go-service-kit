package database_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"gorm.io/gorm"

	"github.com/ingogascher/go-service-kit/database"
	"github.com/ingogascher/go-service-kit/database/databasetest"
)

// book is the entity of the test, bookRow its table class.
type book struct {
	ID, Title string
	Lent      bool
}

type bookRow struct {
	ID    string `gorm:"primaryKey"`
	Title string `gorm:"not null"`
	Lent  bool   `gorm:"not null"`
}

func (bookRow) TableName() string { return "books" }

func newBooks(db *gorm.DB) database.Repository[book, bookRow, string] {
	return database.NewRepository[book, bookRow, string](db,
		func(b book) bookRow { return bookRow(b) }, func(r bookRow) book { return book(r) })
}

// storedBooks are the three books of the test in the order they are saved, not the one of their keys.
var storedBooks = []book{{"c", "Momo", true}, {"a", "Emil", true}, {"b", "Momo", false}}

// errAbort ends the transaction of a case.
var errAbort = errors.New("aborted")

// outcome is what a command of the base type answers.
type outcome struct {
	entities []book
	found    bool
	failed   bool
}

// one is the outcome of a command that looks for one entity.
func one(b book, found bool, err error) outcome {
	if !found {
		return outcome{failed: err != nil}
	}
	return outcome{entities: []book{b}, found: true, failed: err != nil}
}

// 050 TC-004 — the common commands of a repository come from the base type (S-006, S-007).
func TestTC050_004_CommonCommandsOfARepository(t *testing.T) {
	type books = database.Repository[book, bookRow, string]
	unchanged := []book{{"a", "Emil", true}, {"b", "Momo", false}, {"c", "Momo", true}}
	find := func(values map[string]any) func(context.Context, *gorm.DB, books) outcome {
		return func(ctx context.Context, _ *gorm.DB, r books) outcome { return one(r.ByValues(ctx, values)) }
	}
	save := func(b book) func(context.Context, *gorm.DB, books) outcome {
		return func(ctx context.Context, _ *gorm.DB, r books) outcome { return outcome{failed: r.Save(ctx, b) != nil} }
	}
	remove := func(key string) func(context.Context, *gorm.DB, books) outcome {
		return func(ctx context.Context, _ *gorm.DB, r books) outcome {
			found, err := r.Delete(ctx, key)
			return outcome{found: found, failed: err != nil}
		}
	}
	cases := []struct {
		name    string
		command func(ctx context.Context, db *gorm.DB, r books) outcome
		want    outcome
		after   []book // all books after the command
	}{
		{"by key", func(ctx context.Context, _ *gorm.DB, r books) outcome { return one(r.ByKey(ctx, "b")) },
			outcome{entities: []book{{"b", "Momo", false}}, found: true}, unchanged},
		{"by an unknown key", func(ctx context.Context, _ *gorm.DB, r books) outcome { return one(r.ByKey(ctx, "x")) }, outcome{}, unchanged},
		{"by values of one", find(map[string]any{"title": "Momo", "lent": false}),
			outcome{entities: []book{{"b", "Momo", false}}, found: true}, unchanged},
		{"by values of none", find(map[string]any{"title": "Krabat"}), outcome{}, unchanged},
		{"by values of two", find(map[string]any{"title": "Momo"}), outcome{failed: true}, unchanged},
		{"all", func(ctx context.Context, _ *gorm.DB, r books) outcome {
			all, err := r.All(ctx)
			return outcome{entities: all, failed: err != nil}
		}, outcome{entities: unchanged}, unchanged},
		{"save a new one", save(book{"d", "Krabat", false}), outcome{}, append(append([]book{}, unchanged...), book{"d", "Krabat", false})},
		{"save an existing one with a field set to false", save(book{"a", "Emil", false}), outcome{},
			[]book{{"a", "Emil", false}, {"b", "Momo", false}, {"c", "Momo", true}}},
		{"delete", remove("b"), outcome{found: true}, []book{{"a", "Emil", true}, {"c", "Momo", true}}},
		{"delete an unknown one", remove("x"), outcome{}, unchanged},
		{"save in a transaction that aborts", func(ctx context.Context, db *gorm.DB, _ books) outcome {
			err := db.Transaction(func(tx *gorm.DB) error {
				if err := newBooks(tx).Save(ctx, book{"d", "Krabat", false}); err != nil {
					return err
				}
				return errAbort
			})
			return outcome{failed: !errors.Is(err, errAbort)}
		}, outcome{}, unchanged},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: a repository with three books, not saved in the order of their keys, two with the same title
			db := databasetest.Empty(t, databasetest.URL(t))
			if err := db.Migrator().CreateTable(&bookRow{}); err != nil {
				t.Fatalf("given: %v", err)
			}
			repository := newBooks(db)
			for _, b := range storedBooks {
				if err := repository.Save(t.Context(), b); err != nil {
					t.Fatalf("given: %v", err)
				}
			}

			// when
			got := tc.command(t.Context(), db, repository)

			// then
			if got.found != tc.want.found || got.failed != tc.want.failed || !slices.Equal(got.entities, tc.want.entities) {
				t.Errorf("answer %+v, want %+v", got, tc.want)
			}
			after, err := repository.All(t.Context())
			if err != nil || !slices.Equal(after, tc.after) {
				t.Errorf("stored %+v (%v), want %+v", after, err, tc.after)
			}
		})
	}
}
