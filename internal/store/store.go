package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite" // database/sql driver name "sqlite"
)

type Status string

const (
	Backlog    Status = "Backlog"
	Ready      Status = "Ready"
	InProgress Status = "In Progress"
	Done       Status = "Done"
	Canceled   Status = "Canceled"
)

type Issue struct {
	ID          int64
	Title       string
	Description string
	Status      Status
	Log         string
}

var (
	ErrRequired = errors.New("required")
	ErrTitle    = errors.New("title must be one line")
	ErrNotFound = errors.New("not found")
)

const schema = `CREATE TABLE IF NOT EXISTS issue (
	id INTEGER PRIMARY KEY,
	title TEXT NOT NULL,
	description TEXT NOT NULL,
	status TEXT NOT NULL CHECK (status IN ('Backlog','Ready','In Progress','Done','Canceled')),
	log TEXT NOT NULL
)`

const issueColumns = "id, title, description, status, log"

// DefaultPath is the SQLite file for this install, under the user config directory.
func DefaultPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("user config directory: %w", err)
	}
	return filepath.Join(dir, "orke", "orke.db"), nil
}

func Open(path string) (*sql.DB, error) {
	if path == "" {
		return nil, fmt.Errorf("database path is empty")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("database path: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return nil, fmt.Errorf("create database directory: %w", err)
	}

	db, err := sql.Open("sqlite", dsn(abs))
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	// Each connection holds its own page cache, and the driver does not cap the pool.
	db.SetMaxOpenConns(1)

	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("connect database: %w", err)
	}
	if err := createIssueTable(db); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

func createIssueTable(db *sql.DB) error {
	if _, err := db.Exec(schema); err != nil {
		return fmt.Errorf("create issue table: %w", err)
	}
	return nil
}

func dsn(abs string) string {
	u := url.URL{
		Scheme: "file",
		Path:   filepath.ToSlash(abs),
	}
	q := url.Values{}
	q.Set("mode", "rwc")
	q.Set("_foreign_keys", "1")
	q.Set("_busy_timeout", "5000")
	u.RawQuery = q.Encode()
	return u.String()
}

func CreateIssue(ctx context.Context, db *sql.DB, title, description string) (Issue, error) {
	title = strings.TrimSpace(title)
	description = strings.TrimSpace(description)
	switch {
	case title == "":
		return Issue{}, fmt.Errorf("title is %w", ErrRequired)
	case strings.ContainsAny(title, "\r\n\t"):
		return Issue{}, ErrTitle
	case description == "":
		return Issue{}, fmt.Errorf("description is %w", ErrRequired)
	}

	issue := Issue{Title: title, Description: description, Status: Backlog}
	res, err := db.ExecContext(ctx,
		"INSERT INTO issue (title, description, status, log) VALUES (?, ?, ?, ?)",
		issue.Title, issue.Description, string(issue.Status), issue.Log)
	if err != nil {
		return Issue{}, fmt.Errorf("create issue: %w", err)
	}
	if issue.ID, err = res.LastInsertId(); err != nil {
		return Issue{}, fmt.Errorf("create issue: %w", err)
	}
	return issue, nil
}

func ListIssues(ctx context.Context, db *sql.DB) ([]Issue, error) {
	rows, err := db.QueryContext(ctx, "SELECT "+issueColumns+" FROM issue ORDER BY id")
	if err != nil {
		return nil, fmt.Errorf("list issues: %w", err)
	}
	defer rows.Close()

	var issues []Issue
	for rows.Next() {
		issue, err := scanIssue(rows)
		if err != nil {
			return nil, fmt.Errorf("list issues: %w", err)
		}
		issues = append(issues, issue)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list issues: %w", err)
	}
	return issues, nil
}

func GetIssue(ctx context.Context, db *sql.DB, id int64) (Issue, error) {
	issue, err := scanIssue(db.QueryRowContext(ctx, "SELECT "+issueColumns+" FROM issue WHERE id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return Issue{}, fmt.Errorf("issue %d %w", id, ErrNotFound)
	}
	if err != nil {
		return Issue{}, fmt.Errorf("get issue %d: %w", id, err)
	}
	return issue, nil
}

func scanIssue(row interface{ Scan(dest ...any) error }) (Issue, error) {
	var issue Issue
	var status string
	if err := row.Scan(&issue.ID, &issue.Title, &issue.Description, &status, &issue.Log); err != nil {
		return Issue{}, err
	}
	parsed, err := parseStatus(status)
	if err != nil {
		return Issue{}, fmt.Errorf("issue %d: %w", issue.ID, err)
	}
	issue.Status = parsed
	return issue, nil
}

func parseStatus(s string) (Status, error) {
	switch status := Status(s); status {
	case Backlog, Ready, InProgress, Done, Canceled:
		return status, nil
	}
	return "", fmt.Errorf("unknown status %q", s)
}
