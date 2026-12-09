package storage

import (
	"testing"

	"github.com/gorazana/core/kernel/errs"
)

func TestStoreOfAnswersOnlyRegisteredConnections(t *testing.T) {
	f := newFixture(t)
	for _, name := range []string{"shared", "isolated"} {
		store, err := f.manager.StoreOf(t.Context(), name)
		if err != nil || store.Connection != name || store.Prefix != f.config.GetString("database.connections."+name+".prefix") {
			t.Fatalf("StoreOf(%s) = %+v, %v", name, store, err)
		}
	}
	for _, name := range []string{"", "file:/arbitrary/database", "unregistered"} {
		if _, err := f.manager.StoreOf(t.Context(), name); errs.KindOf(err) != errs.Unavailable {
			t.Errorf("StoreOf(%q) error = %v; want Unavailable", name, err)
		}
	}
}
