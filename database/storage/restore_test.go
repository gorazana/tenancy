package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"testing"

	corecontracts "github.com/gorazana/core/contracts"
	kernelscope "github.com/gorazana/core/kernel/scope"
	tenancycontracts "github.com/gorazana/tenancy/contracts"
)

type restoreRows struct {
	tables []corecontracts.TenantTableDefinition
	data   map[string][]byte
	fail   bool
}

func (s restoreRows) Tables() []corecontracts.TenantTableDefinition { return s.tables }
func (s restoreRows) OpenTable(_ context.Context, name string) (io.ReadCloser, error) {
	return io.NopCloser(bytes.NewReader(s.data[name])), nil
}
func (s restoreRows) RewriteRow(_ context.Context, table corecontracts.TenantTableDefinition, row []corecontracts.TenantSnapshotValue) error {
	if s.fail && table.Name == "notes" {
		return errors.New("synthetic key rewrite failure")
	}
	return nil
}
func TestRestoreTransactionRewritesTenantAndNeverMutatesOtherTenant(t *testing.T) {
	receipt := corecontracts.TenantTableDefinition{Name: "restore_receipts", Columns: []string{"tenant_id", "operation_id"}, PrimaryKey: []string{"tenant_id", "operation_id"}}
	f := newFixture(t, receipt)
	ctx := context.Background()
	c := scoped(t, f.manager, "shared")
	if _, err := c.pool.ExecContext(ctx, "INSERT INTO notes (tenant_id,id,value) VALUES (1,1,'alpha'),(2,1,'bravo'),(3,1,'previous')"); err != nil {
		t.Fatal(err)
	}
	sourceCtx := tenancycontracts.WithStore(kernelscope.WithTenant(ctx, kernelscope.TenantID(1)), "shared")
	source := restoreRows{data: map[string][]byte{}}
	if err := f.manager.Snapshot(sourceCtx, func(reader corecontracts.TenantSnapshotReader) error {
		source.tables = reader.Tables()
		for _, table := range source.tables {
			var out bytes.Buffer
			if _, err := reader.WriteTable(ctx, table.Name, &out); err != nil {
				return err
			}
			source.data[table.Name] = out.Bytes()
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	targetCtx := tenancycontracts.WithStore(kernelscope.WithTenant(ctx, kernelscope.TenantID(3)), "shared")
	marker := corecontracts.TenantRestoreMarker{Table: "restore_receipts", OperationID: "synthetic-restore"}
	source.fail = true
	if err := f.manager.ImportSnapshot(targetCtx, 1, source, marker); err == nil {
		t.Fatal("injected failure succeeded")
	}
	var value string
	if err := c.pool.QueryRowContext(ctx, "SELECT value FROM notes WHERE tenant_id=3 AND id=1").Scan(&value); err != nil || value != "previous" {
		t.Fatal("failed transaction changed target", value, err)
	}
	source.fail = false
	if err := f.manager.ImportSnapshot(targetCtx, 1, source, marker); err != nil {
		t.Fatal(err)
	}
	if err := c.pool.QueryRowContext(ctx, "SELECT value FROM notes WHERE tenant_id=3 AND id=1").Scan(&value); err != nil || value != "alpha" {
		t.Fatal("target differs", value, err)
	}
	if err := c.pool.QueryRowContext(ctx, "SELECT value FROM notes WHERE tenant_id=2 AND id=1").Scan(&value); err != nil || value != "bravo" {
		t.Fatal("other tenant changed", value, err)
	}
	if exists, err := f.manager.RestoreReceipt(targetCtx, marker); err != nil || !exists {
		t.Fatal("receipt not committed", err)
	}
	if err := f.manager.ImportSnapshot(targetCtx, 1, source, marker); err != nil {
		t.Fatal("idempotent retry failed", err)
	}
	// Even a source that supplies another tenant's discriminator is refused.
	marker.OperationID = "synthetic-malicious"
	var row []corecontracts.TenantSnapshotValue
	if err := json.Unmarshal(bytes.TrimSpace(source.data["notes"]), &row); err != nil {
		t.Fatal(err)
	}
	row[0].Data = "2"
	source.data["notes"], _ = json.Marshal(row)
	if err := f.manager.ImportSnapshot(targetCtx, 1, source, marker); err == nil {
		t.Fatal("foreign source row accepted")
	}
}
