package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSingleDefaultPersistsWithoutReplacement(t *testing.T) {
	file := filepath.Join(t.TempDir(), "state", "default")
	if readDefault(file) != 0 {
		t.Fatal("missing default")
	}
	if err := persistDefault(file, 17); err != nil {
		t.Fatal(err)
	}
	if err := persistDefault(file, 17); err != nil {
		t.Fatal(err)
	}
	if err := persistDefault(file, 18); err == nil {
		t.Fatal("replacement accepted")
	}
	if readDefault(file) != 17 {
		t.Fatal("changed default")
	}
	if st, err := os.Stat(file); err != nil || st.Mode().Perm() != 0600 {
		t.Fatalf("unsafe file: %v %v", st, err)
	}
	if deploymentMode("multi", file) != "invalid" {
		t.Fatal("mode conversion accepted")
	}
}
