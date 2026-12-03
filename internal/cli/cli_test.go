package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunOpensDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "orke.db")
	var stdout, stderr bytes.Buffer

	code := Run([]string{"-db", path}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("Run() = %d, stderr %s", code, stderr.String())
	}

	abs, err := filepath.Abs(path)
	if err != nil {
		t.Fatal(err)
	}
	if stdout.String() != abs+"\n" {
		t.Fatalf("stdout = %q", stdout.String())
	}
	if _, err := os.Stat(abs); err != nil {
		t.Fatal(err)
	}
}

func TestRunOpensDefaultDatabase(t *testing.T) {
	config := isolatedConfigDir(t)
	var stdout, stderr bytes.Buffer

	code := Run(nil, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("Run() = %d, stderr %s", code, stderr.String())
	}

	want := filepath.Join(config, "orke", "orke.db")
	if stdout.String() != want+"\n" {
		t.Fatalf("stdout = %q", stdout.String())
	}
	if _, err := os.Stat(want); err != nil {
		t.Fatal(err)
	}
}

func TestRunHelpDoesNotCreateDatabase(t *testing.T) {
	config := isolatedConfigDir(t)
	var stdout, stderr bytes.Buffer

	code := Run([]string{"-h"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("Run() = %d, stderr %s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "usage: orke [-db path]") {
		t.Fatalf("stderr = %q", stderr.String())
	}
	if stdout.Len() != 0 {
		t.Fatalf("stdout = %q", stdout.String())
	}
	if _, err := os.Stat(filepath.Join(config, "orke", "orke.db")); !os.IsNotExist(err) {
		t.Fatalf("help created a database: %v", err)
	}
}

func isolatedConfigDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("AppData", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	config, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	return config
}

func TestRunRejectsExtraArgument(t *testing.T) {
	path := filepath.Join(t.TempDir(), "orke.db")
	var stdout, stderr bytes.Buffer

	code := Run([]string{"-db", path, "extra"}, &stdout, &stderr)
	if code != 2 {
		t.Fatalf("Run() = %d, stderr %s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), `unexpected argument "extra"`) {
		t.Fatalf("stderr = %q", stderr.String())
	}
	if stdout.Len() != 0 {
		t.Fatalf("stdout = %q", stdout.String())
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("rejected argument created a database: %v", err)
	}
}
