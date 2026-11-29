package usecases

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/gorazana/tenancy/domain"
)

type fakeRegistry struct{ databases []domain.Database }

func (f *fakeRegistry) Databases(context.Context) ([]domain.Database, error) { return f.databases, nil }
func (f *fakeRegistry) DatabaseByConnection(_ context.Context, connection string) (domain.Database, error) {
	for _, database := range f.databases {
		if database.Connection == connection {
			return database, nil
		}
	}
	return domain.Database{}, domain.ErrNotFound
}
func (f *fakeRegistry) AddDatabase(_ context.Context, d domain.Database) error {
	f.databases = append(f.databases, d)
	return nil
}
func (f *fakeRegistry) RemoveDatabase(_ context.Context, id string) error {
	for i, d := range f.databases {
		if d.ID == id {
			f.databases = append(f.databases[:i], f.databases[i+1:]...)
		}
	}
	return nil
}

type fakeProvisioner struct {
	down      map[string]bool
	repointed bool
	created   []string
	dropped   []string
}

func (f *fakeProvisioner) Create(_ context.Context, id string, server domain.DatabaseServer) (domain.Database, error) {
	f.created = append(f.created, server.Key)
	return domain.Database{ID: id, Server: server.Key, Connection: domain.DatabaseConnection(id), Engine: "PostgreSQL", Location: domain.DatabaseConnection(id)}, nil
}
func (f *fakeProvisioner) Available(server domain.DatabaseServer) bool { return !f.down[server.Key] }
func (f *fakeProvisioner) Probe(_ context.Context, d domain.Database) (string, error) {
	if f.down[d.Server] {
		return "", domain.ErrServerMissing
	}
	if f.repointed {
		return "someone-else", nil
	}
	return d.Connection, nil // the fake's identity token is the connection name
}
func (f *fakeProvisioner) Register(domain.Database) error { return nil }
func (f *fakeProvisioner) Drop(_ context.Context, d domain.Database) error {
	f.dropped = append(f.dropped, d.ID)
	return nil
}

type fakeTenants struct{ tenants map[uint]*domain.Tenant }

func (f *fakeTenants) Get(_ context.Context, id uint) (*domain.Tenant, error) {
	copy := *f.tenants[id]
	return &copy, nil
}
func (f *fakeTenants) Execute(_ context.Context, id uint, target string) error {
	f.tenants[id].Connection = target
	return nil
}
func (f *fakeTenants) IdentityOwner(_ context.Context, identity string) (uint, error) {
	for id, t := range f.tenants {
		if t.Connection == identity {
			return id, nil
		}
	}
	return 0, nil
}
func (f *fakeTenants) DatabaseOwners(context.Context) (map[string]uint, error) {
	owners := map[string]uint{}
	for id, t := range f.tenants {
		owners[t.Connection] = id
	}
	return owners, nil
}

type fakeTiers map[string]string

func (f fakeTiers) TierServers(context.Context) (map[string]string, error) { return f, nil }
func (f fakeTiers) SetTierServer(_ context.Context, code, server string) error {
	f[code] = server
	return nil
}

func TestDatabasesPlaceByTierWithOverrideAndDeleteOnRelease(t *testing.T) {
	ctx := context.Background()
	tenants := &fakeTenants{tenants: map[uint]*domain.Tenant{1: {ID: 1, TierCode: "premium", Connection: "shared"}, 2: {ID: 2, TierCode: "standard", Connection: "shared"}}}
	registry, provisioner := &fakeRegistry{}, &fakeProvisioner{down: map[string]bool{"offline": true}}
	databases := NewDatabases(registry, provisioner, tenants, tenants, tenants, nil, "shared")
	databases.SetServers([]domain.DatabaseServer{{Key: "main", Label: "Main server"}, {Key: "premium", Label: "Premium server"}, {Key: "offline", Label: "Offline"}}, fakeTiers{"premium": "premium"})

	if got := len(databases.Servers()); got != 2 {
		t.Fatalf("unreachable servers must be hidden, got %d", got)
	}
	// Tier default: premium tenant goes to the premium server, others to main.
	if _, err := databases.Move(ctx, 1, DestinationNew); err != nil || provisioner.created[0] != "premium" {
		t.Fatalf("tier default not used: %v %v", err, provisioner.created)
	}
	if _, err := databases.Move(ctx, 2, DestinationNew); err != nil || provisioner.created[1] != "main" {
		t.Fatalf("tenants without a tier server must use main: %v %v", err, provisioner.created)
	}
	// Operator override moves tenant 2 to premium; its old database is deleted.
	first := registry.databases[1].ID
	if _, err := databases.Move(ctx, 2, DestinationOn("premium")); err != nil || provisioner.created[2] != "premium" {
		t.Fatalf("override not used: %v %v", err, provisioner.created)
	}
	if len(provisioner.dropped) != 1 || provisioner.dropped[0] != first || len(registry.databases) != 2 {
		t.Fatalf("released database was not deleted: %v %d", provisioner.dropped, len(registry.databases))
	}
	// Unknown or unavailable servers are refused before anything is created.
	for _, choice := range []string{DestinationOn("offline"), DestinationOn("nowhere"), "db:anything"} {
		if _, err := databases.Move(ctx, 1, choice); !errors.Is(err, ErrUnknownDestination) {
			t.Fatalf("%s: got %v", choice, err)
		}
	}
	if len(provisioner.created) != 3 {
		t.Fatal("a refused choice created a database")
	}
	// Back to shared deletes the isolated database.
	if _, err := databases.Move(ctx, 1, DestinationShared); err != nil || len(provisioner.dropped) != 2 {
		t.Fatalf("moving to shared did not delete the isolated database: %v %v", err, provisioner.dropped)
	}
	if err := databases.SetTierServer(ctx, "standard", "offline"); !errors.Is(err, ErrUnknownDestination) {
		t.Fatal("a tier was pointed at an unavailable server")
	}

	// Health: a healthy isolated tenant passes; a repointed server and a
	// removed server are both reported as danger for the tenant.
	if _, err := databases.Move(ctx, 1, DestinationNew); err != nil {
		t.Fatal(err)
	}
	if problems, err := databases.Health(ctx, true); err != nil || len(problems) != 0 {
		t.Fatalf("healthy databases reported: %v %v", problems, err)
	}
	provisioner.repointed = true
	if problems, _ := databases.Health(ctx, true); len(problems) != 2 || problems[0].Severity != "danger" || !strings.Contains(problems[0].Message, "points at a different database") {
		t.Fatalf("repointed server not reported: %+v", problems)
	}
	provisioner.repointed = false
	provisioner.down["premium"] = true
	if problems, _ := databases.Health(ctx, true); len(problems) != 2 || !strings.Contains(problems[0].Message+problems[1].Message, "no longer configured") {
		t.Fatalf("removed server not reported: %+v", problems)
	}
	if cached, _ := databases.Health(ctx, false); len(cached) != 2 {
		t.Fatal("health results were not cached")
	}
}

// lookupRegistry fails or counts DatabaseByConnection calls.
type lookupRegistry struct {
	fakeRegistry
	err   error
	calls int
}

func (r *lookupRegistry) DatabaseByConnection(ctx context.Context, connection string) (domain.Database, error) {
	r.calls++
	if r.err != nil {
		return domain.Database{}, r.err
	}
	return r.fakeRegistry.DatabaseByConnection(ctx, connection)
}

type failingRegister struct{ fakeProvisioner }

func (*failingRegister) Register(domain.Database) error { return errors.New("server gone") }

// PERF-F15d: Lookup tells "not a recorded database" from "the registry
// could not answer", so only the first is cached as a miss.
func TestDatabasesLookup(t *testing.T) {
	ctx := context.Background()
	tenants := &fakeTenants{tenants: map[uint]*domain.Tenant{}}
	recorded := domain.Database{ID: "11111111-1111-4111-8111-111111111111", Connection: "tdb_11111111_1111_4111_8111_111111111111", Engine: "SQLite", Location: "x.sqlite"}
	registry := &lookupRegistry{fakeRegistry: fakeRegistry{databases: []domain.Database{recorded}}}
	databases := NewDatabases(registry, &fakeProvisioner{}, tenants, tenants, tenants, nil, "shared")

	if ok, err := databases.Lookup(ctx, "shared"); ok || err != nil || registry.calls != 0 {
		t.Fatalf("non-tdb_ name: %v %v after %d queries", ok, err, registry.calls)
	}
	if ok, err := databases.Lookup(ctx, "tdb_missing"); ok || err != nil {
		t.Fatalf("unrecorded name: %v %v, want false and no error", ok, err)
	}
	if ok, err := databases.Lookup(ctx, recorded.Connection); !ok || err != nil {
		t.Fatalf("recorded name: %v %v", ok, err)
	}
	if !databases.Connect(ctx, recorded.Connection) || databases.Connect(ctx, "tdb_missing") {
		t.Fatal("Connect disagrees with Lookup")
	}

	registry.err = errors.New("landlord down")
	if ok, err := databases.Lookup(ctx, recorded.Connection); ok || !errors.Is(err, registry.err) {
		t.Fatalf("registry failure: %v %v, want the error", ok, err)
	}
	if databases.Connect(ctx, recorded.Connection) {
		t.Fatal("Connect reported a failed lookup as connected")
	}

	registry.err = nil
	broken := NewDatabases(registry, &failingRegister{}, tenants, tenants, tenants, nil, "shared")
	if ok, err := broken.Lookup(ctx, recorded.Connection); ok || err == nil {
		t.Fatalf("register failure: %v %v, want an error", ok, err)
	}
}
