package store

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestDefaultPath(t *testing.T) {
	config := isolatedConfigDir(t)

	got, err := DefaultPath()
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(config, "orke", "orke.db")
	if got != want {
		t.Fatalf("DefaultPath() = %s, want %s", got, want)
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

func TestOpenCreatesFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "orke.db")

	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}

	var one int
	if err := db.QueryRow("select 1").Scan(&one); err != nil {
		t.Fatal(err)
	}
	if one != 1 {
		t.Fatalf("select 1 = %d", one)
	}

	var foreignKeys, busyTimeout int
	if err := db.QueryRow("pragma foreign_keys").Scan(&foreignKeys); err != nil {
		t.Fatal(err)
	}
	if foreignKeys != 1 {
		t.Fatalf("foreign_keys = %d", foreignKeys)
	}
	if err := db.QueryRow("pragma busy_timeout").Scan(&busyTimeout); err != nil {
		t.Fatal(err)
	}
	if busyTimeout != 5000 {
		t.Fatalf("busy_timeout = %d", busyTimeout)
	}

	if _, err := db.Exec("pragma user_version = 7"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()

	var version int
	if err := reopened.QueryRow("pragma user_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != 7 {
		t.Fatalf("user_version = %d", version)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}

func TestOpenPathWithSpace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dir name", "orke.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	var one int
	if err := db.QueryRow("select 1").Scan(&one); err != nil {
		t.Fatal(err)
	}
	if one != 1 {
		t.Fatalf("select 1 = %d", one)
	}
}

func TestOpenEmptyPath(t *testing.T) {
	if _, err := Open(""); err == nil {
		t.Fatal("Open(empty) succeeded")
	}
}

func openTemp(t *testing.T) *sql.DB {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "orke.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestCreateIssue(t *testing.T) {
	path := filepath.Join(t.TempDir(), "orke.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}

	got, err := CreateIssue(t.Context(), db, "  Fix login  ", "\n  # Steps\n\n1. open\n2. click  \n")
	if err != nil {
		t.Fatal(err)
	}
	want := Issue{ID: 1, Title: "Fix login", Description: "\n  # Steps\n\n1. open\n2. click  \n", Status: Backlog, Log: ""}
	if got != want {
		t.Fatalf("CreateIssue() = %+v, want %+v", got, want)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	stored, err := GetIssue(t.Context(), reopened, got.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored != want {
		t.Fatalf("GetIssue() after reopen = %+v, want %+v", stored, want)
	}
}

func TestCreateIssueKeepsIndentedDescription(t *testing.T) {
	db := openTemp(t)
	description := "    go test ./...\n"

	got, err := CreateIssue(t.Context(), db, "title", description)
	if err != nil {
		t.Fatal(err)
	}
	if got.Description != description {
		t.Fatalf("Description = %q, want %q", got.Description, description)
	}
	stored, err := GetIssue(t.Context(), db, got.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Description != description {
		t.Fatalf("stored Description = %q, want %q", stored.Description, description)
	}
	if _, err := CreateIssue(t.Context(), db, "title", " \n\t "); !errors.Is(err, ErrRequired) {
		t.Fatalf("blank description error = %v, want ErrRequired", err)
	}
}

func TestCreateIssueRejectsBlankOrMultilineFields(t *testing.T) {
	db := openTemp(t)
	cases := []struct {
		name, title, description string
		want                     error
	}{
		{"empty title", "", "body", ErrRequired},
		{"blank title", " \t ", "body", ErrRequired},
		{"title with newline", "first\nsecond", "body", ErrTitle},
		{"title with tab", "first\tsecond", "body", ErrTitle},
		{"title with carriage return", "first\rsecond", "body", ErrTitle},
		{"empty description", "title", "", ErrRequired},
		{"blank description", "title", " \n\t ", ErrRequired},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := CreateIssue(t.Context(), db, tc.title, tc.description); !errors.Is(err, tc.want) {
				t.Fatalf("CreateIssue(%q, %q) error = %v, want %v", tc.title, tc.description, err, tc.want)
			}
		})
	}
	issues, err := ListIssues(t.Context(), db)
	if err != nil {
		t.Fatal(err)
	}
	if len(issues) != 0 {
		t.Fatalf("rejected issues were stored: %+v", issues)
	}

	created, err := CreateIssue(t.Context(), db, "one line", "first\nsecond")
	if err != nil {
		t.Fatal(err)
	}
	if created.Title != "one line" || created.Description != "first\nsecond" {
		t.Fatalf("CreateIssue() = %+v", created)
	}
}

func TestListIssues(t *testing.T) {
	db := openTemp(t)

	empty, err := ListIssues(t.Context(), db)
	if err != nil {
		t.Fatal(err)
	}
	if len(empty) != 0 {
		t.Fatalf("ListIssues() on a new database = %+v", empty)
	}

	var created []Issue
	for _, title := range []string{"first", "second", "third"} {
		issue, err := CreateIssue(t.Context(), db, title, title+" body")
		if err != nil {
			t.Fatal(err)
		}
		created = append(created, issue)
	}
	got, err := ListIssues(t.Context(), db)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, created) {
		t.Fatalf("ListIssues() = %+v, want %+v", got, created)
	}
}

func TestGetIssueNotFound(t *testing.T) {
	db := openTemp(t)
	created, err := CreateIssue(t.Context(), db, "title", "body")
	if err != nil {
		t.Fatal(err)
	}

	got, err := GetIssue(t.Context(), db, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got != created {
		t.Fatalf("GetIssue() = %+v, want %+v", got, created)
	}

	if _, err := GetIssue(t.Context(), db, created.ID+1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetIssue(absent) error = %v, want ErrNotFound", err)
	}
}

func TestReadRejectsUnknownStatus(t *testing.T) {
	db := openTemp(t)
	created, err := CreateIssue(t.Context(), db, "title", "body")
	if err != nil {
		t.Fatal(err)
	}

	for _, status := range []Status{Backlog, Ready, InProgress, Done, Canceled} {
		if _, err := db.Exec("UPDATE issue SET status = ? WHERE id = ?", string(status), created.ID); err != nil {
			t.Fatal(err)
		}
		got, err := GetIssue(t.Context(), db, created.ID)
		if err != nil {
			t.Fatalf("GetIssue() with status %q: %v", status, err)
		}
		if got.Status != status {
			t.Fatalf("GetIssue().Status = %q, want %q", got.Status, status)
		}
	}

	if _, err := db.Exec("PRAGMA ignore_check_constraints = ON"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE issue SET status = 'Blocked' WHERE id = ?", created.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := GetIssue(t.Context(), db, created.ID); err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("GetIssue() with status Blocked error = %v, want a status error", err)
	}
	if _, err := ListIssues(t.Context(), db); err == nil {
		t.Fatal("ListIssues() with status Blocked succeeded")
	}
}
