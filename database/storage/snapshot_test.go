package storage

import (
	"bytes"
	"context"
	"strings"
	"testing"

	corecontracts "github.com/gorazana/core/contracts"
	kernelscope "github.com/gorazana/core/kernel/scope"
	tenancycontracts "github.com/gorazana/tenancy/contracts"
)

func TestSnapshotIncludesOnlyScopedRowsAndRegisteredColumns(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	c := scoped(t, f.manager, "shared")
	if _, err := c.pool.ExecContext(ctx, "INSERT INTO notes (tenant_id,id,value) VALUES (1,1,'alpha'),(2,1,'other-tenant-secret')"); err != nil {
		t.Fatal(err)
	}
	ctx = tenancycontracts.WithStore(kernelscope.WithTenant(ctx, kernelscope.TenantID(1)), "shared")
	err := f.manager.Snapshot(ctx, func(source corecontracts.TenantSnapshotReader) error {
		if len(source.Tables()) != 1 || source.Tables()[0].Name != "notes" {
			t.Fatal("manifest tables missing")
		}
		var out bytes.Buffer
		count, err := source.WriteTable(ctx, "notes", &out)
		if err != nil {
			return err
		}
		if count != 1 || !strings.Contains(out.String(), "alpha") || strings.Contains(out.String(), "other-tenant-secret") {
			t.Fatalf("snapshot leaked or lost rows: %s", out.String())
		}
		if _, err := source.WriteTable(ctx, "users", &out); err == nil {
			t.Fatal("unregistered table accepted")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestSnapshotRefusesMissingScope(t *testing.T) {
	f := newFixture(t)
	if err := f.manager.Snapshot(context.Background(), func(corecontracts.TenantSnapshotReader) error { t.Fatal("called without scope"); return nil }); err == nil {
		t.Fatal("missing scope accepted")
	}
}
