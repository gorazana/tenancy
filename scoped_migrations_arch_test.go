package tenancymodule

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// ADR-23 R61.3: only core writes core_scoped_migrations; tenancy reads it and
// forgets signatures through database.ForgetScoped.
func TestArchNoWriteToCoreScopedMigrations(t *testing.T) {
	write := regexp.MustCompile(`(?i)\b(DELETE\s+FROM|INSERT\s+INTO|UPDATE)\b[^\n]*(core_scoped_migrations|scopedMigrations|ScopedMigrationsTable)`)
	err := filepath.WalkDir(".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() && (strings.HasPrefix(entry.Name(), ".") || entry.Name() == "_testbench") && path != "." {
			return filepath.SkipDir
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if match := write.Find(raw); match != nil {
			t.Errorf("%s writes core_scoped_migrations: %s", path, match)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
