package store

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"sync"
	"testing"
	"time"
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

	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != 4 {
		t.Fatalf("user_version = %d", version)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()

	if err := reopened.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != 4 {
		t.Fatalf("user_version after reopen = %d", version)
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
	want := Issue{ID: 1, Title: "Fix login", Description: "\n  # Steps\n\n1. open\n2. click  \n", Status: Backlog}
	if !reflect.DeepEqual(got, want) {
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
	if !reflect.DeepEqual(stored, want) {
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
	if !reflect.DeepEqual(got, created) {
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
	if !reflect.DeepEqual(got, created) {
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

	for _, status := range []Status{Backlog, Ready, InProgress, Waiting, Done, Canceled} {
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

func TestSchemaV1(t *testing.T) {
	path := filepath.Join(t.TempDir(), "orke.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}

	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != 4 {
		t.Fatalf("user_version = %d", version)
	}
	var tables []string
	rows, err := db.Query(`SELECT name FROM sqlite_master WHERE type = 'table' AND name IN ('issue', 'log_entry', 'project') ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		tables = append(tables, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	rows.Close()
	if !reflect.DeepEqual(tables, []string{"issue", "log_entry", "project"}) {
		t.Fatalf("tables = %v", tables)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if err := reopened.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != 4 {
		t.Fatalf("user_version after reopen = %d", version)
	}
}

func TestLogEntries(t *testing.T) {
	db := openTemp(t)
	created, err := CreateIssue(t.Context(), db, "title", "    go test ./...\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(created.Log) != 0 {
		t.Fatalf("new issue log = %+v", created.Log)
	}
	stored, err := GetIssue(t.Context(), db, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(stored.Log) != 0 {
		t.Fatalf("stored log = %+v", stored.Log)
	}
	if stored.Description != "    go test ./...\n" {
		t.Fatalf("Description = %q", stored.Description)
	}

	later := time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)
	earlier := time.Date(2026, 12, 3, 8, 0, 0, 0, time.UTC)
	if err := AddLogEntry(t.Context(), db, created.ID, "ada", later, "second"); err != nil {
		t.Fatal(err)
	}
	if err := AddLogEntry(t.Context(), db, created.ID, "bea", earlier, "    go test ./...\n"); err != nil {
		t.Fatal(err)
	}
	if err := AddLogEntry(t.Context(), db, created.ID, "  ", earlier, "nope"); !errors.Is(err, ErrRequired) {
		t.Fatalf("blank actor error = %v", err)
	}

	stored, err = GetIssue(t.Context(), db, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := []LogEntry{
		{Actor: "ada", At: later, Body: "second"},
		{Actor: "bea", At: earlier, Body: "    go test ./...\n"},
	}
	if !reflect.DeepEqual(stored.Log, want) {
		t.Fatalf("log = %+v, want %+v", stored.Log, want)
	}
}

func TestLogEntriesFollowInsertID(t *testing.T) {
	db := openTemp(t)
	created, err := CreateIssue(t.Context(), db, "title", "body")
	if err != nil {
		t.Fatal(err)
	}
	// RFC3339Nano drops trailing zeros, so ".99Z" sorts before ".9Z" as text.
	first := time.Date(2026, 12, 3, 8, 0, 0, 900000000, time.UTC)
	second := time.Date(2026, 12, 3, 8, 0, 0, 990000000, time.UTC)
	if err := AddLogEntry(t.Context(), db, created.ID, "ada", first, "nine"); err != nil {
		t.Fatal(err)
	}
	if err := AddLogEntry(t.Context(), db, created.ID, "bea", second, "ninety-nine"); err != nil {
		t.Fatal(err)
	}
	stored, err := GetIssue(t.Context(), db, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(stored.Log) != 2 || stored.Log[0].Body != "nine" || stored.Log[1].Body != "ninety-nine" {
		t.Fatalf("log = %+v", stored.Log)
	}
}

func wantStored(t *testing.T, db *sql.DB, want Issue) {
	t.Helper()
	got, err := GetIssue(t.Context(), db, want.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("GetIssue() = %+v, want %+v", got, want)
	}
}

func TestUpdateIssueTitle(t *testing.T) {
	db := openTemp(t)
	created, err := CreateIssue(t.Context(), db, "Door", "  stuck  ")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 3, 8, 0, 0, 0, time.UTC)
	if _, err := SetStatus(t.Context(), db, strconv.FormatInt(created.ID, 10), "Ada", string(Ready), "", at); err != nil {
		t.Fatal(err)
	}
	if err := AddLogEntry(t.Context(), db, created.ID, "Ada", at, "looked"); err != nil {
		t.Fatal(err)
	}

	got, err := UpdateIssue(t.Context(), db, created.ID, new("  Gate  "), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := Issue{ID: created.ID, Title: "Gate", Description: "  stuck  ", Status: Ready, Log: []LogEntry{{Actor: "Ada", At: at, Body: "looked"}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("UpdateIssue() = %+v, want %+v", got, want)
	}
	wantStored(t, db, want)
}

func TestUpdateIssueDescriptionStoredAsGiven(t *testing.T) {
	db := openTemp(t)
	created, err := CreateIssue(t.Context(), db, "Door", "stuck")
	if err != nil {
		t.Fatal(err)
	}
	description := "\n    go test ./...\n  \n"

	got, err := UpdateIssue(t.Context(), db, created.ID, nil, &description)
	if err != nil {
		t.Fatal(err)
	}
	want := Issue{ID: created.ID, Title: "Door", Description: description, Status: Backlog}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("UpdateIssue() = %+v, want %+v", got, want)
	}
	wantStored(t, db, want)
}

func TestUpdateIssueTitleAndDescription(t *testing.T) {
	db := openTemp(t)
	created, err := CreateIssue(t.Context(), db, "Door", "stuck")
	if err != nil {
		t.Fatal(err)
	}

	got, err := UpdateIssue(t.Context(), db, created.ID, new("Gate"), new("open"))
	if err != nil {
		t.Fatal(err)
	}
	want := Issue{ID: created.ID, Title: "Gate", Description: "open", Status: Backlog}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("UpdateIssue() = %+v, want %+v", got, want)
	}
	wantStored(t, db, want)
}

func TestUpdateIssueRejectsBlankOrMultilineFields(t *testing.T) {
	db := openTemp(t)
	created, err := CreateIssue(t.Context(), db, "Door", "stuck")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name               string
		title, description *string
		want               error
	}{
		{"neither field", nil, nil, ErrRequired},
		{"empty title", new(""), nil, ErrRequired},
		{"blank title", new(" \t "), nil, ErrRequired},
		{"title with newline", new("first\nsecond"), nil, ErrTitle},
		{"title with tab", new("first\tsecond"), nil, ErrTitle},
		{"title with carriage return", new("first\rsecond"), nil, ErrTitle},
		{"empty description", nil, new(""), ErrRequired},
		{"blank description", nil, new(" \n\t "), ErrRequired},
		{"valid title with blank description", new("Gate"), new("  "), ErrRequired},
		{"multiline title with valid description", new("first\nsecond"), new("open"), ErrTitle},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := UpdateIssue(t.Context(), db, created.ID, tc.title, tc.description); !errors.Is(err, tc.want) {
				t.Fatalf("UpdateIssue() error = %v, want %v", err, tc.want)
			}
			wantStored(t, db, created)
		})
	}
}

func TestUpdateIssueNotFound(t *testing.T) {
	db := openTemp(t)
	created, err := CreateIssue(t.Context(), db, "Door", "stuck")
	if err != nil {
		t.Fatal(err)
	}

	if _, err := UpdateIssue(t.Context(), db, created.ID+1, new("Gate"), new("open")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("UpdateIssue(absent) error = %v, want ErrNotFound", err)
	}
	issues, err := ListIssues(t.Context(), db)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(issues, []Issue{created}) {
		t.Fatalf("ListIssues() = %+v, want %+v", issues, []Issue{created})
	}
}

func TestUpdateIssueKeepsDoneAndCanceled(t *testing.T) {
	db := openTemp(t)
	at := time.Date(2026, 12, 3, 8, 0, 0, 0, time.UTC)
	for _, status := range []Status{Done, Canceled} {
		created, err := CreateIssue(t.Context(), db, "Door", "stuck")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := SetStatus(t.Context(), db, strconv.FormatInt(created.ID, 10), "Ada", string(status), "", at); err != nil {
			t.Fatal(err)
		}

		got, err := UpdateIssue(t.Context(), db, created.ID, new("Gate"), new("open"))
		if err != nil {
			t.Fatalf("UpdateIssue() on %s: %v", status, err)
		}
		want := Issue{ID: created.ID, Title: "Gate", Description: "open", Status: status}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("UpdateIssue() = %+v, want %+v", got, want)
		}
		wantStored(t, db, want)
	}
}

func TestDeleteIssueRemovesIssueAndLog(t *testing.T) {
	db := openTemp(t)
	first, err := CreateIssue(t.Context(), db, "Door", "stuck")
	if err != nil {
		t.Fatal(err)
	}
	second, err := CreateIssue(t.Context(), db, "Window", "draft")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 3, 8, 0, 0, 0, time.UTC)
	if err := AddLogEntry(t.Context(), db, first.ID, "Ada", at, "first note"); err != nil {
		t.Fatal(err)
	}
	if err := AddLogEntry(t.Context(), db, second.ID, "Bea", at, "second note"); err != nil {
		t.Fatal(err)
	}

	if err := DeleteIssue(t.Context(), db, first.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := GetIssue(t.Context(), db, first.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetIssue(deleted) error = %v, want ErrNotFound", err)
	}
	var orphans int
	if err := db.QueryRow("SELECT count(*) FROM log_entry WHERE issue_id = ?", first.ID).Scan(&orphans); err != nil {
		t.Fatal(err)
	}
	if orphans != 0 {
		t.Fatalf("log entries left for deleted issue = %d", orphans)
	}
	if err := DeleteIssue(t.Context(), db, first.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second DeleteIssue() error = %v, want ErrNotFound", err)
	}

	issues, err := ListIssues(t.Context(), db)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(issues, []Issue{second}) {
		t.Fatalf("ListIssues() = %+v, want %+v", issues, []Issue{second})
	}
	second.Log = []LogEntry{{Actor: "Bea", At: at, Body: "second note"}}
	wantStored(t, db, second)
}

func TestProjectCreateAndAttach(t *testing.T) {
	db := openTemp(t)
	if _, err := CreateProject(t.Context(), db, "  ", "", ""); !errors.Is(err, ErrRequired) {
		t.Fatalf("blank name error = %v", err)
	}
	if _, err := CreateProject(t.Context(), db, "two\nlines", "", ""); !errors.Is(err, ErrName) {
		t.Fatalf("multiline name error = %v", err)
	}

	project, err := CreateProject(t.Context(), db, "  Lobby  ", "  Ada  ", " https://example.test/orke ")
	if err != nil {
		t.Fatal(err)
	}
	if project.ID != 1 || project.Name != "Lobby" || project.Lead != "Ada" || project.RepoURL != " https://example.test/orke " {
		t.Fatalf("project = %+v", project)
	}
	bare, err := CreateProject(t.Context(), db, "Yard", "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if bare.Lead != "" || bare.RepoURL != "" {
		t.Fatalf("bare project = %+v", bare)
	}

	issue, err := CreateIssue(t.Context(), db, "Door", "  stuck  ")
	if err != nil {
		t.Fatal(err)
	}
	if issue.ProjectID != nil {
		t.Fatalf("new issue project = %v", issue.ProjectID)
	}
	if err := AttachIssue(t.Context(), db, issue.ID, project.ID); err != nil {
		t.Fatal(err)
	}
	stored, err := GetIssue(t.Context(), db, issue.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.ProjectID == nil || *stored.ProjectID != project.ID || stored.Description != "  stuck  " {
		t.Fatalf("attached = %+v", stored)
	}
	if err := AttachIssue(t.Context(), db, issue.ID, bare.ID); err != nil {
		t.Fatal(err)
	}
	stored, err = GetIssue(t.Context(), db, issue.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.ProjectID == nil || *stored.ProjectID != bare.ID {
		t.Fatalf("moved = %+v", stored)
	}
	if err := AttachIssue(t.Context(), db, issue.ID, 99); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing project error = %v", err)
	}
	if err := AttachIssue(t.Context(), db, 99, project.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing issue error = %v", err)
	}
}

func wantProject(t *testing.T, db *sql.DB, want Project) {
	t.Helper()
	got := Project{ID: want.ID}
	var lead, repoURL sql.NullString
	if err := db.QueryRow("SELECT name, lead, repo_url FROM project WHERE id = ?", want.ID).Scan(&got.Name, &lead, &repoURL); err != nil {
		t.Fatal(err)
	}
	got.Lead, got.RepoURL = lead.String, repoURL.String
	if got != want {
		t.Fatalf("stored project = %+v, want %+v", got, want)
	}
	if lead.Valid != (want.Lead != "") || repoURL.Valid != (want.RepoURL != "") {
		t.Fatalf("stored project lead valid %v, repo valid %v, want %+v", lead.Valid, repoURL.Valid, want)
	}
}

func TestUpdateProject(t *testing.T) {
	cases := []struct {
		name                string
		newName, lead, repo *string
		want                Project
	}{
		{"name only", new("  Hall  "), nil, nil, Project{Name: "Hall", Lead: "Ada", RepoURL: "https://example.test/orke"}},
		{"lead only", nil, new("  Bea  "), nil, Project{Name: "Lobby", Lead: "Bea", RepoURL: "https://example.test/orke"}},
		{"repo only", nil, nil, new(" not a url"), Project{Name: "Lobby", Lead: "Ada", RepoURL: " not a url"}},
		{"all three", new("Hall"), new("Bea"), new("git@example.test:orke.git"), Project{Name: "Hall", Lead: "Bea", RepoURL: "git@example.test:orke.git"}},
		{"clear lead and repo", nil, new(""), new(" \t "), Project{Name: "Lobby"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db := openTemp(t)
			created, err := CreateProject(t.Context(), db, "Lobby", "Ada", "https://example.test/orke")
			if err != nil {
				t.Fatal(err)
			}
			got, err := UpdateProject(t.Context(), db, created.ID, tc.newName, tc.lead, tc.repo)
			if err != nil {
				t.Fatal(err)
			}
			tc.want.ID = created.ID
			if got != tc.want {
				t.Fatalf("UpdateProject() = %+v, want %+v", got, tc.want)
			}
			wantProject(t, db, tc.want)
		})
	}
}

func TestUpdateProjectRejectsBadInput(t *testing.T) {
	db := openTemp(t)
	created, err := CreateProject(t.Context(), db, "Lobby", "Ada", "https://example.test/orke")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name                string
		newName, lead, repo *string
		want                error
	}{
		{"no field", nil, nil, nil, ErrRequired},
		{"empty name", new(""), nil, nil, ErrRequired},
		{"blank name", new(" \t "), new("Bea"), nil, ErrRequired},
		{"name with newline", new("first\nsecond"), nil, new("x"), ErrName},
		{"name with tab", new("first\tsecond"), nil, nil, ErrName},
		{"name with carriage return", new("first\rsecond"), new(""), new(""), ErrName},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := UpdateProject(t.Context(), db, created.ID, tc.newName, tc.lead, tc.repo); !errors.Is(err, tc.want) {
				t.Fatalf("UpdateProject() error = %v, want %v", err, tc.want)
			}
			wantProject(t, db, created)
		})
	}
}

func TestUpdateProjectNotFound(t *testing.T) {
	db := openTemp(t)
	created, err := CreateProject(t.Context(), db, "Lobby", "Ada", "https://example.test/orke")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := UpdateProject(t.Context(), db, created.ID+1, new("Hall"), new("Bea"), new("x")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("UpdateProject(absent) error = %v, want ErrNotFound", err)
	}
	wantProject(t, db, created)
}

func TestDeleteProjectDetachesIssues(t *testing.T) {
	db := openTemp(t)
	doomed, err := CreateProject(t.Context(), db, "Lobby", "Ada", "")
	if err != nil {
		t.Fatal(err)
	}
	other, err := CreateProject(t.Context(), db, "Yard", "", "")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 3, 8, 0, 0, 0, time.UTC)
	var issues []Issue
	for _, title := range []string{"Door", "Window", "Gate"} {
		issue, err := CreateIssue(t.Context(), db, title, "  "+title+" body")
		if err != nil {
			t.Fatal(err)
		}
		issues = append(issues, issue)
	}
	if _, err := SetStatus(t.Context(), db, strconv.FormatInt(issues[0].ID, 10), "Ada", string(Ready), "", at); err != nil {
		t.Fatal(err)
	}
	if err := AddLogEntry(t.Context(), db, issues[0].ID, "Ada", at, "looked"); err != nil {
		t.Fatal(err)
	}
	for _, attach := range []struct{ issue, project int64 }{{issues[0].ID, doomed.ID}, {issues[1].ID, doomed.ID}, {issues[2].ID, other.ID}} {
		if err := AttachIssue(t.Context(), db, attach.issue, attach.project); err != nil {
			t.Fatal(err)
		}
	}

	if err := DeleteProject(t.Context(), db, doomed.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := UpdateProject(t.Context(), db, doomed.ID, new("Hall"), nil, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("UpdateProject(deleted) error = %v, want ErrNotFound", err)
	}
	if err := DeleteProject(t.Context(), db, doomed.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second DeleteProject() error = %v, want ErrNotFound", err)
	}

	issues[0].Status = Ready
	issues[0].Log = []LogEntry{{Actor: "Ada", At: at, Body: "looked"}}
	wantStored(t, db, issues[0])
	wantStored(t, db, issues[1])
	otherID := other.ID
	issues[2].ProjectID = &otherID
	wantStored(t, db, issues[2])
	wantProject(t, db, other)
}

func TestDeleteProjectWithoutIssues(t *testing.T) {
	db := openTemp(t)
	created, err := CreateProject(t.Context(), db, "Lobby", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := DeleteProject(t.Context(), db, created.ID+1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("DeleteProject(absent) error = %v, want ErrNotFound", err)
	}
	if err := DeleteProject(t.Context(), db, created.ID); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM project").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("projects left = %d", count)
	}
}

func TestUpgradeFromSchemaV1(t *testing.T) {
	path := filepath.Join(t.TempDir(), "orke.db")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(createIssueTableSQL); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(createLogEntryTableSQL); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec("PRAGMA user_version = 1"); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`INSERT INTO issue (title, description, status) VALUES ('Door', '  stuck  ', 'Backlog')`); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}

	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != 4 {
		t.Fatalf("user_version = %d", version)
	}
	stored, err := GetIssue(t.Context(), db, 1)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Title != "Door" || stored.Description != "  stuck  " || stored.ProjectID != nil {
		t.Fatalf("upgraded issue = %+v", stored)
	}
	project, err := CreateProject(t.Context(), db, "Lobby", "", "https://example.test/orke")
	if err != nil {
		t.Fatal(err)
	}
	if err := AttachIssue(t.Context(), db, stored.ID, project.ID); err != nil {
		t.Fatal(err)
	}
	stored, err = GetIssue(t.Context(), db, stored.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.ProjectID == nil || *stored.ProjectID != project.ID {
		t.Fatalf("attached after upgrade = %+v", stored)
	}
}

func TestLeaseAndLog(t *testing.T) {
	db := openTemp(t)
	now := time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC)
	first, err := CreateIssue(t.Context(), db, "Door", "stuck")
	if err != nil {
		t.Fatal(err)
	}
	second, err := CreateIssue(t.Context(), db, "Door", "also")
	if err != nil {
		t.Fatal(err)
	}
	other, err := CreateIssue(t.Context(), db, "Window", "draft")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Claim(t.Context(), db, "Door", "Ada", now, DefaultLease); !errors.Is(err, ErrAmbiguous) {
		t.Fatalf("ambiguous claim error = %v", err)
	}
	if second.Title != "Door" {
		t.Fatalf("second title = %q", second.Title)
	}
	if _, err := Claim(t.Context(), db, strconv.FormatInt(first.ID, 10), "Ada", now, DefaultLease); !errors.Is(err, ErrNotReady) {
		t.Fatalf("backlog claim error = %v", err)
	}
	if _, err := db.Exec(`UPDATE issue SET status = ? WHERE id IN (?, ?)`, string(Ready), first.ID, other.ID); err != nil {
		t.Fatal(err)
	}

	claimed, err := Claim(t.Context(), db, "Window", " Ada ", now, DefaultLease)
	if err != nil {
		t.Fatal(err)
	}
	if claimed.Status != InProgress || claimed.Lease == nil || claimed.Lease.Actor != "Ada" || !claimed.Lease.Until.Equal(now.Add(DefaultLease)) {
		t.Fatalf("claim = %+v", claimed)
	}
	also, err := Claim(t.Context(), db, strconv.FormatInt(first.ID, 10), "Ada", now, DefaultLease)
	if err != nil {
		t.Fatal(err)
	}
	if also.Status != InProgress || also.Lease == nil || also.Lease.Actor != "Ada" {
		t.Fatalf("second claim = %+v", also)
	}

	renewed, err := Renew(t.Context(), db, "Window", "Ada", now.Add(time.Minute), DefaultLease)
	if err != nil {
		t.Fatal(err)
	}
	if !renewed.Lease.Until.Equal(now.Add(time.Minute).Add(DefaultLease)) || renewed.Lease.Actor != "Ada" {
		t.Fatalf("renew = %+v", renewed.Lease)
	}
	if _, err := Renew(t.Context(), db, "Window", "Bea", now.Add(time.Minute), DefaultLease); !errors.Is(err, ErrNotHolder) {
		t.Fatalf("other renew error = %v", err)
	}

	if _, err := AppendLog(t.Context(), db, "Window", "Bea", "    go test ./...\n", now); err != nil {
		t.Fatal(err)
	}
	if _, err := AppendLog(t.Context(), db, "Window", "Bea", "   ", now); !errors.Is(err, ErrRequired) {
		t.Fatalf("blank log error = %v", err)
	}

	released, err := Release(t.Context(), db, "Window", "Bea", now.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if released.Status != Ready || released.Lease != nil {
		t.Fatalf("release = %+v lease %v", released.Status, released.Lease)
	}
	if len(released.Log) != 1 || released.Log[0].Actor != "Bea" || released.Log[0].Body != "    go test ./...\n" {
		t.Fatalf("log after release = %+v", released.Log)
	}

	expiredAt := time.Now().Add(-time.Hour)
	if _, err := db.Exec(`UPDATE issue SET status = ? WHERE id = ?`, string(Ready), other.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := Claim(t.Context(), db, "Window", "Ada", expiredAt, DefaultLease); err != nil {
		t.Fatal(err)
	}
	seen, err := GetIssue(t.Context(), db, other.ID)
	if err != nil {
		t.Fatal(err)
	}
	if seen.Status != Ready || seen.Lease != nil || len(seen.Log) != 2 {
		t.Fatalf("expired = status %s lease %v log %+v", seen.Status, seen.Lease, seen.Log)
	}
	if seen.Log[1].Actor != "orke" || seen.Log[1].Body != "lease for Ada expired; returned to Ready" {
		t.Fatalf("expiry log = %+v", seen.Log[1])
	}
}

func TestDoneReleaseKeepsDone(t *testing.T) {
	db := openTemp(t)
	now := time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC)
	issue, err := CreateIssue(t.Context(), db, "Door", "stuck")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE issue SET status = ? WHERE id = ?`, string(Ready), issue.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := Claim(t.Context(), db, "1", "Ada", now, DefaultLease); err != nil {
		t.Fatal(err)
	}
	done, err := SetStatus(t.Context(), db, "1", "Ada", string(Done), "", now)
	if err != nil {
		t.Fatal(err)
	}
	if done.Status != Done {
		t.Fatalf("status after Done = %s", done.Status)
	}
	released, err := Release(t.Context(), db, "1", "Bea", now)
	if err != nil {
		t.Fatal(err)
	}
	if released.Status != Done || released.Lease != nil {
		t.Fatalf("after release status = %s lease = %v", released.Status, released.Lease)
	}
}

func TestReleaseKeepsDoneAndBacklog(t *testing.T) {
	db := openTemp(t)
	now := time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC)
	done, err := CreateIssue(t.Context(), db, "Done work", "body")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE issue SET status = ? WHERE id = ?`, string(Done), done.ID); err != nil {
		t.Fatal(err)
	}
	backlog, err := CreateIssue(t.Context(), db, "Later", "body")
	if err != nil {
		t.Fatal(err)
	}
	got, err := Release(t.Context(), db, strconv.FormatInt(done.ID, 10), "Ada", now)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != Done {
		t.Fatalf("done after release = %s", got.Status)
	}
	got, err = Release(t.Context(), db, strconv.FormatInt(backlog.ID, 10), "Ada", now)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != Backlog {
		t.Fatalf("backlog after release = %s", got.Status)
	}
}

func TestExpireDoesNotReopenDone(t *testing.T) {
	db := openTemp(t)
	issue, err := CreateIssue(t.Context(), db, "Done work", "body")
	if err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-time.Hour).UnixNano()
	if _, err := db.Exec(`UPDATE issue SET status = ?, lease_actor = ?, lease_until = ? WHERE id = ?`, string(Done), "Ada", past, issue.ID); err != nil {
		t.Fatal(err)
	}
	got, err := GetIssue(t.Context(), db, issue.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != Done {
		t.Fatalf("expired done status = %s", got.Status)
	}
}

func TestClaimRace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "orke.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	issue, err := CreateIssue(t.Context(), db, "Door", "stuck")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE issue SET status = ? WHERE id = ?`, string(Ready), issue.ID); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	const n = 8
	now := time.Now().UTC()
	var wg sync.WaitGroup
	wins := make(chan struct{}, n)
	errs := make(chan error, n)
	start := make(chan struct{})
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			conn, err := Open(path)
			if err != nil {
				errs <- err
				return
			}
			defer conn.Close()
			_, err = Claim(t.Context(), conn, "1", "Ada", now, DefaultLease)
			if err == nil {
				wins <- struct{}{}
				return
			}
			if !errors.Is(err, ErrNotReady) {
				errs <- err
			}
		}()
	}
	close(start)
	wg.Wait()
	close(wins)
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	if got := len(wins); got != 1 {
		t.Fatalf("claims won = %d, want 1", got)
	}
}

func TestWaiting(t *testing.T) {
	db := openTemp(t)
	now := time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC)
	issue, err := CreateIssue(t.Context(), db, "Door", "stuck")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Claim(t.Context(), db, "1", "Ada", now, DefaultLease); !errors.Is(err, ErrNotReady) {
		t.Fatalf("backlog claim error = %v", err)
	}
	if _, err := SetStatus(t.Context(), db, "1", "Ada", string(Waiting), "", now); err != nil {
		t.Fatal(err)
	}
	if _, err := Claim(t.Context(), db, "1", "Ada", now, DefaultLease); !errors.Is(err, ErrNotReady) {
		t.Fatalf("waiting claim error = %v", err)
	}

	if _, err := SetStatus(t.Context(), db, "1", "Ada", string(Ready), "", now); err != nil {
		t.Fatal(err)
	}
	if _, err := Claim(t.Context(), db, "1", "Ada", now, DefaultLease); err != nil {
		t.Fatal(err)
	}
	paused, err := SetStatus(t.Context(), db, "1", "Bea", string(Waiting), "    waiting on review\n", now)
	if err != nil {
		t.Fatal(err)
	}
	if paused.Status != Waiting || paused.Lease != nil {
		t.Fatalf("waiting = status %s lease %v", paused.Status, paused.Lease)
	}
	if len(paused.Log) != 1 || paused.Log[0].Actor != "Bea" || paused.Log[0].Body != "    waiting on review\n" {
		t.Fatalf("waiting log = %+v", paused.Log)
	}
	again, err := SetStatus(t.Context(), db, "1", "Bea", string(Waiting), "   ", now)
	if err != nil {
		t.Fatal(err)
	}
	if again.Status != Waiting || len(again.Log) != 1 {
		t.Fatalf("blank note = status %s log %+v", again.Status, again.Log)
	}

	quiet, err := CreateIssue(t.Context(), db, "Window", "draft")
	if err != nil {
		t.Fatal(err)
	}
	quietID := strconv.FormatInt(quiet.ID, 10)
	quiet, err = SetStatus(t.Context(), db, quietID, "Ada", string(Waiting), "", now)
	if err != nil {
		t.Fatal(err)
	}
	if quiet.Status != Waiting || quiet.Lease != nil || len(quiet.Log) != 0 {
		t.Fatalf("waiting without note = %+v", quiet)
	}
	stored, err := GetIssue(t.Context(), db, quiet.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Status != Waiting || stored.Lease != nil || len(stored.Log) != 0 {
		t.Fatalf("waiting after read = status %s lease %v log %d", stored.Status, stored.Lease, len(stored.Log))
	}
	released, err := Release(t.Context(), db, quietID, "Ada", now)
	if err != nil {
		t.Fatal(err)
	}
	if released.Status != Waiting || released.Lease != nil {
		t.Fatalf("release waiting = status %s lease %v", released.Status, released.Lease)
	}

	for _, status := range []Status{Backlog, Ready, InProgress, Canceled} {
		got, err := SetStatus(t.Context(), db, "1", "Ada", string(status), "", now)
		if err != nil {
			t.Fatalf("Waiting to %s: %v", status, err)
		}
		if got.Status != status || got.Lease != nil {
			t.Fatalf("Waiting to %s = status %s lease %v", status, got.Status, got.Lease)
		}
		if _, err := SetStatus(t.Context(), db, "1", "Ada", string(Waiting), "", now); err != nil {
			t.Fatalf("return to Waiting from %s: %v", status, err)
		}
	}

	if _, err := SetStatus(t.Context(), db, "1", "Ada", string(Done), "", now); err != nil {
		t.Fatal(err)
	}
	if _, err := SetStatus(t.Context(), db, "1", "Ada", string(Waiting), "nope", now); !errors.Is(err, ErrDone) {
		t.Fatalf("leave done error = %v", err)
	}
	done, err := GetIssue(t.Context(), db, issue.ID)
	if err != nil {
		t.Fatal(err)
	}
	if done.Status != Done || len(done.Log) != 1 || done.Log[0].Body != "    waiting on review\n" {
		t.Fatalf("done after refused waiting = status %s log %+v", done.Status, done.Log)
	}

	expiring, err := CreateIssue(t.Context(), db, "Gate", "paint")
	if err != nil {
		t.Fatal(err)
	}
	expiringID := strconv.FormatInt(expiring.ID, 10)
	if _, err := SetStatus(t.Context(), db, expiringID, "Ada", string(Ready), "", now); err != nil {
		t.Fatal(err)
	}
	if _, err := Claim(t.Context(), db, expiringID, "Ada", time.Now().Add(-time.Hour), DefaultLease); err != nil {
		t.Fatal(err)
	}
	seen, err := GetIssue(t.Context(), db, expiring.ID)
	if err != nil {
		t.Fatal(err)
	}
	if seen.Status != Ready || seen.Lease != nil || len(seen.Log) != 1 || seen.Log[0].Actor != "orke" || seen.Log[0].Body != "lease for Ada expired; returned to Ready" {
		t.Fatalf("expired = status %s lease %v log %+v", seen.Status, seen.Lease, seen.Log)
	}
}

func TestUpgradeSchemaV3AllowsWaiting(t *testing.T) {
	path := filepath.Join(t.TempDir(), "orke.db")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	const oldIssueTableSQL = `CREATE TABLE issue (
	id INTEGER PRIMARY KEY,
	title TEXT NOT NULL,
	description TEXT NOT NULL,
	status TEXT NOT NULL CHECK (status IN ('Backlog','Ready','In Progress','Done','Canceled'))
)`
	for _, statement := range []string{
		oldIssueTableSQL,
		createLogEntryTableSQL,
		createProjectTableSQL,
		addIssueProjectSQL,
		addLeaseActorSQL,
		addLeaseUntilSQL,
		"PRAGMA user_version = 3",
	} {
		if _, err := raw.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	at := time.Date(2026, 12, 3, 8, 0, 0, 0, time.UTC).Format(time.RFC3339Nano)
	if _, err := raw.Exec(`INSERT INTO issue (title, description, status) VALUES ('Door', 'stuck', 'Backlog')`); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`INSERT INTO log_entry (issue_id, actor, at, body) VALUES (1, 'Ada', ?, 'looked')`, at); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}

	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var version, foreignKeys int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != 4 {
		t.Fatalf("user_version = %d", version)
	}
	if err := db.QueryRow("pragma foreign_keys").Scan(&foreignKeys); err != nil {
		t.Fatal(err)
	}
	if foreignKeys != 1 {
		t.Fatalf("foreign_keys = %d", foreignKeys)
	}
	stored, err := GetIssue(t.Context(), db, 1)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Status != Backlog || len(stored.Log) != 1 || stored.Log[0].Body != "looked" {
		t.Fatalf("upgraded = status %s log %+v", stored.Status, stored.Log)
	}
	now := time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC)
	waiting, err := SetStatus(t.Context(), db, "1", "Bea", string(Waiting), "paused", now)
	if err != nil {
		t.Fatal(err)
	}
	if waiting.Status != Waiting || waiting.Lease != nil || len(waiting.Log) != 2 || waiting.Log[1].Body != "paused" {
		t.Fatalf("waiting after upgrade = status %s lease %v log %+v", waiting.Status, waiting.Lease, waiting.Log)
	}
}

func TestConcurrentFirstOpen(t *testing.T) {
	for attempt := range 40 {
		path := filepath.Join(t.TempDir(), "orke.db")
		const n = 16
		var wg sync.WaitGroup
		errs := make(chan error, n)
		start := make(chan struct{})
		for range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				db, err := Open(path)
				if err != nil {
					errs <- err
					return
				}
				defer db.Close()
				var version int
				if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
					errs <- err
					return
				}
				if version != 4 {
					errs <- errors.New("user_version is not 4")
				}
			}()
		}
		close(start)
		wg.Wait()
		close(errs)
		var failed bool
		for err := range errs {
			t.Error(err)
			failed = true
		}
		if failed {
			t.Fatalf("attempt %d", attempt)
		}
	}
}

func TestLeaseLengthLogAndExpiry(t *testing.T) {
	db := openTemp(t)
	now := time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC)
	ready := func() string {
		t.Helper()
		issue, err := CreateIssue(t.Context(), db, "Work", "body")
		if err != nil {
			t.Fatal(err)
		}
		id := strconv.FormatInt(issue.ID, 10)
		if _, err := SetStatus(t.Context(), db, id, "Ada", string(Ready), "", now); err != nil {
			t.Fatal(err)
		}
		return id
	}

	bounded := ready()
	for _, lease := range []time.Duration{0, -time.Minute, 30 * time.Second, 13 * time.Hour} {
		if _, err := Claim(t.Context(), db, bounded, "Ada", now, lease); !errors.Is(err, ErrLease) {
			t.Fatalf("claim %s error = %v", lease, err)
		}
	}
	rejected, err := GetIssue(t.Context(), db, mustID(t, bounded))
	if err != nil {
		t.Fatal(err)
	}
	if rejected.Status != Ready || rejected.Lease != nil || len(rejected.Log) != 0 {
		t.Fatalf("rejected claim left %+v", rejected)
	}

	minute, err := Claim(t.Context(), db, ready(), "Ada", now, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if minute.Lease == nil || !minute.Lease.Until.Equal(now.Add(time.Minute)) {
		t.Fatalf("1m claim = %+v", minute.Lease)
	}
	twelve, err := Claim(t.Context(), db, ready(), "Ada", now, 12*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if twelve.Lease == nil || !twelve.Lease.Until.Equal(now.Add(12*time.Hour)) {
		t.Fatalf("12h claim = %+v", twelve.Lease)
	}

	heldID := ready()
	heldIssue, err := Claim(t.Context(), db, heldID, "Ada", now, 2*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	kept, err := AppendLog(t.Context(), db, heldID, "Ada", "inside", now.Add(time.Minute))
	if err != nil || kept.WarnNotHolder || kept.LeaseExtended || kept.LeaseUntil == nil || !kept.LeaseUntil.Equal(heldIssue.Lease.Until) {
		t.Fatalf("holder log = %+v, err %v", kept, err)
	}
	got, err := GetIssue(t.Context(), db, heldIssue.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Lease == nil || !got.Lease.Until.Equal(heldIssue.Lease.Until) {
		t.Fatalf("log shortened lease to %v, want %v", got.Lease, heldIssue.Lease.Until)
	}

	nearID := ready()
	if _, err := Claim(t.Context(), db, nearID, "Ada", now, time.Minute); err != nil {
		t.Fatal(err)
	}
	at := now.Add(30 * time.Second)
	extended, err := AppendLog(t.Context(), db, nearID, "Ada", "still", at)
	if err != nil || extended.WarnNotHolder || !extended.LeaseExtended || extended.LeaseUntil == nil || !extended.LeaseUntil.Equal(at.Add(DefaultLease)) {
		t.Fatalf("near log = %+v, err %v", extended, err)
	}
	got, err = GetIssue(t.Context(), db, mustID(t, nearID))
	if err != nil {
		t.Fatal(err)
	}
	if got.Lease == nil || !got.Lease.Until.Equal(at.Add(DefaultLease)) {
		t.Fatalf("extended = %v, want %v", got.Lease, at.Add(DefaultLease))
	}

	other, err := AppendLog(t.Context(), db, heldID, "Bea", "    go test ./...\n", now.Add(time.Minute))
	if err != nil || !other.WarnNotHolder || other.LeaseExtended {
		t.Fatalf("non-holder log = %+v, err %v", other, err)
	}
	got, err = GetIssue(t.Context(), db, heldIssue.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Lease == nil || !got.Lease.Until.Equal(heldIssue.Lease.Until) || len(got.Log) != 2 || got.Log[1].Actor != "Bea" {
		t.Fatalf("non-holder log = lease %v log %+v", got.Lease, got.Log)
	}

	renewed, err := Renew(t.Context(), db, heldID, "Ada", now.Add(2*time.Minute), DefaultLease)
	if err != nil {
		t.Fatal(err)
	}
	wantRenew := now.Add(2 * time.Minute).Add(DefaultLease)
	if renewed.Lease == nil || !renewed.Lease.Until.Equal(wantRenew) || !wantRenew.Before(heldIssue.Lease.Until) {
		t.Fatalf("renew = %v, want %v before %v", renewed.Lease, wantRenew, heldIssue.Lease.Until)
	}

	releaseID := ready()
	if _, err := Claim(t.Context(), db, releaseID, "Ada", now, 2*time.Hour); err != nil {
		t.Fatal(err)
	}
	released, err := Release(t.Context(), db, releaseID, "Bea", now)
	if err != nil {
		t.Fatal(err)
	}
	if released.Status != Ready || released.Lease != nil || len(released.Log) != 0 {
		t.Fatalf("release = status %s lease %v log %+v", released.Status, released.Lease, released.Log)
	}

	past := time.Now().Add(-2 * time.Hour)
	var expiredIDs []string
	for range 2 {
		id := ready()
		if _, err := Claim(t.Context(), db, id, "Ada", past, DefaultLease); err != nil {
			t.Fatal(err)
		}
		expiredIDs = append(expiredIDs, id)
	}
	for _, id := range expiredIDs {
		seen, err := GetIssue(t.Context(), db, mustID(t, id))
		if err != nil {
			t.Fatal(err)
		}
		if seen.Status != Ready || seen.Lease != nil || len(seen.Log) != 1 || seen.Log[0].Actor != "orke" || seen.Log[0].Body != "lease for Ada expired; returned to Ready" {
			t.Fatalf("expired %s = status %s lease %v log %+v", id, seen.Status, seen.Lease, seen.Log)
		}
	}
	again, err := GetIssue(t.Context(), db, mustID(t, expiredIDs[0]))
	if err != nil {
		t.Fatal(err)
	}
	if len(again.Log) != 1 {
		t.Fatalf("second read log = %+v", again.Log)
	}
}

func mustID(t *testing.T, id string) int64 {
	t.Helper()
	n, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestOpenReadOnlyExpiredLeaseAndMissingDB(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.db")
	if _, err := OpenReadOnly(missing); !errors.Is(err, ErrDBNotExist) {
		t.Fatalf("OpenReadOnly(missing) = %v, want ErrDBNotExist", err)
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatalf("OpenReadOnly created missing file: %v", err)
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "orke.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	project, err := CreateProject(t.Context(), db, "Fevi", "Ada", "https://example.test/fevi")
	if err != nil {
		t.Fatal(err)
	}
	issue, err := CreateIssueInProject(t.Context(), db, "Search controls", "desc", &project.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := SetStatus(t.Context(), db, strconv.FormatInt(issue.ID, 10), "Ada", string(Ready), "", time.Now()); err != nil {
		t.Fatal(err)
	}
	past := time.Now().UTC().Add(-time.Hour)
	if _, err := Claim(t.Context(), db, strconv.FormatInt(issue.ID, 10), "Ada", past, DefaultLease); err != nil {
		t.Fatal(err)
	}
	if _, err := AppendLog(t.Context(), db, strconv.FormatInt(issue.ID, 10), "Ada", "line one\nline two", past.Add(time.Minute)); err != nil {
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

	ro, err := OpenReadOnly(path)
	if err != nil {
		t.Fatalf("OpenReadOnly failed: %v", err)
	}
	defer ro.Close()

	issues, err := ListIssues(t.Context(), ro)
	if err != nil {
		t.Fatalf("ListIssues read-only failed: %v", err)
	}
	if len(issues) != 1 || issues[0].Status != Ready || issues[0].Lease != nil {
		t.Fatalf("ListIssues read-only = %+v", issues)
	}

	got, err := GetIssue(t.Context(), ro, issue.ID)
	if err != nil {
		t.Fatalf("GetIssue read-only failed: %v", err)
	}
	if got.Status != Ready || got.Lease != nil || len(got.Log) != 2 {
		t.Fatalf("GetIssue read-only = status %s lease %v log %+v", got.Status, got.Lease, got.Log)
	}
	if got.Log[0].Body != "line one\nline two" || got.Log[1].Actor != "orke" {
		t.Fatalf("GetIssue read-only log = %+v", got.Log)
	}

	counts, err := CountLogs(t.Context(), ro)
	if err != nil {
		t.Fatalf("CountLogs read-only failed: %v", err)
	}
	if counts[issue.ID] != 2 {
		t.Fatalf("CountLogs read-only = %d, want 2", counts[issue.ID])
	}

	summary, err := GetProjectSummary(t.Context(), ro, project.ID)
	if err != nil {
		t.Fatalf("GetProjectSummary read-only failed: %v", err)
	}
	if summary.Counts[Ready] != 1 || len(summary.Issues) != 1 || summary.Issues[0].LogCount != 2 || summary.Issues[0].LatestLog == nil || summary.Issues[0].LatestLog.Actor != "orke" {
		t.Fatalf("GetProjectSummary read-only = %+v", summary)
	}
}

func TestOpenReadOnlySchemaV3(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "v3.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := CreateIssue(t.Context(), db, "Legacy", "body"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("PRAGMA user_version = 3"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o644) })

	ro, err := OpenReadOnly(path)
	if err != nil {
		t.Fatalf("OpenReadOnly(v3) failed: %v", err)
	}
	defer ro.Close()

	issues, err := ListIssues(t.Context(), ro)
	if err != nil || len(issues) != 1 || issues[0].Title != "Legacy" {
		t.Fatalf("ListIssues(v3) = %+v, err %v", issues, err)
	}
}

func TestClaimRaceOnExpiredLease(t *testing.T) {
	path := filepath.Join(t.TempDir(), "orke.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	issue, err := CreateIssue(t.Context(), db, "Expired race", "body")
	if err != nil {
		t.Fatal(err)
	}
	past := time.Now().UTC().Add(-time.Hour)
	if _, err := SetStatus(t.Context(), db, strconv.FormatInt(issue.ID, 10), "Ada", string(Ready), "", past); err != nil {
		t.Fatal(err)
	}
	if _, err := Claim(t.Context(), db, strconv.FormatInt(issue.ID, 10), "Ada", past, DefaultLease); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	const n = 8
	now := time.Now().UTC()
	var wg sync.WaitGroup
	wins := make(chan string, n)
	errs := make(chan error, n)
	start := make(chan struct{})
	for i := range n {
		wg.Add(1)
		actor := "Worker-" + strconv.Itoa(i)
		go func() {
			defer wg.Done()
			<-start
			conn, err := Open(path)
			if err != nil {
				errs <- err
				return
			}
			defer conn.Close()
			_, err = Claim(t.Context(), conn, "1", actor, now, DefaultLease)
			if err == nil {
				wins <- actor
				return
			}
			if !errors.Is(err, ErrNotReady) {
				errs <- err
			}
		}()
	}
	close(start)
	wg.Wait()
	close(wins)
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	if got := len(wins); got != 1 {
		t.Fatalf("claims won = %d, want 1", got)
	}

	ro, err := OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	got, err := GetIssue(t.Context(), ro, issue.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != InProgress || len(got.Log) != 1 || got.Log[0].Actor != "orke" {
		t.Fatalf("post-race issue = status %s log %+v", got.Status, got.Log)
	}
}

func TestCreateIssueInProjectAndSummaries(t *testing.T) {
	db := openTemp(t)
	now := time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC)

	missing := int64(99)
	if _, err := CreateIssueInProject(t.Context(), db, "Orphan", "body", &missing); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing project error = %v, want ErrNotFound", err)
	}
	if issues, err := ListIssues(t.Context(), db); err != nil || len(issues) != 0 {
		t.Fatalf("failed create left issues = %+v, err %v", issues, err)
	}

	p1, err := CreateProject(t.Context(), db, "Alpha", "Ada", "")
	if err != nil {
		t.Fatal(err)
	}
	i1, err := CreateIssueInProject(t.Context(), db, "Task 1", "body 1", &p1.ID)
	if err != nil {
		t.Fatal(err)
	}
	if i1.ProjectID == nil || *i1.ProjectID != p1.ID {
		t.Fatalf("ProjectID = %v, want %d", i1.ProjectID, p1.ID)
	}
	i2, err := CreateIssueInProject(t.Context(), db, "Task 2", "body 2", &p1.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := SetStatus(t.Context(), db, strconv.FormatInt(i2.ID, 10), "Ada", string(Done), "", now); err != nil {
		t.Fatal(err)
	}
	for n := 1; n <= 4; n++ {
		body := "entry " + strconv.Itoa(n) + "\nsecond line"
		if _, err := AppendLog(t.Context(), db, strconv.FormatInt(i1.ID, 10), "Ada", body, now.Add(time.Duration(n)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}

	got, total, err := GetIssueLast(t.Context(), db, i1.ID, 2)
	if err != nil {
		t.Fatal(err)
	}
	if total != 4 || len(got.Log) != 2 || got.Log[0].Body != "entry 3\nsecond line" || got.Log[1].Body != "entry 4\nsecond line" {
		t.Fatalf("GetIssueLast = total %d log %+v", total, got.Log)
	}

	open, err := ListIssueSummaries(t.Context(), db, ListFilter{ProjectID: &p1.ID, OpenOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(open) != 1 || open[0].ID != i1.ID || open[0].LogCount != 4 || open[0].LatestLog == nil || open[0].LatestLog.Body != "entry 4\nsecond line" {
		t.Fatalf("ListIssueSummaries open = %+v", open)
	}
}

func TestRenewErrorMessages(t *testing.T) {
	db := openTemp(t)
	now := time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC)

	i1, _ := CreateIssue(t.Context(), db, "Expired", "body")
	SetStatus(t.Context(), db, strconv.FormatInt(i1.ID, 10), "Ada", string(Ready), "", now)
	Claim(t.Context(), db, strconv.FormatInt(i1.ID, 10), "Ada", now, DefaultLease)
	_, err := Renew(t.Context(), db, strconv.FormatInt(i1.ID, 10), "Ada", now.Add(time.Hour), DefaultLease)
	if !errors.Is(err, ErrNotClaimed) {
		t.Fatalf("expired renew err = %v, want ErrNotClaimed", err)
	}
	if got := err.Error(); got == "" || !containsAll(got, "expired", "Ready", "claim") {
		t.Fatalf("expired renew err = %q", got)
	}

	i2, _ := CreateIssue(t.Context(), db, "HeldByOther", "body")
	SetStatus(t.Context(), db, strconv.FormatInt(i2.ID, 10), "Bea", string(Ready), "", now)
	Claim(t.Context(), db, strconv.FormatInt(i2.ID, 10), "Bea", now, DefaultLease)
	_, err = Renew(t.Context(), db, strconv.FormatInt(i2.ID, 10), "Ada", now.Add(time.Minute), DefaultLease)
	if !errors.Is(err, ErrNotHolder) {
		t.Fatalf("other holder renew err = %v, want ErrNotHolder", err)
	}
	if got := err.Error(); !containsAll(got, "Bea", "held by") {
		t.Fatalf("other holder renew err = %q", got)
	}
}

func TestCreateIssueWithOptions(t *testing.T) {
	db := openTemp(t)
	project, err := CreateProject(t.Context(), db, "Alpha", "Ada", "")
	if err != nil {
		t.Fatal(err)
	}

	if _, err := CreateIssueWithOptions(t.Context(), db, "Bad", "body", CreateIssueOptions{Status: Status("Bogus")}); !errors.Is(err, ErrStatus) {
		t.Fatalf("bad status error = %v, want ErrStatus", err)
	}
	if issues, err := ListIssues(t.Context(), db); err != nil || len(issues) != 0 {
		t.Fatalf("bad status left issues = %+v, err %v", issues, err)
	}

	created, err := CreateIssueWithOptions(t.Context(), db, "Ready work", "body", CreateIssueOptions{
		ProjectID: &project.ID,
		Status:    Ready,
	})
	if err != nil {
		t.Fatal(err)
	}
	if created.Status != Ready || created.ProjectID == nil || *created.ProjectID != project.ID {
		t.Fatalf("created = %+v", created)
	}
	wantStored(t, db, created)
}

func TestClaimErrorMessages(t *testing.T) {
	db := openTemp(t)
	now := time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC)

	backlog, err := CreateIssue(t.Context(), db, "Backlog item", "body")
	if err != nil {
		t.Fatal(err)
	}
	_, err = Claim(t.Context(), db, strconv.FormatInt(backlog.ID, 10), "Ada", now, DefaultLease)
	if !errors.Is(err, ErrNotReady) || !containsAll(err.Error(), "Backlog", "not ready") {
		t.Fatalf("backlog claim err = %v", err)
	}

	ready, err := CreateIssueWithOptions(t.Context(), db, "Held item", "body", CreateIssueOptions{Status: Ready})
	if err != nil {
		t.Fatal(err)
	}
	readyRef := strconv.FormatInt(ready.ID, 10)
	claimed, err := Claim(t.Context(), db, readyRef, "Ada", now, DefaultLease)
	if err != nil {
		t.Fatal(err)
	}
	wantUntil := claimed.Lease.Until.UTC().Format(time.RFC3339Nano)

	_, err = Claim(t.Context(), db, readyRef, "Bea", now.Add(time.Minute), DefaultLease)
	if !errors.Is(err, ErrNotReady) || !containsAll(err.Error(), "In Progress", "held by Ada", wantUntil, "release") {
		t.Fatalf("other actor claim err = %v", err)
	}

	_, err = Claim(t.Context(), db, readyRef, "Ada", now.Add(time.Minute), DefaultLease)
	if !errors.Is(err, ErrNotReady) || !containsAll(err.Error(), "In Progress", "held by Ada", wantUntil, "renew") {
		t.Fatalf("same actor claim err = %v", err)
	}
}

func containsAll(s string, subs ...string) bool {
	for _, sub := range subs {
		found := false
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}
