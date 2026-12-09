package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/goravel/framework/support/path"
	"github.com/gorazana/core/facades"
)

// OrganisationMode is deployment configuration, not a business setting.
func OrganisationMode() string {
	return facades.Config().GetString("tenancy.organisation_mode", "multi")
}
func DefaultOrganisation() uint {
	id := facades.Config().GetInt("tenancy.default_organisation_id")
	if id <= 0 {
		return 0
	}
	return uint(id)
}
func deploymentMode(raw, file string) string {
	if _, err := os.Stat(file); err == nil && raw != "single" {
		return "invalid"
	}
	return raw
}
func defaultPath() string { return path.Storage("framework/tenancy/default-organisation") }

func readDefault(file string) uint {
	data, err := os.ReadFile(file)
	if err != nil {
		return 0
	}
	id, err := strconv.ParseUint(strings.TrimSpace(string(data)), 10, strconv.IntSize)
	if err != nil {
		return 0
	}
	return uint(id)
}

// PersistDefault never changes an existing selection. Caller holds the
// deployment provisioning lock, and has verified the sole organisation.
func PersistDefault(id uint) error {
	return persistDefault(defaultPath(), id)
}
func persistDefault(file string, id uint) error {
	if id == 0 {
		return errors.New("default organisation is required")
	}
	if _, err := os.Stat(file); err == nil {
		if readDefault(file) != id {
			return errors.New("default organisation is inconsistent")
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(file), ".default-organisation-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = fmt.Fprintln(f, id); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	// Link refuses an existing destination rather than replacing it.
	if err = os.Link(f.Name(), file); err != nil {
		return err
	}
	return nil
}

// SingleSelection is the persisted id of a single deployment's one
// organisation: the value read at boot, else the selection file as it is
// now (tenant:create may provision it after this process started); 0 while
// none is provisioned or the file cannot be read.
func SingleSelection() uint {
	if id := DefaultOrganisation(); id != 0 {
		return id
	}
	return readDefault(defaultPath())
}
