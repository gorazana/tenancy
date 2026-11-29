package storage

import (
	"errors"
	"io/fs"
	"strings"
	"testing"

	contractsfilesystem "github.com/goravel/framework/contracts/filesystem"
	mocksfilesystem "github.com/goravel/framework/mocks/filesystem"
	"github.com/stretchr/testify/mock"
)

// GORA-06: tenant logos go through a Goravel Storage disk, under
// tenant-logos/, with generated and validated names.
func TestLogoFilesUseTheStorageDisk(t *testing.T) {
	disk := mocksfilesystem.NewDriver(t)
	logos := LogoFiles{Disk: func() contractsfilesystem.Driver { return disk }}
	var stored string
	disk.EXPECT().Put(mock.Anything, "PNGDATA").RunAndReturn(func(key, _ string) error { stored = key; return nil }).Once()
	name, err := logos.Save(42, []byte("PNGDATA"), "png")
	if err != nil {
		t.Fatal(err)
	}
	if !logoName.MatchString(name) || !strings.HasPrefix(name, "42-") || stored != "tenant-logos/"+name {
		t.Fatalf("saved %q at %q", name, stored)
	}
	disk.EXPECT().GetBytes("tenant-logos/"+name).Return([]byte("PNGDATA"), nil).Once()
	if data, err := logos.Read(name); err != nil || string(data) != "PNGDATA" {
		t.Fatalf("read %q, %v", data, err)
	}
	disk.EXPECT().Delete("tenant-logos/" + name).Return(nil).Once()
	if err := logos.Remove(name); err != nil {
		t.Fatal(err)
	}
	// A logo that is already gone: the local disk says so, an object-store
	// disk deletes nothing and confirms the key is absent.
	disk.EXPECT().Delete("tenant-logos/" + name).Return(&fs.PathError{Op: "stat", Path: name, Err: fs.ErrNotExist}).Once()
	if err := logos.Remove(name); err != nil {
		t.Fatalf("removing a missing logo: %v", err)
	}
	// A logo the disk could not delete or reach is not "already gone". The
	// disk is never asked Exists: an object-store driver answers false for
	// every lookup error (refused, timed out), which hid such failures.
	refused := errors.New(`r2 disk: "tenant-logos/` + name + `" was not deleted: the object is still there`)
	disk.EXPECT().Delete("tenant-logos/" + name).Return(refused).Once()
	if err := logos.Remove(name); !errors.Is(err, refused) {
		t.Fatalf("removing a logo the disk kept = %v, want the disk's error", err)
	}
}

func TestLogoFilesRejectNamesOutsideTheDirectory(t *testing.T) {
	disk := mocksfilesystem.NewDriver(t) // any disk call fails the test
	logos := LogoFiles{Disk: func() contractsfilesystem.Driver { return disk }}
	for _, name := range []string{"../app.key", "42-0123456789abcdef.svg", "tenant-logos/42-0123456789abcdef.png", ""} {
		if _, err := logos.Read(name); err == nil {
			t.Errorf("read accepted %q", name)
		}
		if err := logos.Remove(name); err == nil {
			t.Errorf("remove accepted %q", name)
		}
	}
	if _, err := logos.Save(1, []byte("x"), "svg"); err == nil {
		t.Error("saved an unsupported type")
	}
}
