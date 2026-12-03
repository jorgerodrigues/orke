package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jorgerodrigues/orke/internal/store"
)

func run(args ...string) (code int, stdout, stderr string) {
	var out, errOut bytes.Buffer
	code = Run(args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestRunOpensDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "orke.db")

	code, stdout, stderr := run("-db", path)
	if code != 2 {
		t.Fatalf("Run(-db) = %d, stderr %s", code, stderr)
	}
	if !strings.Contains(stderr, "usage: orke [-db path]") {
		t.Fatalf("stderr = %q", stderr)
	}
	if stdout != "" {
		t.Fatalf("stdout = %q", stdout)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("no command created a database: %v", err)
	}

	code, stdout, stderr = run("-db", path, "issue", "list")
	if code != 0 {
		t.Fatalf("Run(-db issue list) = %d, stderr %s", code, stderr)
	}
	if stdout != "" {
		t.Fatalf("stdout = %q", stdout)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}

func TestRunOpensDefaultDatabase(t *testing.T) {
	config := isolatedConfigDir(t)
	want := filepath.Join(config, "orke", "orke.db")

	code, stdout, stderr := run()
	if code != 2 {
		t.Fatalf("Run() = %d, stderr %s", code, stderr)
	}
	if !strings.Contains(stderr, "usage: orke [-db path]") {
		t.Fatalf("stderr = %q", stderr)
	}
	if stdout != "" {
		t.Fatalf("stdout = %q", stdout)
	}
	if _, err := os.Stat(want); !os.IsNotExist(err) {
		t.Fatalf("no command created a database: %v", err)
	}

	code, stdout, stderr = run("issue", "list")
	if code != 0 {
		t.Fatalf("Run(issue list) = %d, stderr %s", code, stderr)
	}
	if stdout != "" {
		t.Fatalf("stdout = %q", stdout)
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

func TestRunRejectsUsageWithoutCreatingDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "orke.db")
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"unknown command", []string{"extra"}, `unknown command "extra"`},
		{"issue alone", []string{"issue"}, "usage: orke [-db path]"},
		{"unknown issue command", []string{"issue", "close"}, `unknown command "issue close"`},
		{"unknown flag", []string{"issue", "create", "-title", "t", "-description", "d", "-project", "p"}, "-project"},
		{"create extra argument", []string{"issue", "create", "-title", "t", "-description", "d", "extra"}, `unexpected argument "extra"`},
		{"list extra argument", []string{"issue", "list", "extra"}, `unexpected argument "extra"`},
		{"show missing id", []string{"issue", "show"}, "missing issue id"},
		{"show extra argument", []string{"issue", "show", "1", "2"}, `unexpected argument "2"`},
		{"show word id", []string{"issue", "show", "one"}, `issue id "one" is not an integer`},
		{"show fractional id", []string{"issue", "show", "1.5"}, `issue id "1.5" is not an integer`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, stdout, stderr := run(append([]string{"-db", path}, tc.args...)...)
			if code != 2 {
				t.Fatalf("Run(%q) = %d, stderr %s", tc.args, code, stderr)
			}
			if !strings.Contains(stderr, tc.want) {
				t.Fatalf("stderr = %q, want %q", stderr, tc.want)
			}
			if stdout != "" {
				t.Fatalf("stdout = %q", stdout)
			}
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatalf("rejected usage created a database: %v", err)
			}
		})
	}

	if code, _, stderr := run("-db", path, "issue", "list"); code != 0 {
		t.Fatalf("Run(issue list) = %d, stderr %s", code, stderr)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}

func TestRunIssueCreateListShow(t *testing.T) {
	path := filepath.Join(t.TempDir(), "orke.db")

	steps := []struct {
		args []string
		want string
	}{
		{[]string{"issue", "list"}, ""},
		{[]string{"issue", "create", "-title", "  Fix login  ", "-description", "# Steps\n\n1. open\n2. click\n"}, "1\n"},
		{[]string{"issue", "create", "-title", "Second", "-description", "Plain text."}, "2\n"},
		{[]string{"issue", "list"}, "1\tBacklog\tFix login\n2\tBacklog\tSecond\n"},
		{[]string{"issue", "show", "1"}, "id: 1\nstatus: Backlog\ntitle: Fix login\ndescription:\n# Steps\n\n1. open\n2. click\n\nlog:\n\n"},
		{[]string{"issue", "show", "2"}, "id: 2\nstatus: Backlog\ntitle: Second\ndescription:\nPlain text.\nlog:\n\n"},
	}
	for _, step := range steps {
		code, stdout, stderr := run(append([]string{"-db", path}, step.args...)...)
		if code != 0 {
			t.Fatalf("Run(%q) = %d, stderr %s", step.args, code, stderr)
		}
		if stdout != step.want {
			t.Fatalf("Run(%q) stdout = %q, want %q", step.args, stdout, step.want)
		}
	}
}

func TestRunIssueCreateRejectsBlankFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "orke.db")
	cases := []struct {
		name string
		args []string
	}{
		{"missing title", []string{"-description", "body"}},
		{"missing description", []string{"-title", "title"}},
		{"blank title", []string{"-title", "   ", "-description", "body"}},
		{"blank description", []string{"-title", "title", "-description", "\n \t"}},
		{"title with newline", []string{"-title", "first\nsecond", "-description", "body"}},
		{"title with tab", []string{"-title", "first\tsecond", "-description", "body"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, stdout, stderr := run(append([]string{"-db", path, "issue", "create"}, tc.args...)...)
			if code != 2 {
				t.Fatalf("Run(%q) = %d, stderr %s", tc.args, code, stderr)
			}
			if stdout != "" {
				t.Fatalf("stdout = %q", stdout)
			}
		})
	}

	if code, stdout, stderr := run("-db", path, "issue", "list"); code != 0 || stdout != "" {
		t.Fatalf("Run(issue list) = %d, stdout %q, stderr %s", code, stdout, stderr)
	}
	if code, stdout, stderr := run("-db", path, "issue", "create", "-title", "title", "-description", "body"); code != 0 || stdout != "1\n" {
		t.Fatalf("Run(issue create) = %d, stdout %q, stderr %s", code, stdout, stderr)
	}
}

func TestRunIssueShowNotFound(t *testing.T) {
	path := filepath.Join(t.TempDir(), "orke.db")
	if code, _, stderr := run("-db", path, "issue", "create", "-title", "title", "-description", "body"); code != 0 {
		t.Fatalf("Run(issue create) = %d, stderr %s", code, stderr)
	}

	code, stdout, stderr := run("-db", path, "issue", "show", "2")
	if code != 1 {
		t.Fatalf("Run(issue show 2) = %d, stderr %s", code, stderr)
	}
	if stdout != "" {
		t.Fatalf("stdout = %q", stdout)
	}

	if code, stdout, stderr := run("-db", path, "issue", "show", "1"); code != 0 || !strings.HasPrefix(stdout, "id: 1\n") {
		t.Fatalf("Run(issue show 1) = %d, stdout %q, stderr %s", code, stdout, stderr)
	}
}

func TestRunIssueShowPrintsLogEntries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "orke.db")
	if code, _, stderr := run("-db", path, "issue", "create", "-title", "title", "-description", "body"); code != 0 {
		t.Fatalf("create = %d, stderr %s", code, stderr)
	}

	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 3, 8, 30, 0, 0, time.UTC)
	if err := store.AddLogEntry(t.Context(), db, 1, "ada", at, "    go test ./..."); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	code, stdout, stderr := run("-db", path, "issue", "show", "1")
	want := "id: 1\nstatus: Backlog\ntitle: title\ndescription:\nbody\nlog:\n2026-12-03T08:30:00Z\tada\n    go test ./...\n\n"
	if code != 0 || stdout != want {
		t.Fatalf("show = %d, stdout %q, want %q, stderr %s", code, stdout, want, stderr)
	}
}

func TestRunProjectCreateAndAttach(t *testing.T) {
	path := filepath.Join(t.TempDir(), "orke.db")
	if code, stdout, stderr := run("-db", path, "issue", "create", "-title", "Door", "-description", "  stuck  "); code != 0 || stdout != "1\n" {
		t.Fatalf("issue create = %d, stdout %q, stderr %s", code, stdout, stderr)
	}
	if code, stdout, stderr := run("-db", path, "project", "create", "-name", "  Lobby  ", "-lead", " Ada ", "-repo", " https://example.test/orke "); code != 0 || stdout != "1\n" {
		t.Fatalf("project create = %d, stdout %q, stderr %s", code, stdout, stderr)
	}
	if code, stdout, stderr := run("-db", path, "issue", "attach", "-project", "1", "1"); code != 0 || stdout != "" {
		t.Fatalf("attach = %d, stdout %q, stderr %s", code, stdout, stderr)
	}
	code, stdout, stderr := run("-db", path, "issue", "show", "1")
	if code != 0 || !strings.Contains(stdout, "project: 1\n") || !strings.Contains(stdout, "description:\n  stuck  \n") {
		t.Fatalf("show = %d, stdout %q, stderr %s", code, stdout, stderr)
	}
	if code, stdout, stderr := run("-db", path, "project", "create", "-name", "Yard"); code != 0 || stdout != "2\n" {
		t.Fatalf("second project = %d, stdout %q, stderr %s", code, stdout, stderr)
	}
	if code, _, stderr := run("-db", path, "issue", "attach", "-project", "2", "1"); code != 0 {
		t.Fatalf("move = %d, stderr %s", code, stderr)
	}
	code, stdout, stderr = run("-db", path, "issue", "show", "1")
	if code != 0 || !strings.Contains(stdout, "project: 2\n") || strings.Contains(stdout, "project: 1\n") {
		t.Fatalf("moved show = %d, stdout %q, stderr %s", code, stdout, stderr)
	}
	if code, _, _ := run("-db", path, "issue", "attach", "-project", "1", "9"); code != 1 {
		t.Fatalf("missing issue attach = %d", code)
	}
	if code, _, stderr := run("-db", path, "project", "create"); code != 2 {
		t.Fatalf("blank project = %d, stderr %s", code, stderr)
	}
}

func TestRunClaimRenewReleaseAndLog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "orke.db")
	if code, _, stderr := run("-db", path, "issue", "create", "-title", "Door", "-description", "stuck"); code != 0 {
		t.Fatalf("create = %d, stderr %s", code, stderr)
	}
	if code, _, stderr := run("-db", path, "issue", "create", "-title", "Window", "-description", "draft"); code != 0 {
		t.Fatalf("create window = %d, stderr %s", code, stderr)
	}
	if code, _, stderr := run("-db", path, "status", "-actor", "Ada", "-status", "Ready", "Door"); code != 0 {
		t.Fatalf("status door = %d, stderr %s", code, stderr)
	}
	if code, _, stderr := run("-db", path, "status", "-actor", "Ada", "-status", "Ready", "2"); code != 0 {
		t.Fatalf("status window = %d, stderr %s", code, stderr)
	}

	if code, _, stderr := run("-db", path, "claim", "-actor", "Ada", "Door"); code != 0 {
		t.Fatalf("claim door = %d, stderr %s", code, stderr)
	}
	if code, _, stderr := run("-db", path, "claim", "-actor", "Ada", "2"); code != 0 {
		t.Fatalf("claim window = %d, stderr %s", code, stderr)
	}
	code, stdout, stderr := run("-db", path, "issue", "show", "1")
	if code != 0 || !strings.Contains(stdout, "status: In Progress\n") || !strings.Contains(stdout, "lease: Ada ") {
		t.Fatalf("show claim = %d, stdout %q, stderr %s", code, stdout, stderr)
	}
	if code, _, stderr := run("-db", path, "renew", "-actor", "Ada", "Door"); code != 0 {
		t.Fatalf("renew = %d, stderr %s", code, stderr)
	}
	if code, _, stderr := run("-db", path, "log", "-actor", "Bea", "-body", "    go test ./...\n", "Door"); code != 0 {
		t.Fatalf("log = %d, stderr %s", code, stderr)
	}
	if code, _, stderr := run("-db", path, "release", "-actor", "Bea", "1"); code != 0 {
		t.Fatalf("release = %d, stderr %s", code, stderr)
	}
	code, stdout, stderr = run("-db", path, "issue", "show", "Door")
	if code != 2 {
		t.Fatalf("show by title = %d, stderr %s", code, stderr)
	}
	code, stdout, stderr = run("-db", path, "issue", "show", "1")
	if code != 0 || !strings.Contains(stdout, "status: Ready\n") || strings.Contains(stdout, "lease:") || !strings.Contains(stdout, "    go test ./...\n") {
		t.Fatalf("show release = %d, stdout %q, stderr %s", code, stdout, stderr)
	}
	if code, _, stderr := run("-db", path, "status", "-actor", "Ada", "-status", "Done", "1"); code != 0 {
		t.Fatalf("done = %d, stderr %s", code, stderr)
	}
	if code, _, _ := run("-db", path, "status", "-actor", "Ada", "-status", "Ready", "1"); code != 1 {
		t.Fatalf("leave done = %d", code)
	}
	if code, _, stderr := run("-db", path, "status", "-actor", "Bea", "-status", "Canceled", "-note", "    stopped\n", "2"); code != 0 {
		t.Fatalf("cancel = %d, stderr %s", code, stderr)
	}
	code, stdout, stderr = run("-db", path, "issue", "show", "2")
	if code != 0 || !strings.Contains(stdout, "status: Canceled\n") || !strings.Contains(stdout, "    stopped\n") {
		t.Fatalf("show cancel = %d, stdout %q, stderr %s", code, stdout, stderr)
	}
}

func TestRunDatabaseErrorExitsOne(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}

	code, stdout, stderr := run("-db", filepath.Join(file, "orke.db"), "issue", "list")
	if code != 1 {
		t.Fatalf("Run(issue list) under a file = %d, stderr %s", code, stderr)
	}
	if stdout != "" {
		t.Fatalf("stdout = %q", stdout)
	}

	if code, _, stderr := run("-db", filepath.Join(dir, "orke.db"), "issue", "list"); code != 0 {
		t.Fatalf("Run(issue list) = %d, stderr %s", code, stderr)
	}
}
