package cli

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jorgerodrigues/orke/internal/store"
)

func run(args ...string) (code int, stdout, stderr string) {
	var out, errOut bytes.Buffer
	code = Run(args, strings.NewReader(""), &out, &errOut)
	return code, out.String(), errOut.String()
}

func runIn(stdin string, args ...string) (code int, stdout, stderr string) {
	var out, errOut bytes.Buffer
	code = Run(args, strings.NewReader(stdin), &out, &errOut)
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
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("read-only issue list created a database: %v", err)
	}

	code, stdout, stderr = run("-db", path, "issue", "create", "-title", "First", "-description", "body")
	if code != 0 || stdout != "1\n" {
		t.Fatalf("Run(-db issue create) = %d, stdout %q, stderr %s", code, stdout, stderr)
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
	if code != 0 || stdout != "" {
		t.Fatalf("Run(issue list) = %d, stdout %q, stderr %s", code, stdout, stderr)
	}
	if _, err := os.Stat(want); !os.IsNotExist(err) {
		t.Fatalf("read-only issue list created default database: %v", err)
	}

	code, stdout, stderr = run("issue", "create", "-title", "First", "-description", "body")
	if code != 0 || stdout != "1\n" {
		t.Fatalf("Run(issue create) = %d, stdout %q, stderr %s", code, stdout, stderr)
	}
	if _, err := os.Stat(want); err != nil {
		t.Fatal(err)
	}
}

func TestRunORKE_DBOpensThatFile(t *testing.T) {
	config := isolatedConfigDir(t)
	path := filepath.Join(t.TempDir(), "from-env.db")
	t.Setenv("ORKE_DB", path)

	code, stdout, stderr := run("issue", "list")
	if code != 0 || stdout != "" {
		t.Fatalf("Run(issue list) = %d, stdout %q, stderr %s", code, stdout, stderr)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("issue list created ORKE_DB file: %v", err)
	}

	code, stdout, stderr = run("issue", "create", "-title", "Env", "-description", "body")
	if code != 0 || stdout != "1\n" {
		t.Fatalf("Run(issue create) = %d, stdout %q, stderr %s", code, stdout, stderr)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(config, "orke", "orke.db")); !os.IsNotExist(err) {
		t.Fatalf("ORKE_DB created the default database: %v", err)
	}

	t.Setenv("ORKE_DB", "")
	code, stdout, stderr = run("issue", "create", "-title", "Default", "-description", "body")
	if code != 0 || stdout != "1\n" {
		t.Fatalf("empty ORKE_DB create = %d, stdout %q, stderr %s", code, stdout, stderr)
	}
	if _, err := os.Stat(filepath.Join(config, "orke", "orke.db")); err != nil {
		t.Fatal(err)
	}
}

func TestRunDBFlagOverridesORKE_DB(t *testing.T) {
	isolatedConfigDir(t)
	envPath := filepath.Join(t.TempDir(), "env.db")
	flagPath := filepath.Join(t.TempDir(), "flag.db")
	t.Setenv("ORKE_DB", envPath)

	code, stdout, stderr := run("-db", flagPath, "issue", "create", "-title", "A", "-description", "body")
	if code != 0 || stdout != "1\n" {
		t.Fatalf("Run(-db issue create) = %d, stdout %q, stderr %s", code, stdout, stderr)
	}
	if _, err := os.Stat(flagPath); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(envPath); !os.IsNotExist(err) {
		t.Fatalf("-db created the ORKE_DB file: %v", err)
	}

	flagPath = filepath.Join(t.TempDir(), "flag-after.db")
	code, stdout, stderr = run("issue", "create", "-db", flagPath, "-title", "B", "-description", "body")
	if code != 0 || stdout != "1\n" {
		t.Fatalf("Run(issue create -db) = %d, stdout %q, stderr %s", code, stdout, stderr)
	}
	if _, err := os.Stat(flagPath); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(envPath); !os.IsNotExist(err) {
		t.Fatalf("-db after the command created the ORKE_DB file: %v", err)
	}
}

func TestRunDBFlagAfterSubcommand(t *testing.T) {
	path := filepath.Join(t.TempDir(), "orke.db")

	code, stdout, stderr := run("issue", "create", "-db", path, "-title", "A", "-description", "body")
	if code != 0 || stdout != "1\n" {
		t.Fatalf("Run(issue create -db) = %d, stdout %q, stderr %s", code, stdout, stderr)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}

func TestRunDifferingDBFlagsExit2(t *testing.T) {
	a := filepath.Join(t.TempDir(), "a.db")
	b := filepath.Join(t.TempDir(), "b.db")
	cases := [][]string{
		{"-db", a, "-db", b, "issue", "list"},
		{"-db", a, "issue", "list", "-db", b},
		{"issue", "list", "-db", a, "-db", b},
	}
	for _, args := range cases {
		code, stdout, stderr := run(args...)
		if code != 2 || stdout != "" {
			t.Fatalf("Run(%q) = %d, stdout %q, stderr %s", args, code, stdout, stderr)
		}
		if !strings.Contains(stderr, a) || !strings.Contains(stderr, b) {
			t.Fatalf("stderr = %q, want both paths", stderr)
		}
		if strings.Count(stderr, "(default ") > 1 {
			t.Fatalf("stderr repeats the default: %q", stderr)
		}
		for _, path := range []string{a, b} {
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatalf("Run(%q) created %s: %v", args, path, err)
			}
		}
	}

	code, stdout, stderr := run("-db", a, "issue", "create", "-db", a, "-title", "Same", "-description", "body")
	if code != 0 || stdout != "1\n" {
		t.Fatalf("Run(same -db twice) = %d, stdout %q, stderr %s", code, stdout, stderr)
	}
	if _, err := os.Stat(a); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(b); !os.IsNotExist(err) {
		t.Fatalf("same -db created the other file: %v", err)
	}
}

func TestRunGuideAndSkillSkipDatabaseWhenEnvSet(t *testing.T) {
	home := isolatedHome(t)
	path := filepath.Join(t.TempDir(), "env.db")
	t.Setenv("ORKE_DB", path)
	if err := os.Mkdir(filepath.Join(home, ".cursor"), 0o755); err != nil {
		t.Fatal(err)
	}

	code, stdout, stderr := run("guide")
	if code != 0 || stderr != "" || !strings.Contains(stdout, "# orke\n") {
		t.Fatalf("Run(guide) = %d, stdout %q, stderr %s", code, stdout, stderr)
	}
	code, stdout, stderr = run("guide", "-db", path)
	if code != 0 || stderr != "" || !strings.Contains(stdout, "# orke\n") {
		t.Fatalf("Run(guide -db) = %d, stdout %q, stderr %s", code, stdout, stderr)
	}
	code, _, stderr = run("skill", "check")
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("skill check created %s: %v", path, err)
	}
	code, _, stderr = run("skill", "install", "-db", path)
	if code != 0 {
		t.Fatalf("Run(skill install -db) = %d, stderr %s", code, stderr)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("guide or skill created %s: %v", path, err)
	}
	if _, err := os.Stat(filepath.Join(home, "orke", "orke.db")); !os.IsNotExist(err) {
		t.Fatalf("guide or skill created the default database: %v", err)
	}
}

func TestRunHelpDoesNotCreateDatabase(t *testing.T) {
	config := isolatedConfigDir(t)
	var stdout, stderr bytes.Buffer

	code := Run([]string{"-h"}, strings.NewReader(""), &stdout, &stderr)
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
	t.Setenv("ORKE_DB", "")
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
		{"update without fields", []string{"issue", "update", "1"}, "missing title or description"},
		{"update missing id", []string{"issue", "update", "-title", "t"}, "missing issue id"},
		{"update word id", []string{"issue", "update", "-title", "t", "one"}, `issue id "one" is not an integer`},
		{"update actor flag", []string{"issue", "update", "-actor", "Ada", "-title", "t", "1"}, "-actor"},
		{"delete missing id", []string{"issue", "delete"}, "missing issue id"},
		{"delete word id", []string{"issue", "delete", "one"}, `issue id "one" is not an integer`},
		{"delete extra argument", []string{"issue", "delete", "1", "2"}, `unexpected argument "2"`},
		{"delete actor flag", []string{"issue", "delete", "-actor", "Ada", "1"}, "-actor"},
		{"project update without fields", []string{"project", "update", "1"}, "missing name, lead, or repo"},
		{"project update missing id", []string{"project", "update", "-name", "n"}, "missing project id"},
		{"project update word id", []string{"project", "update", "-name", "n", "one"}, `project id "one" is not an integer`},
		{"project update extra argument", []string{"project", "update", "-name", "n", "1", "2"}, `unexpected argument "2"`},
		{"project update actor flag", []string{"project", "update", "-actor", "Ada", "-name", "n", "1"}, "-actor"},
		{"project delete missing id", []string{"project", "delete"}, "missing project id"},
		{"project delete word id", []string{"project", "delete", "one"}, `project id "one" is not an integer`},
		{"project delete extra argument", []string{"project", "delete", "1", "2"}, `unexpected argument "2"`},
		{"project delete actor flag", []string{"project", "delete", "-actor", "Ada", "1"}, "-actor"},
		{"project list extra argument", []string{"project", "list", "extra"}, `unexpected argument "extra"`},
		{"project show missing id", []string{"project", "show"}, "missing project id"},
		{"project show word id", []string{"project", "show", "one"}, `project id "one" is not an integer`},
		{"project show extra argument", []string{"project", "show", "1", "2"}, `unexpected argument "2"`},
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

	if code, _, stderr := run("-db", path, "issue", "create", "-title", "Created", "-description", "body"); code != 0 {
		t.Fatalf("Run(issue create) = %d, stderr %s", code, stderr)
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

func TestRunIssueListLong(t *testing.T) {
	path := filepath.Join(t.TempDir(), "orke.db")

	if code, stdout, stderr := run("-db", path, "issue", "list", "-long"); code != 0 || stdout != "" {
		t.Fatalf("empty -long = %d, stdout %q, stderr %s", code, stdout, stderr)
	}

	for _, title := range []string{"Bare", "Held", "Noted"} {
		if code, _, stderr := run("-db", path, "issue", "create", "-title", title, "-description", "body"); code != 0 {
			t.Fatalf("create %s = %d, stderr %s", title, code, stderr)
		}
	}
	if code, _, stderr := run("-db", path, "status", "-actor", "Ada", "-status", "Ready", "2"); code != 0 {
		t.Fatalf("ready = %d, stderr %s", code, stderr)
	}
	code, until, stderr := run("-db", path, "claim", "-actor", "Ada", "2")
	if code != 0 {
		t.Fatalf("claim = %d, stderr %s", code, stderr)
	}
	until = strings.TrimSuffix(until, "\n")
	if code, _, stderr := run("-db", path, "log", "-actor", "Ada", "-body", "holding", "2"); code != 0 || stderr != "" {
		t.Fatalf("log held = %d, stderr %s", code, stderr)
	}
	code, show, stderr := run("-db", path, "issue", "show", "2")
	if code != 0 {
		t.Fatalf("show held = %d, stderr %s", code, stderr)
	}
	const leaseMarker = "lease: Ada "
	markerAt := strings.Index(show, leaseMarker)
	if markerAt < 0 {
		t.Fatalf("show = %q", show)
	}
	until, _, found := strings.Cut(show[markerAt+len(leaseMarker):], "\n")
	if !found || until == "" {
		t.Fatalf("show = %q", show)
	}
	if code, _, stderr := run("-db", path, "log", "-actor", "Bea", "-body", "first", "3"); code != 0 {
		t.Fatalf("log noted = %d, stderr %s", code, stderr)
	}
	if code, _, stderr := run("-db", path, "log", "-actor", "Bea", "-body", "second", "3"); code != 0 {
		t.Fatalf("log noted again = %d, stderr %s", code, stderr)
	}

	code, stdout, stderr := run("-db", path, "issue", "list")
	want := "1\tBacklog\tBare\n2\tIn Progress\tHeld\n3\tBacklog\tNoted\n"
	if code != 0 || stdout != want {
		t.Fatalf("list = %d, stdout %q, want %q, stderr %s", code, stdout, want, stderr)
	}

	code, stdout, stderr = run("-db", path, "issue", "list", "-long")
	want = "1\tBacklog\tBare\t\t\t0\n" +
		"2\tIn Progress\tHeld\tAda\t" + until + "\t1\n" +
		"3\tBacklog\tNoted\t\t\t2\n"
	if code != 0 || stdout != want {
		t.Fatalf("list -long = %d, stdout %q, want %q, stderr %s", code, stdout, want, stderr)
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

func TestRunIssueUpdate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "orke.db")
	steps := []struct {
		args []string
		want string
	}{
		{[]string{"issue", "create", "-title", "Door", "-description", "stuck"}, "1\n"},
		{[]string{"issue", "update", "-title", "  Gate  ", "1"}, ""},
		{[]string{"issue", "show", "1"}, "id: 1\nstatus: Backlog\ntitle: Gate\ndescription:\nstuck\nlog:\n\n"},
		{[]string{"issue", "update", "-description", "  \n    go test ./...\n", "1"}, ""},
		{[]string{"issue", "show", "1"}, "id: 1\nstatus: Backlog\ntitle: Gate\ndescription:\n  \n    go test ./...\n\nlog:\n\n"},
		{[]string{"issue", "update", "-title", "Window", "-description", "open", "1"}, ""},
		{[]string{"issue", "show", "1"}, "id: 1\nstatus: Backlog\ntitle: Window\ndescription:\nopen\nlog:\n\n"},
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

func TestRunIssueUpdateRejectsBlankFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "orke.db")
	if code, _, stderr := run("-db", path, "issue", "create", "-title", "Door", "-description", "stuck"); code != 0 {
		t.Fatalf("create = %d, stderr %s", code, stderr)
	}
	const original = "id: 1\nstatus: Backlog\ntitle: Door\ndescription:\nstuck\nlog:\n\n"
	cases := []struct {
		name string
		args []string
	}{
		{"blank title", []string{"-title", "   "}},
		{"multiline title", []string{"-title", "first\nsecond"}},
		{"blank description", []string{"-description", "\n \t"}},
		{"valid title with blank description", []string{"-title", "Gate", "-description", ""}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			args := append(append([]string{"-db", path, "issue", "update"}, tc.args...), "1")
			code, stdout, stderr := run(args...)
			if code != 2 {
				t.Fatalf("Run(%q) = %d, stderr %s", tc.args, code, stderr)
			}
			if stdout != "" {
				t.Fatalf("stdout = %q", stdout)
			}
			if code, stdout, stderr := run("-db", path, "issue", "show", "1"); code != 0 || stdout != original {
				t.Fatalf("show = %d, stdout %q, want %q, stderr %s", code, stdout, original, stderr)
			}
		})
	}

	if code, _, stderr := run("-db", path, "issue", "update", "-title", "Gate", "2"); code != 1 {
		t.Fatalf("update absent = %d, stderr %s", code, stderr)
	}
}

func TestRunIssueDelete(t *testing.T) {
	path := filepath.Join(t.TempDir(), "orke.db")
	for _, args := range [][]string{
		{"issue", "create", "-title", "Door", "-description", "stuck"},
		{"issue", "create", "-title", "Window", "-description", "draft"},
		{"log", "-actor", "Ada", "-body", "first note", "1"},
		{"log", "-actor", "Bea", "-body", "second note", "2"},
	} {
		if code, _, stderr := run(append([]string{"-db", path}, args...)...); code != 0 {
			t.Fatalf("Run(%q) = %d, stderr %s", args, code, stderr)
		}
	}

	if code, stdout, stderr := run("-db", path, "issue", "delete", "1"); code != 0 || stdout != "" {
		t.Fatalf("delete = %d, stdout %q, stderr %s", code, stdout, stderr)
	}
	if code, stdout, stderr := run("-db", path, "issue", "show", "1"); code != 1 || stdout != "" {
		t.Fatalf("show deleted = %d, stdout %q, stderr %s", code, stdout, stderr)
	}
	if code, stdout, stderr := run("-db", path, "issue", "list"); code != 0 || stdout != "2\tBacklog\tWindow\n" {
		t.Fatalf("list = %d, stdout %q, stderr %s", code, stdout, stderr)
	}
	code, stdout, stderr := run("-db", path, "issue", "show", "2")
	if code != 0 || !strings.Contains(stdout, "\tBea\nsecond note\n") || strings.Contains(stdout, "first note") {
		t.Fatalf("show second = %d, stdout %q, stderr %s", code, stdout, stderr)
	}
	if code, _, stderr := run("-db", path, "issue", "delete", "1"); code != 1 {
		t.Fatalf("second delete = %d, stderr %s", code, stderr)
	}
	if code, _, stderr := run("-db", path, "issue", "delete", "9"); code != 1 {
		t.Fatalf("delete absent = %d, stderr %s", code, stderr)
	}
}

func TestRunIssueUpdateAndDeleteDone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "orke.db")
	if code, _, stderr := run("-db", path, "issue", "create", "-title", "Door", "-description", "stuck"); code != 0 {
		t.Fatalf("create = %d, stderr %s", code, stderr)
	}
	if code, _, stderr := run("-db", path, "status", "-actor", "Ada", "-status", "Done", "1"); code != 0 {
		t.Fatalf("done = %d, stderr %s", code, stderr)
	}
	if code, _, stderr := run("-db", path, "issue", "update", "-title", "Gate", "1"); code != 0 {
		t.Fatalf("update done = %d, stderr %s", code, stderr)
	}
	code, stdout, stderr := run("-db", path, "issue", "show", "1")
	if code != 0 || stdout != "id: 1\nstatus: Done\ntitle: Gate\ndescription:\nstuck\nlog:\n\n" {
		t.Fatalf("show = %d, stdout %q, stderr %s", code, stdout, stderr)
	}
	if code, _, stderr := run("-db", path, "issue", "delete", "1"); code != 0 {
		t.Fatalf("delete done = %d, stderr %s", code, stderr)
	}
	if code, _, _ := run("-db", path, "issue", "show", "1"); code != 1 {
		t.Fatalf("show deleted = %d", code)
	}
}

func TestRunIssueUpdateKeepsLease(t *testing.T) {
	path := filepath.Join(t.TempDir(), "orke.db")
	for _, args := range [][]string{
		{"issue", "create", "-title", "Door", "-description", "stuck"},
		{"status", "-actor", "Ada", "-status", "Ready", "1"},
		{"claim", "-actor", "Ada", "1"},
		{"log", "-actor", "Ada", "-body", "looking", "1"},
		{"issue", "update", "-title", "  Gate  ", "1"},
	} {
		if code, _, stderr := run(append([]string{"-db", path}, args...)...); code != 0 {
			t.Fatalf("Run(%q) = %d, stderr %s", args, code, stderr)
		}
	}
	code, stdout, stderr := run("-db", path, "issue", "show", "1")
	if code != 0 {
		t.Fatalf("show = %d, stderr %s", code, stderr)
	}
	for _, want := range []string{"status: In Progress\n", "title: Gate\n", "lease: Ada ", "description:\nstuck\n", "\tAda\nlooking\n"} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("stdout = %q, want %q", stdout, want)
		}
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

func storedProject(t *testing.T, path string, id int64) [3]string {
	t.Helper()
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var name string
	var lead, repo sql.NullString
	if err := db.QueryRow("SELECT name, lead, repo_url FROM project WHERE id = ?", id).Scan(&name, &lead, &repo); err != nil {
		t.Fatal(err)
	}
	return [3]string{name, lead.String, repo.String}
}

func TestRunProjectUpdate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "orke.db")
	for _, args := range [][]string{
		{"project", "create", "-name", "Lobby", "-lead", "Ada", "-repo", "https://example.test/orke"},
		{"issue", "create", "-title", "Door", "-description", "stuck"},
		{"issue", "attach", "-project", "1", "1"},
	} {
		if code, _, stderr := run(append([]string{"-db", path}, args...)...); code != 0 {
			t.Fatalf("Run(%q) = %d, stderr %s", args, code, stderr)
		}
	}
	steps := []struct {
		args []string
		want [3]string
	}{
		{[]string{"-name", "  Hall  "}, [3]string{"Hall", "Ada", "https://example.test/orke"}},
		{[]string{"-repo", " not a url"}, [3]string{"Hall", "Ada", " not a url"}},
		{[]string{"-lead", ""}, [3]string{"Hall", "", " not a url"}},
		{[]string{"-name", "Yard", "-lead", " Bea ", "-repo", ""}, [3]string{"Yard", "Bea", ""}},
	}
	for _, step := range steps {
		args := append(append([]string{"-db", path, "project", "update"}, step.args...), "1")
		if code, stdout, stderr := run(args...); code != 0 || stdout != "" {
			t.Fatalf("Run(%q) = %d, stdout %q, stderr %s", step.args, code, stdout, stderr)
		}
		if got := storedProject(t, path, 1); got != step.want {
			t.Fatalf("after %q project = %q, want %q", step.args, got, step.want)
		}
	}
	code, stdout, stderr := run("-db", path, "issue", "show", "1")
	if code != 0 || !strings.Contains(stdout, "project: 1\n") {
		t.Fatalf("show = %d, stdout %q, stderr %s", code, stdout, stderr)
	}
	if code, _, stderr := run("-db", path, "project", "update", "-name", "Hall", "2"); code != 1 {
		t.Fatalf("update absent = %d, stderr %s", code, stderr)
	}
}

func TestRunProjectUpdateRejectsBadName(t *testing.T) {
	path := filepath.Join(t.TempDir(), "orke.db")
	if code, _, stderr := run("-db", path, "project", "create", "-name", "Lobby", "-lead", "Ada", "-repo", "r"); code != 0 {
		t.Fatalf("create = %d, stderr %s", code, stderr)
	}
	want := [3]string{"Lobby", "Ada", "r"}
	for _, name := range []string{"   ", "first\nsecond"} {
		code, stdout, stderr := run("-db", path, "project", "update", "-name", name, "-lead", "Bea", "1")
		if code != 2 || stdout != "" {
			t.Fatalf("update -name %q = %d, stdout %q, stderr %s", name, code, stdout, stderr)
		}
		if got := storedProject(t, path, 1); got != want {
			t.Fatalf("after -name %q project = %q, want %q", name, got, want)
		}
	}
}

func TestRunProjectDelete(t *testing.T) {
	path := filepath.Join(t.TempDir(), "orke.db")
	for _, args := range [][]string{
		{"project", "create", "-name", "Lobby"},
		{"project", "create", "-name", "Yard"},
		{"issue", "create", "-title", "Door", "-description", "stuck"},
		{"issue", "create", "-title", "Gate", "-description", "open"},
		{"status", "-actor", "Ada", "-status", "Ready", "1"},
		{"log", "-actor", "Ada", "-body", "first note", "1"},
		{"issue", "attach", "-project", "1", "1"},
		{"claim", "-actor", "Ada", "1"},
		{"issue", "attach", "-project", "2", "2"},
	} {
		if code, _, stderr := run(append([]string{"-db", path}, args...)...); code != 0 {
			t.Fatalf("Run(%q) = %d, stderr %s", args, code, stderr)
		}
	}

	if code, stdout, stderr := run("-db", path, "project", "delete", "1"); code != 0 || stdout != "" {
		t.Fatalf("delete = %d, stdout %q, stderr %s", code, stdout, stderr)
	}
	code, stdout, stderr := run("-db", path, "issue", "show", "1")
	if code != 0 || strings.Contains(stdout, "project:") || !strings.Contains(stdout, "lease: Ada ") || !strings.Contains(stdout, "\tAda\nfirst note\n") {
		t.Fatalf("show detached = %d, stdout %q, stderr %s", code, stdout, stderr)
	}
	if code, stdout, stderr := run("-db", path, "issue", "list"); code != 0 || stdout != "1\tIn Progress\tDoor\n2\tBacklog\tGate\n" {
		t.Fatalf("list = %d, stdout %q, stderr %s", code, stdout, stderr)
	}
	code, stdout, stderr = run("-db", path, "issue", "show", "2")
	if code != 0 || !strings.Contains(stdout, "project: 2\n") {
		t.Fatalf("show other = %d, stdout %q, stderr %s", code, stdout, stderr)
	}
	if code, _, stderr := run("-db", path, "project", "delete", "1"); code != 1 {
		t.Fatalf("second delete = %d, stderr %s", code, stderr)
	}
}

func TestRunProjectListAndShow(t *testing.T) {
	path := filepath.Join(t.TempDir(), "orke.db")

	if code, stdout, stderr := run("-db", path, "project", "list"); code != 0 || stdout != "" {
		t.Fatalf("empty list = %d, stdout %q, stderr %s", code, stdout, stderr)
	}
	if code, stdout, stderr := run("-db", path, "project", "create", "-name", "Lobby", "-lead", "Ada", "-repo", "https://example.test/orke"); code != 0 || stdout != "1\n" {
		t.Fatalf("create lobby = %d, stdout %q, stderr %s", code, stdout, stderr)
	}
	if code, stdout, stderr := run("-db", path, "project", "create", "-name", "Yard"); code != 0 || stdout != "2\n" {
		t.Fatalf("create yard = %d, stdout %q, stderr %s", code, stdout, stderr)
	}

	code, stdout, stderr := run("-db", path, "project", "list")
	want := "1\tLobby\n2\tYard\n"
	if code != 0 || stdout != want {
		t.Fatalf("list = %d, stdout %q, want %q, stderr %s", code, stdout, want, stderr)
	}

	code, stdout, stderr = run("-db", path, "project", "show", "1")
	want = "name: Lobby\nlead: Ada\nrepo: https://example.test/orke\nissues: 0\n"
	if code != 0 || stdout != want {
		t.Fatalf("show lobby = %d, stdout %q, want %q, stderr %s", code, stdout, want, stderr)
	}

	code, stdout, stderr = run("-db", path, "project", "show", "2")
	want = "name: Yard\nlead: \nrepo: \nissues: 0\n"
	if code != 0 || stdout != want {
		t.Fatalf("show yard = %d, stdout %q, want %q, stderr %s", code, stdout, want, stderr)
	}

	code, stdout, stderr = run("-db", path, "project", "show", "9")
	if code != 1 || stdout != "" {
		t.Fatalf("show absent = %d, stdout %q, stderr %s", code, stdout, stderr)
	}
	if !strings.Contains(stderr, "not found") {
		t.Fatalf("stderr = %q", stderr)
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

func TestRunRejectsActorLineBreaks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "orke.db")
	if code, _, stderr := run("-db", path, "issue", "create", "-title", "Door", "-description", "stuck"); code != 0 {
		t.Fatalf("create = %d, stderr %s", code, stderr)
	}
	if code, _, stderr := run("-db", path, "status", "-actor", "Ada", "-status", "Ready", "1"); code != 0 {
		t.Fatalf("ready = %d, stderr %s", code, stderr)
	}

	const ready = "1\tReady\tDoor\n"
	for _, actor := range []string{"Ada\tBea", "Ada\nBea", "Ada\rBea"} {
		for _, args := range [][]string{
			{"claim", "-actor", actor, "1"},
			{"renew", "-actor", actor, "1"},
			{"release", "-actor", actor, "1"},
			{"log", "-actor", actor, "-body", "note", "1"},
			{"status", "-actor", actor, "-status", "In Progress", "1"},
		} {
			code, stdout, stderr := run(append([]string{"-db", path}, args...)...)
			if code != 2 || stdout != "" {
				t.Fatalf("Run(%q) = %d, stdout %q, stderr %s", args, code, stdout, stderr)
			}
		}
		if code, stdout, stderr := run("-db", path, "issue", "list"); code != 0 || stdout != ready {
			t.Fatalf("after %q list = %d, stdout %q, stderr %s", actor, code, stdout, stderr)
		}
	}

	if code, _, stderr := run("-db", path, "claim", "-actor", "Ada Bea", "1"); code != 0 {
		t.Fatalf("claim = %d, stderr %s", code, stderr)
	}
	if code, _, stderr := run("-db", path, "log", "-actor", "Ada Bea", "-body", "note", "1"); code != 0 {
		t.Fatalf("log = %d, stderr %s", code, stderr)
	}
	code, stdout, stderr := run("-db", path, "issue", "show", "1")
	if code != 0 || !strings.Contains(stdout, "lease: Ada Bea ") || !strings.Contains(stdout, "\tAda Bea\nnote\n") {
		t.Fatalf("show = %d, stdout %q, stderr %s", code, stdout, stderr)
	}

	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE issue SET lease_actor = ? WHERE id = 1`, "Ada\nBea"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	if code, stdout, stderr := run("-db", path, "issue", "list"); code != 0 || stdout != "1\tIn Progress\tDoor\n" {
		t.Fatalf("list stored = %d, stdout %q, stderr %s", code, stdout, stderr)
	}
	code, stdout, stderr = run("-db", path, "issue", "list", "-long")
	if code != 0 || !strings.Contains(stdout, "Ada\nBea") || !strings.Contains(stdout, "\tDoor\t") {
		t.Fatalf("list -long stored = %d, stdout %q, stderr %s", code, stdout, stderr)
	}
}

func TestRunWaiting(t *testing.T) {
	path := filepath.Join(t.TempDir(), "orke.db")
	if code, _, stderr := run("-db", path, "issue", "create", "-title", "Door", "-description", "stuck"); code != 0 {
		t.Fatalf("create = %d, stderr %s", code, stderr)
	}
	if code, _, stderr := run("-db", path, "status", "-actor", "Ada", "-status", "Ready", "1"); code != 0 {
		t.Fatalf("ready = %d, stderr %s", code, stderr)
	}
	if code, _, stderr := run("-db", path, "claim", "-actor", "Ada", "1"); code != 0 {
		t.Fatalf("claim = %d, stderr %s", code, stderr)
	}
	if code, _, stderr := run("-db", path, "status", "-actor", "Bea", "-status", "Waiting", "-note", "    review\n", "1"); code != 0 {
		t.Fatalf("waiting = %d, stderr %s", code, stderr)
	}
	code, stdout, stderr := run("-db", path, "issue", "show", "1")
	if code != 0 || !strings.Contains(stdout, "status: Waiting\n") || strings.Contains(stdout, "lease:") || strings.Contains(stdout, "\torke\n") || !strings.Contains(stdout, "    review\n") {
		t.Fatalf("show waiting = %d, stdout %q, stderr %s", code, stdout, stderr)
	}
	if code, _, stderr := run("-db", path, "claim", "-actor", "Ada", "1"); code != 1 || !strings.Contains(stderr, "not ready") {
		t.Fatalf("claim waiting = %d, stderr %s", code, stderr)
	}

	if code, _, stderr := run("-db", path, "issue", "create", "-title", "Window", "-description", "draft"); code != 0 {
		t.Fatalf("create window = %d, stderr %s", code, stderr)
	}
	if code, _, stderr := run("-db", path, "status", "-actor", "Ada", "-status", "Waiting", "2"); code != 0 {
		t.Fatalf("waiting without note = %d, stderr %s", code, stderr)
	}
	code, stdout, stderr = run("-db", path, "issue", "show", "2")
	if code != 0 || !strings.HasSuffix(stdout, "description:\ndraft\nlog:\n\n") || strings.Contains(stdout, "lease:") {
		t.Fatalf("show quiet = %d, stdout %q, stderr %s", code, stdout, stderr)
	}
	if code, _, stderr := run("-db", path, "status", "-actor", "Ada", "-status", "Ready", "2"); code != 0 {
		t.Fatalf("ready again = %d, stderr %s", code, stderr)
	}
	if code, _, stderr := run("-db", path, "claim", "-actor", "Ada", "2"); code != 0 {
		t.Fatalf("claim after waiting = %d, stderr %s", code, stderr)
	}
	code, stdout, stderr = run("-db", path, "issue", "show", "2")
	if code != 0 || !strings.Contains(stdout, "status: In Progress\n") || !strings.Contains(stdout, "lease: Ada ") {
		t.Fatalf("show claimed = %d, stdout %q, stderr %s", code, stdout, stderr)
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

const wantGuide = "# orke\n" +
	"\n" +
	"orke is a place where agents and humans coordinate work, a mix of a ticketing system and a communication board. When a project uses orke, the agent uses it and does not avoid or skip it.\n" +
	"\n" +
	"## When to use orke\n" +
	"\n" +
	"Use orke for a piece of work that needs a title, a description, a status, and a log. One install keeps one SQLite file. An actor is a display name. People and agents are the same kind of actor. There are no tokens.\n" +
	"\n" +
	"## How to choose and claim\n" +
	"\n" +
	"Scan the summary first instead of reading every open issue. Run `orke project show ID` (or `orke issue list -project ID -open -json` or `orke issue list -long`) to see statuses, lease holders, lease expiries, and latest log entries. Then run `orke issue show ID` (or `orke issue show -last N ID` when a log is long) only for the issues relevant to your decision. Pick the issue that most advances the work. There is no queue. There is no block.\n" +
	"\n" +
	"The issue must be Ready. Claim it by name. Claiming sets In Progress and holds a lease. The default lease is 15 minutes. `-lease` sets a Go duration from 1 minute to 12 hours. A pause longer than a working session is Waiting, not a lease. Leave Waiting alone. Waiting is paused on a person, a review, or an external step, and another agent must not pick it up.\n" +
	"\n" +
	"Write the log as the work goes.\n" +
	"\n" +
	"`orke claim -actor NAME [-lease DURATION] ISSUE` takes the lease. ISSUE is an id, or a title when that title matches one issue. One actor can hold any number of leases. If the issue is not Ready, claim reports its current status, and when In Progress names the lease holder and expiry.\n" +
	"\n" +
	"`orke renew -actor NAME [-lease DURATION] [-json] ISSUE [ISSUE...]` starts the lease from now for one or more issues. The actor must hold each lease. Each issue is checked independently; expired leases report that the issue is Ready and must be claimed again, and leases held by someone else name the current holder. Renew without `-lease` is 15 minutes from now, and that can shorten a longer lease.\n" +
	"\n" +
	"`orke release -actor NAME ISSUE` clears the lease and returns the issue to Ready. Any actor can release it. When a lease runs out, the issue returns to Ready and the log stays. Expiry appends one line from the actor orke. Expiry does not set Waiting.\n" +
	"\n" +
	"## The log\n" +
	"\n" +
	"Every issue has a log from the moment it is created. Each entry is an actor name, a time, and a Markdown body. The log is the conversation about that work. Any actor can write an entry.\n" +
	"\n" +
	"`orke log -actor NAME -body MARKDOWN ISSUE` appends one entry and prints a confirmation line stating whether the lease changed. The body is stored as given. `-body -` reads stdin until EOF. `-body-file PATH` reads the file. Passing `-body` and `-body-file` together is a usage error. A missing file is a usage error and names the path. A log by the actor who holds the lease moves the expiry to 15 minutes from now when that is later. A longer lease is left as it is. A log on Ready or In Progress by an actor who does not hold the lease still writes the entry and prints one warning. A log on Waiting, Backlog, or Done writes the entry and prints no warning.\n" +
	"\n" +
	"## Done stays Done\n" +
	"\n" +
	"Statuses are Backlog, Ready, In Progress, Waiting, Done, and Canceled. Any actor can set any status except leaving Done. A follow-up is a new issue. A note on cancel is encouraged. When the work is paused on a person, a review, or an external step, set Waiting. Setting Waiting clears the lease. Waiting can move to Backlog, Ready, In Progress, or Canceled. When the wait is over, set Ready and claim it.\n" +
	"\n" +
	"`orke status -actor NAME -status STATUS [-note TEXT] ISSUE` sets the status. When the status is Canceled or Waiting and the note is not blank, the note is a log entry.\n" +
	"\n" +
	"## Commands\n" +
	"\n" +
	"Read commands (`issue list`, `issue show`, `project list`, `project show`, and `db`) open the database read-only and never create or modify it. Flags accept either `-flag` or `--flag`. `claim`, `renew`, `release`, `log`, and `status` also work under `orke issue`.\n" +
	"\n" +
	"`orke issue create -title T -description D [-project ID] [-status STATUS] [-json]` stores an issue and prints its id. The title is one line and is trimmed. The description is Markdown and is stored as given. `-description -` reads stdin until EOF. `-description-file PATH` reads the file. Passing `-description` and `-description-file` together is a usage error. A missing file is a usage error and names the path. `-project ID` attaches the new issue to an existing project. A new issue starts in Backlog unless `-status` sets another status. `-json` prints one JSON object.\n" +
	"\n" +
	"`orke issue list [-long] [-project ID] [-status STATUS] [-open] [-json]` prints one line per issue, ordered by id. By default each line is the id, the status, and the title, separated by tabs. `-long` adds lease actor, lease expiry, and log count. `-project` filters to one project, `-status` filters to one effective status, and `-open` excludes Done and Canceled. `-json` prints one JSON array with each issue's project, lease, log count, and complete latest log entry.\n" +
	"\n" +
	"`orke issue show [-last N] [-json] ID` prints the id, the status, the title, the description, and the log. When the issue is in a project, the output includes that project id. `-last N` shows only the last N complete log entries. `-json` prints one JSON object.\n" +
	"\n" +
	"`orke issue update [-title T] [-description D] ID` changes the title, the description, or both. The title is one line and is trimmed. The description is stored as given. A description that is blank after trimming is rejected. `-description -` reads stdin until EOF. `-description-file PATH` reads the file. Passing `-description` and `-description-file` together is a usage error. A missing file is a usage error and names the path.\n" +
	"\n" +
	"`orke issue delete ID` removes the issue and its log. Any actor can update or delete an issue. The reference is the id.\n" +
	"\n" +
	"`orke project create -name NAME [-lead LEAD] [-repo URL] [-json]` stores a project and prints its id. The name is required. The lead and the repository URL are optional. The URL is stored and nothing is read from it. `-json` prints one JSON object.\n" +
	"\n" +
	"`orke project list [-json]` prints one line per project, ordered by id, with no header. Each line holds the id and the name, separated by a tab. The lead and the repository URL are not on this list. `-json` prints one JSON array.\n" +
	"\n" +
	"`orke project show [-json] ID` prints the name, the lead, the repository URL, issue counts by status, and one summary line per issue with its lease holder, expiry, and latest log preview. A missing lead or repository URL still prints its line. `-json` prints one JSON object including each issue's complete latest log entry.\n" +
	"\n" +
	"`orke project update [-name NAME] [-lead LEAD] [-repo URL] ID` changes the name, the lead, the repository URL, or any of them. The name is one line and is trimmed. An omitted flag leaves that field unchanged. A blank lead or a blank repository URL clears that field. The URL is stored and nothing is read from it.\n" +
	"\n" +
	"`orke project delete ID` removes the project. Issues that were in it stay, with no project. Any actor can update or delete a project. The reference is the id.\n" +
	"\n" +
	"`orke issue attach -project PROJECT ID` puts the issue in that project. An issue is in at most one project. A later attach moves it.\n" +
	"\n" +
	"`orke db [-json]` prints the selected database path, its source, whether it exists, whether it is readable and writable, and its schema version without opening it for writing.\n" +
	"\n" +
	"`orke version` (or `orke -version`) prints the installed version and source revision without opening the database.\n" +
	"\n" +
	"`orke skill install` writes this guide into each detected host skill directory and into `~/.agents/skills/orke`. A host is Claude, Cursor, Codex, or Copilot, and it is detected when its home directory exists. The command stamps the version and writes a marker. It refuses to replace a directory it did not write. `orke skill check` compares the installed files with this binary. `-agent NAME` selects one host. The shared directory is still written. `-json` prints one JSON array.\n" +
	"\n" +
	"`-db path` selects the SQLite file. It can come before the command or after it. When `-db` is omitted and `ORKE_DB` is set and not empty, that path is the file. The default file is `orke/orke.db` under the user config directory.\n" +
	"\n" +
	"A usage error exits 2. A database error or an absent id exits 1.\n"

func TestRunGuidePrintsMarkdownWithoutDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "orke.db")

	code, stdout, stderr := run("-db", path, "guide")
	if code != 0 {
		t.Fatalf("Run(-db guide) = %d, stderr %s", code, stderr)
	}
	if !strings.Contains(stdout, "\nWrite the log as the work goes.\n") {
		t.Fatalf("stdout = %q, want the log sentence", stdout)
	}
	const purpose = "orke is a place where agents and humans coordinate work, a mix of a ticketing system and a communication board."
	const rule = "When a project uses orke, the agent uses it and does not avoid or skip it."
	if !strings.Contains(stdout, purpose) || !strings.Contains(stdout, rule) {
		t.Fatalf("stdout = %q, want the purpose and the rule", stdout)
	}
	if strings.Index(stdout, purpose) > strings.Index(stdout, "## When to use orke") {
		t.Fatalf("stdout = %q, want the purpose before When to use orke", stdout)
	}
	if stdout != wantGuide {
		t.Fatalf("stdout = %q", stdout)
	}
	if stderr != "" {
		t.Fatalf("stderr = %q", stderr)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("guide created a database: %v", err)
	}
}

func TestRunGuideWithoutDBFlag(t *testing.T) {
	config := isolatedConfigDir(t)

	code, stdout, stderr := run("guide")
	if code != 0 {
		t.Fatalf("Run(guide) = %d, stderr %s", code, stderr)
	}
	if stdout != wantGuide {
		t.Fatalf("stdout = %q", stdout)
	}
	if stderr != "" {
		t.Fatalf("stderr = %q", stderr)
	}
	if _, err := os.Stat(filepath.Join(config, "orke", "orke.db")); !os.IsNotExist(err) {
		t.Fatalf("guide created a database: %v", err)
	}
}

func TestRunGuideUsage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "orke.db")
	cases := []struct {
		name string
		args []string
		code int
		want []string
	}{
		{"extra argument", []string{"guide", "extra"}, 2, []string{`unexpected argument "extra"`, "orke guide"}},
		{"help", []string{"guide", "-h"}, 0, []string{"Run orke guide for how an agent uses orke."}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, stdout, stderr := run(append([]string{"-db", path}, tc.args...)...)
			if code != tc.code {
				t.Fatalf("Run(%q) = %d, stderr %s", tc.args, code, stderr)
			}
			for _, want := range tc.want {
				if !strings.Contains(stderr, want) {
					t.Fatalf("stderr = %q, want %q", stderr, want)
				}
			}
			if stdout != "" {
				t.Fatalf("stdout = %q", stdout)
			}
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatalf("guide usage created a database: %v", err)
			}
		})
	}
}

func TestRunUsagePointsAtGuide(t *testing.T) {
	isolatedConfigDir(t)
	const want = "Run orke guide for how an agent uses orke."

	if code, _, stderr := run(); code != 2 || !strings.Contains(stderr, want) {
		t.Fatalf("Run() = %d, stderr %q", code, stderr)
	}
	if code, _, stderr := run("-h"); code != 0 || !strings.Contains(stderr, want) {
		t.Fatalf("Run(-h) = %d, stderr %q", code, stderr)
	}
}

func TestReadmeOpensWithPurpose(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller(0) failed")
	}
	readme := readFile(t, filepath.Join(filepath.Dir(file), "..", "..", "README.md"))

	const want = "# orke\n" +
		"\n" +
		"orke is a place where agents and humans coordinate work, a mix of a ticketing system and a communication board.\n" +
		"\n" +
		"One install, one SQLite file.\n"
	if !strings.HasPrefix(readme, want) {
		t.Fatalf("README = %q, want prefix %q", readme, want)
	}
	for _, s := range []string{"go build -o orke ./cmd/orke", "orke skill install"} {
		if !strings.Contains(readme, s) {
			t.Fatalf("README = %q, want %q", readme, s)
		}
	}
	if strings.Contains(readme, "does not avoid or skip it") {
		t.Fatalf("README = %q, want no agent rule", readme)
	}
}

func isolatedHome(t *testing.T) string {
	t.Helper()
	isolatedConfigDir(t)
	home := os.Getenv("HOME")
	t.Setenv("USERPROFILE", home)
	return home
}

func wantSkillVersion() string {
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" {
		return info.Main.Version
	}
	return "devel"
}

func wantSkillDoc(guide string) string {
	return "---\n" +
		"name: orke\n" +
		"description: \"Read open issues, claim the one that most advances the work, write the log as the work goes, set Waiting when the work is paused, set Ready and claim it when the wait is over, and leave Done and Waiting alone.\"\n" +
		"version: \"" + wantSkillVersion() + "\"\n" +
		"---\n" +
		"\n" +
		guide
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func tree(t *testing.T, root string) []string {
	t.Helper()
	var paths []string
	err := filepath.WalkDir(root, func(path string, _ fs.DirEntry, err error) error {
		if err != nil || path == root {
			return err
		}
		rel, err := filepath.Rel(root, path)
		paths = append(paths, filepath.ToSlash(rel))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return paths
}

func TestRunSkillInstallWritesDetectedHosts(t *testing.T) {
	home := isolatedHome(t)
	work := t.TempDir()
	t.Chdir(work)
	for _, dir := range []string{".cursor", ".claude"} {
		if err := os.Mkdir(filepath.Join(home, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, filepath.Join(home, "AGENTS.md"), "home rules\n")
	writeFile(t, filepath.Join(work, "AGENTS.md"), "work rules\n")
	db := filepath.Join(t.TempDir(), "orke.db")
	claude := filepath.Join(home, ".claude", "skills", "orke")
	cursor := filepath.Join(home, ".cursor", "skills", "orke")
	shared := filepath.Join(home, ".agents", "skills", "orke")

	code, stdout, stderr := run("-db", db, "skill", "install")
	want := "installed\tclaude\t" + claude + "\ninstalled\tcursor\t" + cursor + "\ninstalled\tagents\t" + shared + "\n"
	if code != 0 || stdout != want {
		t.Fatalf("install = %d, stdout %q, want %q, stderr %s", code, stdout, want, stderr)
	}

	_, guide, _ := run("guide")
	for _, dir := range []string{claude, cursor, shared} {
		skill := readFile(t, filepath.Join(dir, "SKILL.md"))
		if !strings.Contains(skill, guide) || !strings.Contains(skill, "version: \""+wantSkillVersion()+"\"\n") || skill != wantSkillDoc(guide) {
			t.Fatalf("%s SKILL.md = %q", dir, skill)
		}
		if marker := readFile(t, filepath.Join(dir, ".orke-skill")); marker != "orke\n"+wantSkillVersion()+"\n" {
			t.Fatalf("%s marker = %q", dir, marker)
		}
	}
	wantTree := []string{
		".agents", ".agents/skills", ".agents/skills/orke", ".agents/skills/orke/.orke-skill", ".agents/skills/orke/SKILL.md",
		".claude", ".claude/skills", ".claude/skills/orke", ".claude/skills/orke/.orke-skill", ".claude/skills/orke/SKILL.md",
		".cursor", ".cursor/skills", ".cursor/skills/orke", ".cursor/skills/orke/.orke-skill", ".cursor/skills/orke/SKILL.md",
		"AGENTS.md",
	}
	if got := tree(t, home); !slices.Equal(got, wantTree) {
		t.Fatalf("home = %q, want %q", got, wantTree)
	}
	if got := tree(t, work); !slices.Equal(got, []string{"AGENTS.md"}) {
		t.Fatalf("work = %q", got)
	}
	if got := readFile(t, filepath.Join(home, "AGENTS.md")); got != "home rules\n" {
		t.Fatalf("home AGENTS.md = %q", got)
	}
	if got := readFile(t, filepath.Join(work, "AGENTS.md")); got != "work rules\n" {
		t.Fatalf("work AGENTS.md = %q", got)
	}
	if _, err := os.Stat(db); !os.IsNotExist(err) {
		t.Fatalf("install created a database: %v", err)
	}
}

func TestRunSkillInstallRefusesForeignDirectory(t *testing.T) {
	home := isolatedHome(t)
	cursor := filepath.Join(home, ".cursor", "skills", "orke")
	shared := filepath.Join(home, ".agents", "skills", "orke")
	writeFile(t, filepath.Join(cursor, "SKILL.md"), "foreign\n")

	code, stdout, stderr := run("skill", "install")
	want := "refused\tcursor\t" + cursor + "\ninstalled\tagents\t" + shared + "\n"
	if code != 1 || stdout != want {
		t.Fatalf("install = %d, stdout %q, want %q, stderr %s", code, stdout, want, stderr)
	}
	if got := readFile(t, filepath.Join(cursor, "SKILL.md")); got != "foreign\n" {
		t.Fatalf("foreign SKILL.md = %q", got)
	}
	if _, err := os.Stat(filepath.Join(cursor, ".orke-skill")); !os.IsNotExist(err) {
		t.Fatalf("refused directory got a marker: %v", err)
	}
	_, guide, _ := run("guide")
	if got := readFile(t, filepath.Join(shared, "SKILL.md")); got != wantSkillDoc(guide) {
		t.Fatalf("shared SKILL.md = %q", got)
	}
}

func TestRunSkillCheckReportsEachState(t *testing.T) {
	home := isolatedHome(t)
	if err := os.Mkdir(filepath.Join(home, ".cursor"), 0o755); err != nil {
		t.Fatal(err)
	}
	cursor := filepath.Join(home, ".cursor", "skills", "orke")
	shared := filepath.Join(home, ".agents", "skills", "orke")
	lines := func(cursorStatus, sharedStatus string) string {
		return cursorStatus + "\tcursor\t" + cursor + "\n" + sharedStatus + "\tagents\t" + shared + "\n"
	}
	step := func(cmd string, wantCode int, want string) {
		t.Helper()
		code, stdout, stderr := run("skill", cmd)
		if code != wantCode || stdout != want {
			t.Fatalf("%s = %d, stdout %q, want %d %q, stderr %s", cmd, code, stdout, wantCode, want, stderr)
		}
	}
	_, guide, _ := run("guide")

	step("install", 0, lines("installed", "installed"))
	step("check", 0, lines("current", "current"))
	step("install", 0, lines("current", "current"))

	writeFile(t, filepath.Join(cursor, "SKILL.md"), "edited\n")
	step("check", 1, lines("drift", "current"))
	if got := readFile(t, filepath.Join(cursor, "SKILL.md")); got != "edited\n" {
		t.Fatalf("check rewrote SKILL.md: %q", got)
	}
	step("install", 0, lines("installed", "current"))
	if got := readFile(t, filepath.Join(cursor, "SKILL.md")); got != wantSkillDoc(guide) {
		t.Fatalf("reinstalled SKILL.md = %q", got)
	}

	if err := os.Remove(filepath.Join(cursor, ".orke-skill")); err != nil {
		t.Fatal(err)
	}
	step("check", 1, lines("refused", "current"))
	if _, err := os.Stat(filepath.Join(cursor, ".orke-skill")); !os.IsNotExist(err) {
		t.Fatalf("check wrote a marker: %v", err)
	}

	if err := os.RemoveAll(cursor); err != nil {
		t.Fatal(err)
	}
	step("check", 1, lines("missing", "current"))
	if _, err := os.Stat(cursor); !os.IsNotExist(err) {
		t.Fatalf("check created the directory: %v", err)
	}
}

func TestRunSkillAgentSelectsOneHost(t *testing.T) {
	home := isolatedHome(t)
	for _, dir := range []string{".cursor", ".claude"} {
		if err := os.Mkdir(filepath.Join(home, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cursor := filepath.Join(home, ".cursor", "skills", "orke")
	shared := filepath.Join(home, ".agents", "skills", "orke")

	code, stdout, stderr := run("skill", "install", "--agent", "cursor")
	want := "installed\tcursor\t" + cursor + "\ninstalled\tagents\t" + shared + "\n"
	if code != 0 || stdout != want {
		t.Fatalf("install = %d, stdout %q, want %q, stderr %s", code, stdout, want, stderr)
	}
	readFile(t, filepath.Join(cursor, "SKILL.md"))
	readFile(t, filepath.Join(shared, "SKILL.md"))
	if _, err := os.Stat(filepath.Join(home, ".claude", "skills")); !os.IsNotExist(err) {
		t.Fatalf("install --agent cursor wrote claude: %v", err)
	}

	code, stdout, stderr = run("skill", "check", "--agent", "agents")
	if want := "current\tagents\t" + shared + "\n"; code != 0 || stdout != want {
		t.Fatalf("check --agent agents = %d, stdout %q, want %q, stderr %s", code, stdout, want, stderr)
	}

	home = isolatedHome(t)
	cursor = filepath.Join(home, ".cursor", "skills", "orke")
	shared = filepath.Join(home, ".agents", "skills", "orke")
	code, stdout, stderr = run("skill", "install", "--agent", "cursor")
	want = "installed\tcursor\t" + cursor + "\ninstalled\tagents\t" + shared + "\n"
	if code != 0 || stdout != want {
		t.Fatalf("install --agent cursor without a host dir = %d, stdout %q, want %q, stderr %s", code, stdout, want, stderr)
	}
	readFile(t, filepath.Join(cursor, "SKILL.md"))
	if _, err := os.Stat(filepath.Join(home, ".claude")); !os.IsNotExist(err) {
		t.Fatalf("install --agent cursor created claude: %v", err)
	}
}

func TestRunSkillCheckJSON(t *testing.T) {
	isolatedHome(t)
	home := filepath.Join(t.TempDir(), "a&b")
	if err := os.MkdirAll(filepath.Join(home, ".cursor"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(home, ".claude"), "not a directory\n")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	code, stdout, stderr := run("skill", "check", "--json")
	if code != 1 || !strings.HasPrefix(stdout, "[") || !strings.HasSuffix(stdout, "]\n") || !strings.Contains(stdout, "a&b") {
		t.Fatalf("check --json = %d, stdout %q, stderr %s", code, stdout, stderr)
	}
	var got []map[string]string
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatal(err)
	}
	want := []map[string]string{
		{"agent": "cursor", "path": filepath.Join(home, ".cursor", "skills", "orke"), "status": "missing"},
		{"agent": "agents", "path": filepath.Join(home, ".agents", "skills", "orke"), "status": "missing"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("check --json = %v, want %v", got, want)
	}
}

func TestRunSkillUsageWritesNothing(t *testing.T) {
	home := isolatedHome(t)
	if err := os.Mkdir(filepath.Join(home, ".cursor"), 0o755); err != nil {
		t.Fatal(err)
	}
	db := filepath.Join(t.TempDir(), "orke.db")
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"unknown agent", []string{"skill", "install", "--agent", "nope"}, `unknown agent "nope"`},
		{"no subcommand", []string{"skill"}, "orke skill install [-agent NAME] [-json]"},
		{"unknown subcommand", []string{"skill", "remove"}, `unknown command "skill remove"`},
		{"extra argument", []string{"skill", "install", "extra"}, `unexpected argument "extra"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, stdout, stderr := run(append([]string{"-db", db}, tc.args...)...)
			if code != 2 || !strings.Contains(stderr, tc.want) {
				t.Fatalf("Run(%q) = %d, stderr %q, want %q", tc.args, code, stderr, tc.want)
			}
			if stdout != "" {
				t.Fatalf("stdout = %q", stdout)
			}
			if got := tree(t, home); !slices.Equal(got, []string{".cursor"}) {
				t.Fatalf("home = %q", got)
			}
			if _, err := os.Stat(db); !os.IsNotExist(err) {
				t.Fatalf("usage error created a database: %v", err)
			}
		})
	}
}

func TestRunLease(t *testing.T) {
	path := filepath.Join(t.TempDir(), "orke.db")
	ready := func() string {
		t.Helper()
		code, stdout, stderr := run("-db", path, "issue", "create", "-title", "Door", "-description", "body")
		if code != 0 {
			t.Fatalf("create = %d, stderr %s", code, stderr)
		}
		id := strings.TrimSpace(stdout)
		if code, _, stderr = run("-db", path, "status", "-actor", "Ada", "-status", "Ready", id); code != 0 {
			t.Fatalf("ready = %d, stderr %s", code, stderr)
		}
		return id
	}

	id := ready()
	start := time.Now()
	code, stdout, stderr := run("-db", path, "claim", "-actor", "Ada", "Door")
	if code != 0 || stderr != "" {
		t.Fatalf("default claim = %d, stderr %s", code, stderr)
	}
	stamp := parseLeaseLine(t, stdout, "claimed", id, "Ada", "15m")
	if !leaseNear(start, stamp, 15*time.Minute) {
		t.Fatalf("default until %q", stdout)
	}

	id = ready()
	start = time.Now()
	code, stdout, stderr = run("-db", path, "claim", "-actor", "Ada", "-lease", "2h", id)
	if code != 0 || stderr != "" {
		t.Fatalf("2h claim = %d, stderr %s", code, stderr)
	}
	claimed := parseLeaseLine(t, stdout, "claimed", id, "Ada", "2h")
	if !leaseNear(start, claimed, 2*time.Hour) {
		t.Fatalf("2h until %q", stdout)
	}
	if code, stdout, stderr = run("-db", path, "log", "-actor", "Ada", "-body", "working", id); code != 0 || stderr != "" || stdout != "logged on issue "+id+" by Ada; lease unchanged until "+claimed+"\n" {
		t.Fatalf("holder log = %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	code, show, stderr := run("-db", path, "issue", "show", id)
	if code != 0 || !strings.Contains(show, "lease: Ada "+claimed+"\n") {
		t.Fatalf("show after holder log = %d, stdout %q, stderr %s", code, show, stderr)
	}
	if code, stdout, stderr = run("-db", path, "log", "-actor", "Bea", "-body", "    go test ./...\n", id); code != 0 || stdout != "logged on issue "+id+" by Bea; lease unchanged\n" || stderr != "warning: Bea does not hold the lease\n" {
		t.Fatalf("non-holder log = %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	code, show, stderr = run("-db", path, "issue", "show", id)
	if code != 0 || !strings.Contains(show, "lease: Ada "+claimed+"\n") || !strings.Contains(show, "    go test ./...\n") {
		t.Fatalf("show after warning = %d, stdout %q, stderr %s", code, show, stderr)
	}

	id = ready()
	if code, _, stderr = run("-db", path, "claim", "-actor", "Ada", "-lease", "2h", id); code != 0 {
		t.Fatalf("claim for renew = %d, stderr %s", code, stderr)
	}
	start = time.Now()
	code, stdout, stderr = run("-db", path, "renew", "-actor", "Ada", id)
	if code != 0 || stderr != "" {
		t.Fatalf("renew without -lease = %d, stdout %q, stderr %s", code, stdout, stderr)
	}
	stamp = parseLeaseLine(t, stdout, "renewed", id, "Ada", "15m")
	if !leaseNear(start, stamp, 15*time.Minute) {
		t.Fatalf("renew until %q", stdout)
	}

	id = ready()
	start = time.Now()
	code, stdout, stderr = run("-db", path, "claim", "-actor", "Ada", "-lease", "90m", id)
	if code != 0 || stderr != "" {
		t.Fatalf("90m claim = %d, stderr %s", code, stderr)
	}
	stamp = parseLeaseLine(t, stdout, "claimed", id, "Ada", "90m")
	if !leaseNear(start, stamp, 90*time.Minute) {
		t.Fatalf("90m until %q", stdout)
	}

	id = ready()
	for _, args := range [][]string{
		{"-lease", "30s"},
		{"-lease", "13h"},
		{"-lease", "0s"},
		{"-lease=-1m"},
	} {
		code, stdout, stderr = run(append([]string{"-db", path, "claim", "-actor", "Ada"}, append(args, id)...)...)
		if code != 2 || stdout != "" || !strings.Contains(stderr, store.ErrLease.Error()) {
			t.Fatalf("claim %q = %d, stdout %q, stderr %q", args, code, stdout, stderr)
		}
	}
	code, show, stderr = run("-db", path, "issue", "show", id)
	if code != 0 || !strings.Contains(show, "status: Ready\n") || strings.Contains(show, "lease:") {
		t.Fatalf("show after rejected lease = %d, stdout %q, stderr %s", code, show, stderr)
	}

	id = ready()
	if code, _, stderr = run("-db", path, "claim", "-actor", "Ada", "-lease", "2h", id); code != 0 {
		t.Fatalf("claim before near log = %d, stderr %s", code, stderr)
	}
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE issue SET lease_until = ? WHERE id = ?`, time.Now().Add(time.Minute).UTC().UnixNano(), id); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	start = time.Now()
	if code, stdout, stderr = run("-db", path, "log", "-actor", "Ada", "-body", "still", id); code != 0 || stderr != "" || !strings.HasPrefix(stdout, "logged on issue "+id+" by Ada; lease extended until ") || !strings.HasSuffix(stdout, " (15m)\n") {
		t.Fatalf("near log = %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	code, show, stderr = run("-db", path, "issue", "show", id)
	if code != 0 {
		t.Fatalf("show near = %d, stderr %s", code, stderr)
	}
	if !leaseNear(start, leaseStamp(t, show), 15*time.Minute) {
		t.Fatalf("near until %q", show)
	}

	id = ready()
	if code, _, stderr = run("-db", path, "claim", "-actor", "Ada", id); code != 0 {
		t.Fatalf("claim before release = %d, stderr %s", code, stderr)
	}
	if code, stdout, stderr = run("-db", path, "release", "-actor", "Bea", id); code != 0 || stdout != "" {
		t.Fatalf("release = %d, stdout %q, stderr %s", code, stdout, stderr)
	}
	code, show, stderr = run("-db", path, "issue", "show", id)
	if code != 0 || !strings.Contains(show, "status: Ready\n") || strings.Contains(show, "expired") || strings.Contains(show, "\torke\n") {
		t.Fatalf("show release = %d, stdout %q, stderr %s", code, show, stderr)
	}

	id = ready()
	if code, _, stderr = run("-db", path, "claim", "-actor", "Ada", id); code != 0 {
		t.Fatalf("claim before expiry = %d, stderr %s", code, stderr)
	}
	db, err = store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE issue SET lease_until = ? WHERE id = ?`, time.Now().Add(-time.Second).UTC().UnixNano(), id); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	code, show, stderr = run("-db", path, "issue", "show", id)
	if code != 0 || !strings.Contains(show, "status: Ready\n") || strings.Contains(show, "lease:") || strings.Count(show, "\torke\n") != 1 || !strings.Contains(show, "lease for Ada expired; returned to Ready\n") {
		t.Fatalf("show expired = %d, stdout %q, stderr %s", code, show, stderr)
	}
	code, show, stderr = run("-db", path, "issue", "show", id)
	if code != 0 || strings.Count(show, "\torke\n") != 1 {
		t.Fatalf("second show expired = %d, stdout %q, stderr %s", code, show, stderr)
	}

	if code, _, stderr = run("-db", path, "log", "-actor", "Ada", "-lease", "2h", "-body", "nope", id); code != 2 {
		t.Fatalf("log -lease = %d, stderr %s", code, stderr)
	}
}

func parseLeaseLine(t *testing.T, stdout, verb, id, actor, length string) string {
	t.Helper()
	prefix := verb + " issue " + id + " as " + actor + " until "
	suffix := " (" + length + ")\n"
	if !strings.HasPrefix(stdout, prefix) || !strings.HasSuffix(stdout, suffix) || strings.Count(stdout, "\n") != 1 {
		t.Fatalf("%s line = %q", verb, stdout)
	}
	return strings.TrimSuffix(strings.TrimPrefix(stdout, prefix), suffix)
}

func leaseNear(start time.Time, stamp string, d time.Duration) bool {
	until, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(stamp))
	if err != nil {
		return false
	}
	return !until.Before(start.Add(d)) && !until.After(time.Now().Add(d))
}

func leaseStamp(t *testing.T, show string) string {
	t.Helper()
	const marker = "lease: Ada "
	at := strings.Index(show, marker)
	if at < 0 {
		t.Fatalf("show = %q", show)
	}
	stamp, _, found := strings.Cut(show[at+len(marker):], "\n")
	if !found {
		t.Fatalf("show = %q", show)
	}
	return stamp
}

func TestRunLogWarningFollowsStatus(t *testing.T) {
	path := filepath.Join(t.TempDir(), "orke.db")
	create := func(title string) string {
		t.Helper()
		code, stdout, stderr := run("-db", path, "issue", "create", "-title", title, "-description", "body")
		if code != 0 {
			t.Fatalf("create %s = %d, stderr %s", title, code, stderr)
		}
		return strings.TrimSpace(stdout)
	}
	set := func(id, status string) {
		t.Helper()
		if code, _, stderr := run("-db", path, "status", "-actor", "Ada", "-status", status, id); code != 0 {
			t.Fatalf("status %s = %d, stderr %s", status, code, stderr)
		}
	}

	backlog := create("Backlog work")
	ready := create("Ready work")
	set(ready, "Ready")
	waiting := create("Waiting work")
	set(waiting, "Waiting")
	done := create("Done work")
	set(done, "Done")
	canceled := create("Canceled work")
	set(canceled, "Canceled")

	cases := []struct {
		id   string
		body string
		warn bool
	}{
		{backlog, "backlog note", false},
		{ready, "ready note", true},
		{waiting, "waiting note", false},
		{done, "done note", false},
		{canceled, "canceled note", false},
	}
	for _, tc := range cases {
		code, stdout, stderr := run("-db", path, "log", "-actor", "Ada", "-body", tc.body, tc.id)
		wantErr := ""
		wantOut := "logged on issue " + tc.id + " by Ada\n"
		if tc.warn {
			wantErr = "warning: Ada does not hold the lease\n"
			wantOut = "logged on issue " + tc.id + " by Ada; lease unchanged\n"
		}
		if code != 0 || stdout != wantOut || stderr != wantErr {
			t.Fatalf("log %s = %d, stdout %q, stderr %q", tc.body, code, stdout, stderr)
		}
		code, show, stderr := run("-db", path, "issue", "show", tc.id)
		if code != 0 || !strings.Contains(show, tc.body+"\n") {
			t.Fatalf("show %s = %d, stdout %q, stderr %s", tc.body, code, show, stderr)
		}
	}
}

func TestRunLogBodyFromStdin(t *testing.T) {
	path := filepath.Join(t.TempDir(), "orke.db")
	if code, stdout, stderr := run("-db", path, "issue", "create", "-title", "Door", "-description", "stuck"); code != 0 || stdout != "1\n" || stderr != "" {
		t.Fatalf("create = %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	code, stdout, stderr := runIn("  hello from stdin\n", "-db", path, "log", "-actor", "Ada", "-body", "-", "1")
	if code != 0 || stdout != "logged on issue 1 by Ada\n" || stderr != "" {
		t.Fatalf("log = %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	code, stdout, stderr = run("-db", path, "issue", "show", "1")
	if code != 0 || stderr != "" || !strings.Contains(stdout, "  hello from stdin\n") {
		t.Fatalf("show = %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}

func TestRunLogBodyFromFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "orke.db")
	body := filepath.Join(dir, "body.md")
	writeFile(t, body, "file body\n")
	if code, stdout, stderr := run("-db", path, "issue", "create", "-title", "Door", "-description", "stuck"); code != 0 || stdout != "1\n" || stderr != "" {
		t.Fatalf("create = %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	code, stdout, stderr := run("-db", path, "log", "-actor", "Ada", "-body-file", body, "1")
	if code != 0 || stdout != "logged on issue 1 by Ada\n" || stderr != "" {
		t.Fatalf("log = %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	code, stdout, stderr = run("-db", path, "issue", "show", "1")
	if code != 0 || stderr != "" || !strings.Contains(stdout, "file body\n") {
		t.Fatalf("show = %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}

func TestRunMarkdownBothFlags(t *testing.T) {
	t.Run("log", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "orke.db")
		file := filepath.Join(dir, "body.md")
		code, stdout, stderr := run("-db", path, "log", "-actor", "Ada", "-body", "TEXT", "-body-file", file, "1")
		if code != 2 || stdout != "" || !strings.Contains(stderr, "both -body and -body-file") {
			t.Fatalf("log = %d, stdout %q, stderr %q", code, stdout, stderr)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("database: %v", err)
		}
	})
	t.Run("issue create", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "orke.db")
		file := filepath.Join(dir, "description.md")
		code, stdout, stderr := run("-db", path, "issue", "create", "-title", "T", "-description", "TEXT", "-description-file", file)
		if code != 2 || stdout != "" || !strings.Contains(stderr, "both -description and -description-file") {
			t.Fatalf("create = %d, stdout %q, stderr %q", code, stdout, stderr)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("database: %v", err)
		}
	})
}

func TestRunMarkdownMissingFile(t *testing.T) {
	t.Run("log", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "orke.db")
		file := filepath.Join(dir, "missing.md")
		code, stdout, stderr := run("-db", path, "log", "-actor", "Ada", "-body-file", file, "1")
		if code != 2 || stdout != "" || !strings.Contains(stderr, file) {
			t.Fatalf("log = %d, stdout %q, stderr %q", code, stdout, stderr)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("database: %v", err)
		}
	})
	t.Run("issue create", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "orke.db")
		file := filepath.Join(dir, "missing.md")
		code, stdout, stderr := run("-db", path, "issue", "create", "-title", "T", "-description-file", file)
		if code != 2 || stdout != "" || !strings.Contains(stderr, file) {
			t.Fatalf("create = %d, stdout %q, stderr %q", code, stdout, stderr)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("database: %v", err)
		}
	})
}

func TestRunDescriptionFileKeepsLeadingSpace(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "orke.db")
	file := filepath.Join(dir, "description.md")
	writeFile(t, file, " leading")

	code, stdout, stderr := run("-db", path, "issue", "create", "-title", "Door", "-description-file", file)
	if code != 0 || stdout != "1\n" || stderr != "" {
		t.Fatalf("create = %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	code, stdout, stderr = run("-db", path, "issue", "show", "1")
	if code != 0 || stderr != "" || !strings.Contains(stdout, "description:\n leading\n") {
		t.Fatalf("show create = %d, stdout %q, stderr %q", code, stdout, stderr)
	}

	if code, stdout, stderr = run("-db", path, "issue", "create", "-title", "Window", "-description", "plain"); code != 0 || stdout != "2\n" || stderr != "" {
		t.Fatalf("create plain = %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	code, stdout, stderr = run("-db", path, "issue", "update", "-description-file", file, "2")
	if code != 0 || stdout != "" || stderr != "" {
		t.Fatalf("update = %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	code, stdout, stderr = run("-db", path, "issue", "show", "2")
	if code != 0 || stderr != "" || !strings.Contains(stdout, "description:\n leading\n") || strings.Contains(stdout, "description:\nplain\n") {
		t.Fatalf("show update = %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}

func TestRunLogRejectsWhitespaceStdin(t *testing.T) {
	path := filepath.Join(t.TempDir(), "orke.db")
	if code, stdout, stderr := run("-db", path, "issue", "create", "-title", "Door", "-description", "stuck"); code != 0 || stdout != "1\n" || stderr != "" {
		t.Fatalf("create = %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	_, before, errOut := run("-db", path, "issue", "show", "1")
	if errOut != "" {
		t.Fatalf("show before = stderr %q", errOut)
	}
	code, stdout, stderr := runIn(" \n\t", "-db", path, "log", "-actor", "Ada", "-body", "-", "1")
	if code != 2 || stdout != "" {
		t.Fatalf("log = %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	code, stdout, stderr = run("-db", path, "issue", "show", "1")
	if code != 0 || stderr != "" || stdout != before {
		t.Fatalf("show = %d, stdout %q, want %q, stderr %q", code, stdout, before, stderr)
	}
}

func TestRunLogRejectsEmptyStdin(t *testing.T) {
	path := filepath.Join(t.TempDir(), "orke.db")
	if code, stdout, stderr := run("-db", path, "issue", "create", "-title", "Door", "-description", "stuck"); code != 0 || stdout != "1\n" || stderr != "" {
		t.Fatalf("create = %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	_, before, errOut := run("-db", path, "issue", "show", "1")
	if errOut != "" {
		t.Fatalf("show before = stderr %q", errOut)
	}
	code, stdout, stderr := runIn("", "-db", path, "log", "-actor", "Ada", "-body", "-", "1")
	if code != 2 || stdout != "" || !strings.Contains(stderr, "required") {
		t.Fatalf("log = %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	code, stdout, stderr = run("-db", path, "issue", "show", "1")
	if code != 0 || stderr != "" || stdout != before {
		t.Fatalf("show = %d, stdout %q, want %q, stderr %q", code, stdout, before, stderr)
	}
}

func TestRunReadOnlyDatabaseAndMissingDB(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.db")
	for _, tc := range []struct {
		args     []string
		wantCode int
		wantOut  string
	}{
		{[]string{"-db", missing, "issue", "list"}, 0, ""},
		{[]string{"-db", missing, "issue", "list", "-json"}, 0, "[]\n"},
		{[]string{"-db", missing, "project", "list"}, 0, ""},
		{[]string{"-db", missing, "project", "list", "-json"}, 0, "[]\n"},
		{[]string{"-db", missing, "issue", "show", "1"}, 1, ""},
		{[]string{"-db", missing, "project", "show", "1"}, 1, ""},
	} {
		code, stdout, stderr := run(tc.args...)
		if code != tc.wantCode || stdout != tc.wantOut {
			t.Fatalf("run(%q) = %d, stdout %q, stderr %q", tc.args, code, stdout, stderr)
		}
		if _, err := os.Stat(missing); !os.IsNotExist(err) {
			t.Fatalf("run(%q) created missing DB", tc.args)
		}
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "orke.db")
	if code, _, stderr := run("-db", path, "project", "create", "-name", "Fevi", "-lead", "Ada"); code != 0 {
		t.Fatalf("project create = %d, stderr %s", code, stderr)
	}
	if code, _, stderr := run("-db", path, "issue", "create", "-project", "1", "-title", "Search", "-description", "fix search"); code != 0 {
		t.Fatalf("issue create = %d, stderr %s", code, stderr)
	}
	if code, _, stderr := run("-db", path, "status", "-actor", "Ada", "-status", "Ready", "1"); code != 0 {
		t.Fatalf("status = %d, stderr %s", code, stderr)
	}
	if code, _, stderr := run("-db", path, "claim", "-actor", "Ada", "1"); code != 0 {
		t.Fatalf("claim = %d, stderr %s", code, stderr)
	}
	if code, _, stderr := run("-db", path, "log", "-actor", "Ada", "-body", "first line\nsecond line", "1"); code != 0 {
		t.Fatalf("log = %d, stderr %s", code, stderr)
	}
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE issue SET lease_until = ? WHERE id = 1`, time.Now().Add(-time.Minute).UTC().UnixNano()); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	if err := os.Chmod(path, 0o444); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Chmod(dir, 0o755)
		_ = os.Chmod(path, 0o644)
	})

	code, stdout, stderr := run("-db", path, "issue", "list")
	if code != 0 || stderr != "" || stdout != "1\tReady\tSearch\n" {
		t.Fatalf("ro issue list = %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	code, stdout, stderr = run("-db", path, "issue", "list", "-status", "Ready")
	if code != 0 || stderr != "" || stdout != "1\tReady\tSearch\n" {
		t.Fatalf("ro issue list -status Ready = %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	code, stdout, stderr = run("-db", path, "issue", "show", "1")
	if code != 0 || stderr != "" || !strings.Contains(stdout, "status: Ready\n") || !strings.Contains(stdout, "first line\nsecond line\n") || !strings.Contains(stdout, "lease for Ada expired; returned to Ready\n") {
		t.Fatalf("ro issue show = %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	code, stdout, stderr = run("-db", path, "project", "show", "1")
	if code != 0 || stderr != "" || !strings.Contains(stdout, "issues: 1 (1 Ready)\n") {
		t.Fatalf("ro project show = %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}

func TestRunIssueCreateProjectFilterSummaryLastAndJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "orke.db")
	if code, _, stderr := run("-db", path, "issue", "create", "-project", "99", "-title", "Orphan", "-description", "desc"); code != 1 || !strings.Contains(stderr, "not found") {
		t.Fatalf("create missing project = %d, stderr %q", code, stderr)
	}
	if code, stdout, _ := run("-db", path, "issue", "list"); code != 0 || stdout != "" {
		t.Fatalf("orphan created: %q", stdout)
	}

	if code, stdout, stderr := run("-db", path, "project", "create", "-name", "Fevi", "-lead", "Ada", "-repo", "https://example.test/fevi"); code != 0 || stdout != "1\n" {
		t.Fatalf("project 1 = %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if code, stdout, stderr := run("-db", path, "project", "create", "-name", "Other"); code != 0 || stdout != "2\n" {
		t.Fatalf("project 2 = %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if code, stdout, stderr := run("-db", path, "issue", "create", "-project", "1", "-title", "Search controls", "-description", "fix search"); code != 0 || stdout != "1\n" {
		t.Fatalf("issue 1 = %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if code, stdout, stderr := run("-db", path, "issue", "create", "-project", "1", "-title", "Shipped", "-description", "done"); code != 0 || stdout != "2\n" {
		t.Fatalf("issue 2 = %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if code, stdout, stderr := run("-db", path, "issue", "create", "-project", "2", "-title", "Unrelated", "-description", "other"); code != 0 || stdout != "3\n" {
		t.Fatalf("issue 3 = %d, stdout %q, stderr %q", code, stdout, stderr)
	}

	run("-db", path, "status", "-actor", "Ada", "-status", "Ready", "1")
	run("-db", path, "claim", "-actor", "Ada", "1")
	run("-db", path, "log", "-actor", "Ada", "-body", "step 1", "1")
	run("-db", path, "log", "-actor", "Ada", "-body", "step 2", "1")
	run("-db", path, "log", "-actor", "Bea", "-body", "review decision: approve\nwith minor note", "1")
	run("-db", path, "status", "-actor", "Ada", "-status", "Done", "2")

	// issue list -project 1 -open -json
	code, stdout, stderr := run("-db", path, "issue", "list", "-project", "1", "-open", "--json")
	if code != 0 || stderr != "" {
		t.Fatalf("issue list json = %d, stderr %q", code, stderr)
	}
	var listed []issueSummaryJSON
	if err := json.Unmarshal([]byte(stdout), &listed); err != nil {
		t.Fatalf("unmarshal list: %v (%q)", err, stdout)
	}
	if len(listed) != 1 || listed[0].ID != 1 || listed[0].ProjectID == nil || *listed[0].ProjectID != 1 || listed[0].Lease == nil || listed[0].Lease.Actor != "Ada" || listed[0].LogCount != 3 || listed[0].LatestLog == nil || listed[0].LatestLog.Actor != "Bea" || listed[0].LatestLog.Body != "review decision: approve\nwith minor note" {
		t.Fatalf("listed = %+v", listed)
	}

	// project show 1 (text & json)
	code, stdout, stderr = run("-db", path, "project", "show", "1")
	if code != 0 || stderr != "" || !strings.Contains(stdout, "issues: 2 (1 In Progress, 1 Done)\n") || !strings.Contains(stdout, "1\tIn Progress\tSearch controls\tAda\t") || !strings.Contains(stdout, "Bea: review decision: approve\n") {
		t.Fatalf("project show = %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	code, stdout, stderr = run("-db", path, "project", "show", "--json", "1")
	if code != 0 || stderr != "" {
		t.Fatalf("project show json = %d, stderr %q", code, stderr)
	}
	var proj projectShowJSON
	if err := json.Unmarshal([]byte(stdout), &proj); err != nil {
		t.Fatalf("unmarshal project show: %v (%q)", err, stdout)
	}
	if proj.ID != 1 || proj.Name != "Fevi" || proj.Counts[store.InProgress] != 1 || proj.Counts[store.Done] != 1 || len(proj.Issues) != 2 || proj.Issues[0].LatestLog.Body != "review decision: approve\nwith minor note" {
		t.Fatalf("proj = %+v", proj)
	}

	// issue show --last 2 (text & json)
	code, stdout, stderr = run("-db", path, "issue", "show", "--last", "2", "1")
	if code != 0 || stderr != "" || !strings.Contains(stdout, "log (last 2 of 3):\n") || strings.Contains(stdout, "step 1") || !strings.Contains(stdout, "step 2") || !strings.Contains(stdout, "review decision: approve\nwith minor note\n") {
		t.Fatalf("show --last 2 = %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	code, stdout, stderr = run("-db", path, "issue", "show", "--last", "1", "--json", "1")
	if code != 0 || stderr != "" {
		t.Fatalf("show --last 1 --json = %d, stderr %q", code, stderr)
	}
	var shown issueShowJSON
	if err := json.Unmarshal([]byte(stdout), &shown); err != nil {
		t.Fatalf("unmarshal issue show: %v (%q)", err, stdout)
	}
	if shown.LogTotal != 3 || len(shown.Log) != 1 || shown.Log[0].Actor != "Bea" || shown.Log[0].Body != "review decision: approve\nwith minor note" {
		t.Fatalf("shown = %+v", shown)
	}

	// Invalid filter combinations exit 2
	if code, _, _ := run("-db", path, "issue", "list", "-open", "-status", "Ready"); code != 2 {
		t.Fatalf("-open -status = %d, want 2", code)
	}
	if code, _, _ := run("-db", path, "issue", "show", "-last", "-1", "1"); code != 2 {
		t.Fatalf("-last -1 = %d, want 2", code)
	}
}

func TestRunBatchRenewAndErrors(t *testing.T) {
	path := filepath.Join(t.TempDir(), "orke.db")
	for _, title := range []string{"Valid", "Expired", "OtherOwner"} {
		run("-db", path, "issue", "create", "-title", title, "-description", "body")
	}
	for _, id := range []string{"1", "2", "3"} {
		run("-db", path, "status", "-actor", "Ada", "-status", "Ready", id)
	}
	run("-db", path, "claim", "-actor", "Ada", "1")
	run("-db", path, "claim", "-actor", "Ada", "2")
	run("-db", path, "claim", "-actor", "Bea", "3")

	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE issue SET lease_until = ? WHERE id = 2`, time.Now().Add(-time.Minute).UTC().UnixNano()); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	code, stdout, stderr := run("-db", path, "renew", "-actor", "Ada", "1", "2", "3")
	if code != 1 {
		t.Fatalf("batch renew code = %d, want 1 (stdout %q, stderr %q)", code, stdout, stderr)
	}
	if !strings.HasPrefix(stdout, "renewed issue 1 as Ada until ") || !strings.HasSuffix(stdout, " (15m)\n") {
		t.Fatalf("batch renew stdout = %q", stdout)
	}
	if !strings.Contains(stderr, "issue 2") || !strings.Contains(stderr, "expired") || !strings.Contains(stderr, "Ready") || !strings.Contains(stderr, "claim") {
		t.Fatalf("batch renew stderr missing expired explanation: %q", stderr)
	}
	if !strings.Contains(stderr, "issue 3") || !strings.Contains(stderr, "held by Bea") {
		t.Fatalf("batch renew stderr missing holder name: %q", stderr)
	}

	// JSON batch renew
	code, stdout, stderr = run("-db", path, "renew", "-actor", "Ada", "--json", "1", "2", "3")
	if code != 1 || stderr != "" {
		t.Fatalf("batch renew json = %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	var results []renewResultJSON
	if err := json.Unmarshal([]byte(stdout), &results); err != nil {
		t.Fatalf("unmarshal renew json: %v (%q)", err, stdout)
	}
	if len(results) != 3 || !results[0].OK || results[0].ID != 1 || results[1].OK || results[2].OK || !strings.Contains(results[2].Error, "Bea") {
		t.Fatalf("renew results = %+v", results)
	}
}

func TestRunVersionAndDBDiagnostic(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.db")
	for _, args := range [][]string{{"version"}, {"-version"}, {"--version"}} {
		code, stdout, stderr := run(args...)
		if code != 0 || stderr != "" || !strings.HasPrefix(stdout, "orke ") {
			t.Fatalf("run(%q) = %d, stdout %q, stderr %q", args, code, stdout, stderr)
		}
	}

	code, stdout, stderr := run("-db", missing, "db")
	if code != 0 || stderr != "" || !strings.Contains(stdout, "source: flag\n") || !strings.Contains(stdout, "exists: false\n") {
		t.Fatalf("db missing = %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatalf("orke db created missing file")
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "orke.db")
	t.Setenv("ORKE_DB", path)
	run("issue", "create", "-title", "A", "-description", "body")
	if err := os.Chmod(path, 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o644) })

	code, stdout, stderr = run("db", "--json")
	if code != 0 || stderr != "" {
		t.Fatalf("db ro json = %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	var info dbInfo
	if err := json.Unmarshal([]byte(stdout), &info); err != nil {
		t.Fatalf("unmarshal dbInfo: %v (%q)", err, stdout)
	}
	if info.Source != "env" || !info.Exists || !info.Readable || info.Writable || info.SchemaVersion == nil || *info.SchemaVersion != 4 {
		t.Fatalf("dbInfo = %+v", info)
	}
}

func TestRunCreateStatusJSONAndAliases(t *testing.T) {
	path := filepath.Join(t.TempDir(), "orke.db")

	// Invalid -status on issue create exits 2 without creating the DB.
	code, stdout, stderr := run("-db", path, "issue", "create", "-title", "Bad", "-description", "body", "-status", "Bogus")
	if code != 2 || stdout != "" || !strings.Contains(stderr, "unknown status") {
		t.Fatalf("bad status create = %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("bad status create created db: %v", err)
	}

	// project create -json
	code, stdout, stderr = run("-db", path, "project", "create", "--name", "Orke", "--lead", "Ada", "--repo", "https://example.test/orke", "--json")
	if code != 0 || stderr != "" {
		t.Fatalf("project create json = %d, stderr %q", code, stderr)
	}
	var proj projectJSON
	if err := json.Unmarshal([]byte(stdout), &proj); err != nil {
		t.Fatalf("unmarshal project create: %v (%q)", err, stdout)
	}
	if proj.ID != 1 || proj.Name != "Orke" || proj.Lead != "Ada" || proj.RepoURL != "https://example.test/orke" {
		t.Fatalf("proj = %+v", proj)
	}

	// issue create -project 1 -status Ready -json
	code, stdout, stderr = run("-db", path, "issue", "create", "--project", "1", "--status", "Ready", "--title", "One-shot", "--description", "ready immediately", "--json")
	if code != 0 || stderr != "" {
		t.Fatalf("issue create json = %d, stderr %q", code, stderr)
	}
	var created issueShowJSON
	if err := json.Unmarshal([]byte(stdout), &created); err != nil {
		t.Fatalf("unmarshal issue create: %v (%q)", err, stdout)
	}
	if created.ID != 1 || created.Title != "One-shot" || created.Status != store.Ready || created.ProjectID == nil || *created.ProjectID != 1 || created.Description != "ready immediately" || created.LogTotal != 0 || len(created.Log) != 0 {
		t.Fatalf("created = %+v", created)
	}

	// Aliases under `orke issue`: claim, renew, log, release, status
	code, stdout, stderr = run("issue", "claim", "-db", path, "--actor", "Ada", "1")
	if code != 0 || stderr != "" || !strings.HasPrefix(stdout, "claimed issue 1 as Ada until ") {
		t.Fatalf("issue claim = %d, stdout %q, stderr %q", code, stdout, stderr)
	}

	// Second actor claiming In Progress sees holder, expiry, and release hint.
	code, stdout, stderr = run("-db", path, "claim", "-actor", "Bea", "1")
	if code != 1 || stdout != "" || !strings.Contains(stderr, "In Progress") || !strings.Contains(stderr, "held by Ada") || !strings.Contains(stderr, "release") {
		t.Fatalf("conflict claim = %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	// Same actor claiming In Progress sees renew hint.
	code, stdout, stderr = run("-db", path, "claim", "-actor", "Ada", "1")
	if code != 1 || stdout != "" || !strings.Contains(stderr, "held by Ada") || !strings.Contains(stderr, "renew") {
		t.Fatalf("self claim = %d, stdout %q, stderr %q", code, stdout, stderr)
	}

	code, stdout, stderr = run("-db", path, "issue", "renew", "--actor", "Ada", "1")
	if code != 0 || stderr != "" || !strings.HasPrefix(stdout, "renewed issue 1 as Ada until ") {
		t.Fatalf("issue renew = %d, stdout %q, stderr %q", code, stdout, stderr)
	}

	code, stdout, stderr = run("-db", path, "issue", "log", "--actor", "Ada", "--body", "via alias", "1")
	if code != 0 || stderr != "" || !strings.HasPrefix(stdout, "logged on issue 1 by Ada;") {
		t.Fatalf("issue log = %d, stdout %q, stderr %q", code, stdout, stderr)
	}

	code, stdout, stderr = run("-db", path, "issue", "release", "--actor", "Coordinator", "1")
	if code != 0 || stdout != "" || stderr != "" {
		t.Fatalf("issue release = %d, stdout %q, stderr %q", code, stdout, stderr)
	}

	code, stdout, stderr = run("-db", path, "issue", "status", "--actor", "Coordinator", "--status", "Done", "1")
	if code != 0 || stdout != "" || stderr != "" {
		t.Fatalf("issue status = %d, stdout %q, stderr %q", code, stdout, stderr)
	}

	code, stdout, stderr = run("-db", path, "issue", "show", "1")
	if code != 0 || !strings.Contains(stdout, "status: Done\n") || !strings.Contains(stdout, "via alias\n") {
		t.Fatalf("show after aliases = %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}
