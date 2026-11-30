package facades

import (
	"github.com/goravel/framework/foundation"
	foundationmock "github.com/goravel/framework/mocks/foundation"
	"github.com/gorazana/tenancy/database/storage"
	"github.com/gorazana/tenancy/providers"
	"testing"
)

func TestManagerResolvesTypedBinding(t *testing.T) {
	app := foundationmock.NewApplication(t)
	previous := foundation.App
	foundation.App = app
	t.Cleanup(func() { foundation.App = previous })
	want := &storage.Manager{}
	app.On("Make", providers.ManagerBinding).Return(want, nil).Once()
	got, err := Manager()
	if err != nil || got != want {
		t.Fatalf("wrong resolved service: %T, %v", got, err)
	}
	app.On("Make", providers.ManagerBinding).Return(struct{}{}, nil).Once()
	if got, err := Manager(); err == nil || got != nil {
		t.Fatalf("accepted incompatible service: %v %v", got, err)
	}
}
