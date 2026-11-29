package storage

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"

	contractsfilesystem "github.com/goravel/framework/contracts/filesystem"

	"github.com/gorazana/tenancy/contracts"
)

var logoName = regexp.MustCompile(`^[0-9]{1,20}-[0-9a-f]{16}\.(png|jpg)$`)

// LogoDirectory is the folder on the logo disk that holds tenant logos.
const LogoDirectory = "tenant-logos"

// LogoFiles keeps tenant logos on a Goravel Storage disk (tenancy.logo_disk,
// TENANT_LOGO_DISK, default "local", which is private storage/app), so a
// shared or object-store disk serves every instance. Stored names are
// generated here and validated on every read, so a name can never escape
// LogoDirectory. Disk resolves the disk on each call.
type LogoFiles struct {
	Disk func() contractsfilesystem.Driver
}

var _ contracts.LogoFiles = LogoFiles{}

func logoKey(name string) (string, error) {
	if !logoName.MatchString(name) {
		return "", errors.New("invalid logo name")
	}
	return path.Join(LogoDirectory, name), nil
}

func (l LogoFiles) Save(tenantID uint, data []byte, extension string) (string, error) {
	random := make([]byte, 8)
	if _, err := rand.Read(random); err != nil {
		return "", err
	}
	name := fmt.Sprintf("%d-%s.%s", tenantID, hex.EncodeToString(random), extension)
	if !logoName.MatchString(name) {
		return "", errors.New("unsupported logo type")
	}
	key, _ := logoKey(name)
	return name, l.Disk().Put(key, string(data))
}

func (l LogoFiles) Read(name string) ([]byte, error) {
	key, err := logoKey(name)
	if err != nil {
		return nil, err
	}
	return l.Disk().GetBytes(key)
}

// Remove deletes a logo; a logo that is already gone is not an error.
func (l LogoFiles) Remove(name string) error {
	key, err := logoKey(name)
	if err != nil {
		return err
	}
	// Exists is not asked first: an object-store driver answers false for
	// every lookup error, which reported a logo it could not reach as gone.
	if err = l.Disk().Delete(key); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}
