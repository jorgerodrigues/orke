package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite" // database/sql driver name "sqlite"
)

type Status string

const (
	Backlog    Status = "Backlog"
	Ready      Status = "Ready"
	InProgress Status = "In Progress"
	Waiting    Status = "Waiting"
	Done       Status = "Done"
	Canceled   Status = "Canceled"
)

type LogEntry struct {
	Actor string
	At    time.Time
	Body  string
}

type Lease struct {
	Actor string
	Until time.Time
}

type Issue struct {
	ID          int64
	Title       string
	Description string
	Status      Status
	ProjectID   *int64
	Lease       *Lease
	Log         []LogEntry
}

type Project struct {
	ID      int64
	Name    string
	Lead    string
	RepoURL string
}

var (
	ErrRequired   = errors.New("required")
	ErrTitle      = errors.New("title must be one line")
	ErrName       = errors.New("name must be one line")
	ErrNotFound   = errors.New("not found")
	ErrNotReady   = errors.New("not ready")
	ErrNotHolder  = errors.New("not the lease holder")
	ErrNotClaimed = errors.New("not claimed")
	ErrAmbiguous  = errors.New("ambiguous")
	ErrDone       = errors.New("done stays done")
	ErrStatus     = errors.New("unknown status")
	ErrLease      = errors.New("lease must be from 1m to 12h")
	ErrDBNotExist = errors.New("database does not exist")
)

const (
	schemaVersion            = 4
	minReadOnlySchemaVersion = 3
)

const (
	DefaultLease = 15 * time.Minute
	minLease     = time.Minute
	maxLease     = 12 * time.Hour
)

const statusValuesSQL = `'Backlog','Ready','In Progress','Waiting','Done','Canceled'`

const createIssueTableSQL = `CREATE TABLE issue (
	id INTEGER PRIMARY KEY,
	title TEXT NOT NULL,
	description TEXT NOT NULL,
	status TEXT NOT NULL CHECK (status IN (` + statusValuesSQL + `))
)`

const createLogEntryTableSQL = `CREATE TABLE log_entry (
	id INTEGER PRIMARY KEY,
	issue_id INTEGER NOT NULL REFERENCES issue(id),
	actor TEXT NOT NULL,
	at TEXT NOT NULL,
	body TEXT NOT NULL
)`

const createProjectTableSQL = `CREATE TABLE project (
	id INTEGER PRIMARY KEY,
	name TEXT NOT NULL,
	lead TEXT,
	repo_url TEXT
)`

const addIssueProjectSQL = `ALTER TABLE issue ADD COLUMN project_id INTEGER REFERENCES project(id)`

const addLeaseActorSQL = `ALTER TABLE issue ADD COLUMN lease_actor TEXT`

const addLeaseUntilSQL = `ALTER TABLE issue ADD COLUMN lease_until INTEGER`

const issueColumns = "id, title, description, status, project_id, lease_actor, lease_until"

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
	if err := migrate(db); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

// OpenReadOnly opens an existing SQLite database without creating or modifying it.
// If the file does not exist, it returns an error wrapping ErrDBNotExist.
func OpenReadOnly(path string) (*sql.DB, error) {
	if path == "" {
		return nil, fmt.Errorf("database path is empty")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("database path: %w", err)
	}
	info, err := os.Stat(abs)
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("database %s: %w", abs, ErrDBNotExist)
	}
	if err != nil {
		return nil, fmt.Errorf("stat database: %w", err)
	}
	if info.IsDir() {
		return nil, fmt.Errorf("open database: %s is a directory", abs)
	}

	db, err := sql.Open("sqlite", dsnReadOnly(abs))
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	db.SetMaxOpenConns(1)

	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("connect database: %w", err)
	}
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("read schema version: %w", err)
	}
	if version > schemaVersion {
		_ = db.Close()
		return nil, fmt.Errorf("schema version %d is newer than %d", version, schemaVersion)
	}
	if version < minReadOnlySchemaVersion {
		_ = db.Close()
		return nil, fmt.Errorf("schema version %d is older than %d; open writable to migrate", version, schemaVersion)
	}
	return db, nil
}

// ReadSchemaVersion reads PRAGMA user_version from an existing database without writing.
func ReadSchemaVersion(path string) (int, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return 0, fmt.Errorf("database path: %w", err)
	}
	db, err := sql.Open("sqlite", dsnReadOnly(abs))
	if err != nil {
		return 0, fmt.Errorf("open database: %w", err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return 0, fmt.Errorf("read schema version: %w", err)
	}
	return version, nil
}

func migrate(db *sql.DB) (err error) {
	if _, err = db.Exec("PRAGMA foreign_keys = OFF"); err != nil {
		return fmt.Errorf("disable foreign keys: %w", err)
	}
	defer func() {
		if _, fkErr := db.Exec("PRAGMA foreign_keys = ON"); fkErr != nil && err == nil {
			err = fmt.Errorf("enable foreign keys: %w", fkErr)
		}
	}()

	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("begin schema: %w", err)
	}
	defer tx.Rollback()

	var version int
	if err := tx.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return fmt.Errorf("read schema version: %w", err)
	}
	if version > schemaVersion {
		return fmt.Errorf("schema version %d is newer than %d", version, schemaVersion)
	}
	if version == schemaVersion {
		return nil
	}
	if version < 1 {
		if _, err := tx.Exec(createIssueTableSQL); err != nil {
			return fmt.Errorf("create issue table: %w", err)
		}
		if _, err := tx.Exec(createLogEntryTableSQL); err != nil {
			return fmt.Errorf("create log entry table: %w", err)
		}
	}
	if version < 2 {
		if _, err := tx.Exec(createProjectTableSQL); err != nil {
			return fmt.Errorf("create project table: %w", err)
		}
		if _, err := tx.Exec(addIssueProjectSQL); err != nil {
			return fmt.Errorf("add issue project: %w", err)
		}
	}
	if version < 3 {
		if _, err := tx.Exec(addLeaseActorSQL); err != nil {
			return fmt.Errorf("add lease actor: %w", err)
		}
		if _, err := tx.Exec(addLeaseUntilSQL); err != nil {
			return fmt.Errorf("add lease until: %w", err)
		}
	}
	if version >= 1 && version < 4 {
		if err := widenIssueStatus(tx); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", schemaVersion)); err != nil {
		return fmt.Errorf("set schema version: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit schema: %w", err)
	}
	return nil
}

func widenIssueStatus(tx *sql.Tx) error {
	statements := []string{
		`CREATE TABLE issue_new (
	id INTEGER PRIMARY KEY,
	title TEXT NOT NULL,
	description TEXT NOT NULL,
	status TEXT NOT NULL CHECK (status IN (` + statusValuesSQL + `)),
	project_id INTEGER REFERENCES project(id),
	lease_actor TEXT,
	lease_until INTEGER
)`,
		`INSERT INTO issue_new (id, title, description, status, project_id, lease_actor, lease_until)
SELECT id, title, description, status, project_id, lease_actor, lease_until FROM issue`,
		`DROP TABLE issue`,
		`ALTER TABLE issue_new RENAME TO issue`,
	}
	for _, statement := range statements {
		if _, err := tx.Exec(statement); err != nil {
			return fmt.Errorf("widen issue status: %w", err)
		}
	}
	rows, err := tx.Query("PRAGMA foreign_key_check")
	if err != nil {
		return fmt.Errorf("widen issue status: %w", err)
	}
	defer rows.Close()
	if rows.Next() {
		return fmt.Errorf("widen issue status: foreign key mismatch")
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("widen issue status: %w", err)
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
	q.Set("_txlock", "immediate")
	u.RawQuery = q.Encode()
	return u.String()
}

func dsnReadOnly(abs string) string {
	u := url.URL{
		Scheme: "file",
		Path:   filepath.ToSlash(abs),
	}
	q := url.Values{}
	q.Set("mode", "ro")
	q.Set("_busy_timeout", "5000")
	u.RawQuery = q.Encode()
	return u.String()
}

type ListFilter struct {
	ProjectID *int64
	Status    *Status
	OpenOnly  bool
}

type IssueSummary struct {
	Issue
	LogCount  int
	LatestLog *LogEntry
}

type ProjectSummary struct {
	Project Project
	Counts  map[Status]int
	Issues  []IssueSummary
}

type CreateIssueOptions struct {
	ProjectID *int64
	Status    Status
}

func CreateIssue(ctx context.Context, db *sql.DB, title, description string) (Issue, error) {
	return CreateIssueWithOptions(ctx, db, title, description, CreateIssueOptions{})
}

func CreateIssueInProject(ctx context.Context, db *sql.DB, title, description string, projectID *int64) (Issue, error) {
	return CreateIssueWithOptions(ctx, db, title, description, CreateIssueOptions{ProjectID: projectID})
}

func CreateIssueWithOptions(ctx context.Context, db *sql.DB, title, description string, opts CreateIssueOptions) (Issue, error) {
	title, err := issueTitle(title)
	if err != nil {
		return Issue{}, err
	}
	if err := checkDescription(description); err != nil {
		return Issue{}, err
	}
	status := Backlog
	if opts.Status != "" {
		parsed, err := parseStatus(string(opts.Status))
		if err != nil {
			return Issue{}, err
		}
		status = parsed
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return Issue{}, fmt.Errorf("create issue: %w", err)
	}
	defer tx.Rollback()

	var projectVal sql.NullInt64
	if opts.ProjectID != nil {
		if err := requireRow(ctx, tx, "project", *opts.ProjectID); err != nil {
			return Issue{}, err
		}
		projectVal = sql.NullInt64{Int64: *opts.ProjectID, Valid: true}
	}

	issue := Issue{Title: title, Description: description, Status: status}
	if opts.ProjectID != nil {
		pid := *opts.ProjectID
		issue.ProjectID = &pid
	}
	res, err := tx.ExecContext(ctx,
		"INSERT INTO issue (title, description, status, project_id) VALUES (?, ?, ?, ?)",
		issue.Title, issue.Description, string(issue.Status), projectVal)
	if err != nil {
		return Issue{}, fmt.Errorf("create issue: %w", err)
	}
	if issue.ID, err = res.LastInsertId(); err != nil {
		return Issue{}, fmt.Errorf("create issue: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return Issue{}, fmt.Errorf("create issue: %w", err)
	}
	return issue, nil
}

func issueTitle(title string) (string, error) {
	title = strings.TrimSpace(title)
	switch {
	case title == "":
		return "", fmt.Errorf("title is %w", ErrRequired)
	case strings.ContainsAny(title, "\r\n\t"):
		return "", ErrTitle
	}
	return title, nil
}

func checkDescription(description string) error {
	if strings.TrimSpace(description) == "" {
		return fmt.Errorf("description is %w", ErrRequired)
	}
	return nil
}

func UpdateIssue(ctx context.Context, db *sql.DB, id int64, title, description *string) (Issue, error) {
	if title == nil && description == nil {
		return Issue{}, fmt.Errorf("title or description is %w", ErrRequired)
	}
	var sets []string
	var args []any
	if title != nil {
		trimmed, err := issueTitle(*title)
		if err != nil {
			return Issue{}, err
		}
		sets = append(sets, "title = ?")
		args = append(args, trimmed)
	}
	if description != nil {
		if err := checkDescription(*description); err != nil {
			return Issue{}, err
		}
		sets = append(sets, "description = ?")
		args = append(args, *description)
	}
	if err := requireRow(ctx, db, "issue", id); err != nil {
		return Issue{}, err
	}
	if _, err := db.ExecContext(ctx, "UPDATE issue SET "+strings.Join(sets, ", ")+" WHERE id = ?", append(args, id)...); err != nil {
		return Issue{}, fmt.Errorf("update issue: %w", err)
	}
	return loadIssue(ctx, db, id)
}

func DeleteIssue(ctx context.Context, db *sql.DB, id int64) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("delete issue: %w", err)
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, "DELETE FROM log_entry WHERE issue_id = ?", id); err != nil {
		return fmt.Errorf("delete issue log: %w", err)
	}
	res, err := tx.ExecContext(ctx, "DELETE FROM issue WHERE id = ?", id)
	if err != nil {
		return fmt.Errorf("delete issue: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("delete issue: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("issue %d %w", id, ErrNotFound)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("delete issue: %w", err)
	}
	return nil
}

func CreateProject(ctx context.Context, db *sql.DB, name, lead, repoURL string) (Project, error) {
	name, err := projectName(name)
	if err != nil {
		return Project{}, err
	}
	leadValue := blankAsNull(strings.TrimSpace(lead))
	repoValue := blankAsNull(repoURL)
	project := Project{Name: name, Lead: leadValue.String, RepoURL: repoValue.String}
	res, err := db.ExecContext(ctx,
		"INSERT INTO project (name, lead, repo_url) VALUES (?, ?, ?)",
		project.Name, leadValue, repoValue)
	if err != nil {
		return Project{}, fmt.Errorf("create project: %w", err)
	}
	if project.ID, err = res.LastInsertId(); err != nil {
		return Project{}, fmt.Errorf("create project: %w", err)
	}
	return project, nil
}

func projectName(name string) (string, error) {
	name = strings.TrimSpace(name)
	switch {
	case name == "":
		return "", fmt.Errorf("name is %w", ErrRequired)
	case strings.ContainsAny(name, "\r\n\t"):
		return "", ErrName
	}
	return name, nil
}

func blankAsNull(s string) sql.NullString {
	if strings.TrimSpace(s) == "" {
		return sql.NullString{}
	}
	return sql.NullString{String: s, Valid: true}
}

func UpdateProject(ctx context.Context, db *sql.DB, id int64, name, lead, repoURL *string) (Project, error) {
	if name == nil && lead == nil && repoURL == nil {
		return Project{}, fmt.Errorf("name, lead, or repo is %w", ErrRequired)
	}
	var sets []string
	var args []any
	if name != nil {
		trimmed, err := projectName(*name)
		if err != nil {
			return Project{}, err
		}
		sets = append(sets, "name = ?")
		args = append(args, trimmed)
	}
	if lead != nil {
		sets = append(sets, "lead = ?")
		args = append(args, blankAsNull(strings.TrimSpace(*lead)))
	}
	if repoURL != nil {
		sets = append(sets, "repo_url = ?")
		args = append(args, blankAsNull(*repoURL))
	}
	if err := requireRow(ctx, db, "project", id); err != nil {
		return Project{}, err
	}
	if _, err := db.ExecContext(ctx, "UPDATE project SET "+strings.Join(sets, ", ")+" WHERE id = ?", append(args, id)...); err != nil {
		return Project{}, fmt.Errorf("update project: %w", err)
	}
	return GetProject(ctx, db, id)
}

func DeleteProject(ctx context.Context, db *sql.DB, id int64) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("delete project: %w", err)
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, "UPDATE issue SET project_id = NULL WHERE project_id = ?", id); err != nil {
		return fmt.Errorf("detach project issues: %w", err)
	}
	res, err := tx.ExecContext(ctx, "DELETE FROM project WHERE id = ?", id)
	if err != nil {
		return fmt.Errorf("delete project: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("delete project: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("project %d %w", id, ErrNotFound)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("delete project: %w", err)
	}
	return nil
}

func ListProjects(ctx context.Context, db *sql.DB) ([]Project, error) {
	rows, err := db.QueryContext(ctx, "SELECT id, name, lead, repo_url FROM project ORDER BY id")
	if err != nil {
		return nil, fmt.Errorf("list projects: %w", err)
	}
	defer rows.Close()

	var projects []Project
	for rows.Next() {
		project, err := scanProject(rows)
		if err != nil {
			return nil, fmt.Errorf("list projects: %w", err)
		}
		projects = append(projects, project)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list projects: %w", err)
	}
	return projects, nil
}

func GetProject(ctx context.Context, db *sql.DB, id int64) (Project, error) {
	project, err := scanProject(db.QueryRowContext(ctx, "SELECT id, name, lead, repo_url FROM project WHERE id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return Project{}, fmt.Errorf("project %d %w", id, ErrNotFound)
	}
	if err != nil {
		return Project{}, fmt.Errorf("get project %d: %w", id, err)
	}
	return project, nil
}

func scanProject(row interface{ Scan(dest ...any) error }) (Project, error) {
	var project Project
	var lead, repoURL sql.NullString
	if err := row.Scan(&project.ID, &project.Name, &lead, &repoURL); err != nil {
		return Project{}, err
	}
	project.Lead = lead.String
	project.RepoURL = repoURL.String
	return project, nil
}

func AttachIssue(ctx context.Context, db *sql.DB, issueID, projectID int64) error {
	if err := requireRow(ctx, db, "issue", issueID); err != nil {
		return err
	}
	if err := requireRow(ctx, db, "project", projectID); err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, "UPDATE issue SET project_id = ? WHERE id = ?", projectID, issueID); err != nil {
		return fmt.Errorf("attach issue: %w", err)
	}
	return nil
}

func requireRow(ctx context.Context, db sqlQueryer, table string, id int64) error {
	var one int
	err := db.QueryRowContext(ctx, "SELECT 1 FROM "+table+" WHERE id = ?", id).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%s %d %w", table, id, ErrNotFound)
	}
	if err != nil {
		return fmt.Errorf("%s %d: %w", table, id, err)
	}
	return nil
}

func ListIssues(ctx context.Context, db *sql.DB) ([]Issue, error) {
	return listIssuesAt(ctx, db, time.Now())
}

func listIssuesAt(ctx context.Context, db sqlQueryer, now time.Time) ([]Issue, error) {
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
		applyLeaseExpiry(&issue, now)
		issues = append(issues, issue)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list issues: %w", err)
	}
	return issues, nil
}

func CountLogs(ctx context.Context, db *sql.DB) (map[int64]int, error) {
	return countLogsAt(ctx, db, time.Now())
}

func countLogsAt(ctx context.Context, db sqlQueryer, now time.Time) (map[int64]int, error) {
	rows, err := db.QueryContext(ctx, "SELECT issue_id, COUNT(*) FROM log_entry GROUP BY issue_id")
	if err != nil {
		return nil, fmt.Errorf("count logs: %w", err)
	}
	defer rows.Close()

	counts := map[int64]int{}
	for rows.Next() {
		var id int64
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, fmt.Errorf("count logs: %w", err)
		}
		counts[id] = n
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("count logs: %w", err)
	}
	expRows, err := db.QueryContext(ctx, `
		SELECT id FROM issue
		WHERE status = ? AND lease_actor IS NOT NULL AND lease_actor != ''
		  AND lease_until IS NOT NULL AND lease_until <= ?`,
		string(InProgress), now.UTC().UnixNano())
	if err != nil {
		return nil, fmt.Errorf("count logs: %w", err)
	}
	defer expRows.Close()
	for expRows.Next() {
		var id int64
		if err := expRows.Scan(&id); err != nil {
			return nil, fmt.Errorf("count logs: %w", err)
		}
		counts[id]++
	}
	if err := expRows.Err(); err != nil {
		return nil, fmt.Errorf("count logs: %w", err)
	}
	return counts, nil
}

func GetIssue(ctx context.Context, db *sql.DB, id int64) (Issue, error) {
	return getIssueAt(ctx, db, id, time.Now())
}

// GetIssueLast returns an issue and, when last >= 0, keeps only the last N log entries.
// It also returns the total number of log entries before truncation.
func GetIssueLast(ctx context.Context, db *sql.DB, id int64, last int) (Issue, int, error) {
	issue, err := getIssueAt(ctx, db, id, time.Now())
	if err != nil {
		return Issue{}, 0, err
	}
	total := len(issue.Log)
	if last >= 0 && total > last {
		issue.Log = issue.Log[total-last:]
	}
	return issue, total, nil
}

func ListIssueSummaries(ctx context.Context, db *sql.DB, filter ListFilter) ([]IssueSummary, error) {
	return listIssueSummariesAt(ctx, db, filter, time.Now())
}

func listIssueSummariesAt(ctx context.Context, db sqlQueryer, filter ListFilter, now time.Time) ([]IssueSummary, error) {
	query := "SELECT " + issueColumns + " FROM issue"
	var args []any
	if filter.ProjectID != nil {
		query += " WHERE project_id = ?"
		args = append(args, *filter.ProjectID)
	}
	query += " ORDER BY id"

	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list issues: %w", err)
	}
	defer rows.Close()

	type rowItem struct {
		issue   Issue
		expired *LogEntry
	}
	var items []rowItem
	for rows.Next() {
		issue, err := scanIssue(rows)
		if err != nil {
			return nil, fmt.Errorf("list issues: %w", err)
		}
		expired := applyLeaseExpiry(&issue, now)
		if filter.Status != nil && issue.Status != *filter.Status {
			continue
		}
		if filter.OpenOnly && (issue.Status == Done || issue.Status == Canceled) {
			continue
		}
		items = append(items, rowItem{issue: issue, expired: expired})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list issues: %w", err)
	}
	if len(items) == 0 {
		return []IssueSummary{}, nil
	}

	counts, err := persistedLogCounts(ctx, db)
	if err != nil {
		return nil, err
	}
	latest, err := persistedLatestLogs(ctx, db)
	if err != nil {
		return nil, err
	}

	summaries := make([]IssueSummary, 0, len(items))
	for _, item := range items {
		summary := IssueSummary{
			Issue:    item.issue,
			LogCount: counts[item.issue.ID],
		}
		if entry, ok := latest[item.issue.ID]; ok {
			e := entry
			summary.LatestLog = &e
		}
		if item.expired != nil {
			summary.LogCount++
			e := *item.expired
			summary.LatestLog = &e
		}
		summaries = append(summaries, summary)
	}
	return summaries, nil
}

func persistedLogCounts(ctx context.Context, db sqlQueryer) (map[int64]int, error) {
	rows, err := db.QueryContext(ctx, "SELECT issue_id, COUNT(*) FROM log_entry GROUP BY issue_id")
	if err != nil {
		return nil, fmt.Errorf("count logs: %w", err)
	}
	defer rows.Close()

	counts := map[int64]int{}
	for rows.Next() {
		var id int64
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, fmt.Errorf("count logs: %w", err)
		}
		counts[id] = n
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("count logs: %w", err)
	}
	return counts, nil
}

func persistedLatestLogs(ctx context.Context, db sqlQueryer) (map[int64]LogEntry, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT le.issue_id, le.actor, le.at, le.body
		FROM log_entry le
		INNER JOIN (
			SELECT issue_id, MAX(id) AS max_id FROM log_entry GROUP BY issue_id
		) latest ON le.id = latest.max_id`)
	if err != nil {
		return nil, fmt.Errorf("load latest logs: %w", err)
	}
	defer rows.Close()

	latest := map[int64]LogEntry{}
	for rows.Next() {
		var issueID int64
		var entry LogEntry
		var at string
		if err := rows.Scan(&issueID, &entry.Actor, &at, &entry.Body); err != nil {
			return nil, fmt.Errorf("load latest logs: %w", err)
		}
		entry.At, err = time.Parse(time.RFC3339Nano, at)
		if err != nil {
			return nil, fmt.Errorf("log time %q: %w", at, err)
		}
		latest[issueID] = entry
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("load latest logs: %w", err)
	}
	return latest, nil
}

func GetProjectSummary(ctx context.Context, db *sql.DB, id int64) (ProjectSummary, error) {
	project, err := GetProject(ctx, db, id)
	if err != nil {
		return ProjectSummary{}, err
	}
	issues, err := ListIssueSummaries(ctx, db, ListFilter{ProjectID: &id})
	if err != nil {
		return ProjectSummary{}, err
	}
	counts := map[Status]int{}
	for _, item := range issues {
		counts[item.Status]++
	}
	return ProjectSummary{
		Project: project,
		Counts:  counts,
		Issues:  issues,
	}, nil
}

func ParseStatus(s string) (Status, error) {
	return parseStatus(s)
}

func getIssueAt(ctx context.Context, db sqlQueryer, id int64, now time.Time) (Issue, error) {
	issue, err := loadIssue(ctx, db, id)
	if err != nil {
		return Issue{}, err
	}
	if entry := applyLeaseExpiry(&issue, now); entry != nil {
		issue.Log = append(issue.Log, *entry)
	}
	return issue, nil
}

func AddLogEntry(ctx context.Context, db *sql.DB, issueID int64, actor string, at time.Time, body string) error {
	if strings.TrimSpace(actor) == "" {
		return fmt.Errorf("actor is %w", ErrRequired)
	}
	if strings.TrimSpace(body) == "" {
		return fmt.Errorf("body is %w", ErrRequired)
	}
	var one int
	err := db.QueryRowContext(ctx, "SELECT 1 FROM issue WHERE id = ?", issueID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("issue %d %w", issueID, ErrNotFound)
	}
	if err != nil {
		return fmt.Errorf("add log entry: %w", err)
	}
	return insertLog(ctx, db, issueID, actor, at, body)
}

type sqlExec interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

type sqlQueryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func insertLog(ctx context.Context, ex sqlExec, issueID int64, actor string, at time.Time, body string) error {
	_, err := ex.ExecContext(ctx,
		"INSERT INTO log_entry (issue_id, actor, at, body) VALUES (?, ?, ?, ?)",
		issueID, actor, at.UTC().Format(time.RFC3339Nano), body)
	if err != nil {
		return fmt.Errorf("add log entry: %w", err)
	}
	return nil
}

func loadLog(ctx context.Context, db sqlQueryer, issueID int64) ([]LogEntry, error) {
	rows, err := db.QueryContext(ctx,
		"SELECT actor, at, body FROM log_entry WHERE issue_id = ? ORDER BY id", issueID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var entries []LogEntry
	for rows.Next() {
		var entry LogEntry
		var at string
		if err := rows.Scan(&entry.Actor, &at, &entry.Body); err != nil {
			return nil, err
		}
		entry.At, err = time.Parse(time.RFC3339Nano, at)
		if err != nil {
			return nil, fmt.Errorf("log time %q: %w", at, err)
		}
		entries = append(entries, entry)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return entries, nil
}

func scanIssue(row interface{ Scan(dest ...any) error }) (Issue, error) {
	var issue Issue
	var status string
	var projectID sql.NullInt64
	var leaseActor sql.NullString
	var leaseUntil sql.NullInt64
	if err := row.Scan(&issue.ID, &issue.Title, &issue.Description, &status, &projectID, &leaseActor, &leaseUntil); err != nil {
		return Issue{}, err
	}
	if projectID.Valid {
		id := projectID.Int64
		issue.ProjectID = &id
	}
	if leaseActor.Valid && leaseUntil.Valid {
		issue.Lease = &Lease{
			Actor: leaseActor.String,
			Until: time.Unix(0, leaseUntil.Int64).UTC(),
		}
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
	case Backlog, Ready, InProgress, Waiting, Done, Canceled:
		return status, nil
	}
	return "", fmt.Errorf("%w %q", ErrStatus, s)
}

func applyLeaseExpiry(issue *Issue, now time.Time) *LogEntry {
	if issue.Status != InProgress || issue.Lease == nil || issue.Lease.Until.After(now.UTC()) {
		return nil
	}
	actor := issue.Lease.Actor
	until := issue.Lease.Until.UTC()
	issue.Status = Ready
	issue.Lease = nil
	if actor == "" {
		return nil
	}
	return &LogEntry{
		Actor: "orke",
		At:    until,
		Body:  fmt.Sprintf("lease for %s expired; returned to Ready", actor),
	}
}

func materializeExpiredTx(ctx context.Context, tx *sql.Tx, id int64, now time.Time) (expired bool, actor string, err error) {
	var status string
	var leaseActor sql.NullString
	var leaseUntil sql.NullInt64
	err = tx.QueryRowContext(ctx,
		"SELECT status, lease_actor, lease_until FROM issue WHERE id = ?", id).
		Scan(&status, &leaseActor, &leaseUntil)
	if errors.Is(err, sql.ErrNoRows) {
		return false, "", fmt.Errorf("issue %d %w", id, ErrNotFound)
	}
	if err != nil {
		return false, "", fmt.Errorf("expire lease: %w", err)
	}
	if status != string(InProgress) || !leaseUntil.Valid || leaseUntil.Int64 > now.UTC().UnixNano() {
		return false, "", nil
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE issue
		SET status = ?, lease_actor = NULL, lease_until = NULL
		WHERE id = ?`,
		string(Ready), id); err != nil {
		return false, "", fmt.Errorf("expire lease: %w", err)
	}
	if leaseActor.Valid && leaseActor.String != "" {
		until := time.Unix(0, leaseUntil.Int64).UTC()
		body := fmt.Sprintf("lease for %s expired; returned to Ready", leaseActor.String)
		if err := insertLog(ctx, tx, id, "orke", until, body); err != nil {
			return false, "", err
		}
		return true, leaseActor.String, nil
	}
	return true, "", nil
}

func resolveIssue(ctx context.Context, db sqlQueryer, ref string) (int64, error) {
	if id, err := strconv.ParseInt(ref, 10, 64); err == nil {
		if err := requireRow(ctx, db, "issue", id); err != nil {
			return 0, err
		}
		return id, nil
	}
	rows, err := db.QueryContext(ctx, "SELECT id FROM issue WHERE title = ? ORDER BY id", ref)
	if err != nil {
		return 0, fmt.Errorf("resolve issue: %w", err)
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return 0, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	switch len(ids) {
	case 0:
		return 0, fmt.Errorf("issue %q %w", ref, ErrNotFound)
	case 1:
		return ids[0], nil
	default:
		return 0, fmt.Errorf("issue %q %w", ref, ErrAmbiguous)
	}
}

func Claim(ctx context.Context, db *sql.DB, ref, actor string, now time.Time, lease time.Duration) (Issue, error) {
	actor, err := displayName(actor)
	if err != nil {
		return Issue{}, err
	}
	if err := checkLease(lease); err != nil {
		return Issue{}, err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return Issue{}, fmt.Errorf("claim issue: %w", err)
	}
	defer tx.Rollback()

	id, err := resolveIssue(ctx, tx, ref)
	if err != nil {
		return Issue{}, err
	}
	if _, _, err := materializeExpiredTx(ctx, tx, id, now); err != nil {
		return Issue{}, err
	}
	until := now.UTC().Add(lease)
	res, err := tx.ExecContext(ctx, `
		UPDATE issue
		SET status = ?, lease_actor = ?, lease_until = ?
		WHERE id = ? AND status = ?`,
		string(InProgress), actor, until.UnixNano(), id, string(Ready))
	if err != nil {
		return Issue{}, fmt.Errorf("claim issue: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return Issue{}, fmt.Errorf("claim issue: %w", err)
	}
	if n == 0 {
		issue, loadErr := loadIssue(ctx, tx, id)
		if loadErr != nil {
			return Issue{}, loadErr
		}
		if issue.Status == InProgress && issue.Lease != nil {
			untilStr := issue.Lease.Until.UTC().Format(time.RFC3339Nano)
			if issue.Lease.Actor == actor {
				return Issue{}, fmt.Errorf("issue %d is %s, held by %s until %s; renew it instead (%w)", id, issue.Status, issue.Lease.Actor, untilStr, ErrNotReady)
			}
			return Issue{}, fmt.Errorf("issue %d is %s, held by %s until %s; release it first to take over (%w)", id, issue.Status, issue.Lease.Actor, untilStr, ErrNotReady)
		}
		return Issue{}, fmt.Errorf("issue %d is %s (%w)", id, issue.Status, ErrNotReady)
	}
	issue, err := loadIssue(ctx, tx, id)
	if err != nil {
		return Issue{}, err
	}
	if err := tx.Commit(); err != nil {
		return Issue{}, fmt.Errorf("claim issue: %w", err)
	}
	return issue, nil
}

func Renew(ctx context.Context, db *sql.DB, ref, actor string, now time.Time, lease time.Duration) (Issue, error) {
	actor, err := displayName(actor)
	if err != nil {
		return Issue{}, err
	}
	if err := checkLease(lease); err != nil {
		return Issue{}, err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return Issue{}, fmt.Errorf("renew issue: %w", err)
	}
	defer tx.Rollback()

	id, err := resolveIssue(ctx, tx, ref)
	if err != nil {
		return Issue{}, err
	}
	expired, expiredActor, err := materializeExpiredTx(ctx, tx, id, now)
	if err != nil {
		return Issue{}, err
	}
	until := now.UTC().Add(lease)
	res, err := tx.ExecContext(ctx, `
		UPDATE issue
		SET lease_until = ?
		WHERE id = ? AND status = ? AND lease_actor = ? AND lease_until IS NOT NULL AND lease_until > ?`,
		until.UnixNano(), id, string(InProgress), actor, now.UTC().UnixNano())
	if err != nil {
		return Issue{}, fmt.Errorf("renew issue: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return Issue{}, fmt.Errorf("renew issue: %w", err)
	}
	if n == 0 {
		issue, loadErr := loadIssue(ctx, tx, id)
		if loadErr != nil {
			return Issue{}, loadErr
		}
		if expired {
			if err := tx.Commit(); err != nil {
				return Issue{}, fmt.Errorf("renew issue: %w", err)
			}
			if expiredActor != "" {
				return Issue{}, fmt.Errorf("issue %d lease for %s expired; issue is Ready, claim it again (%w)", id, expiredActor, ErrNotClaimed)
			}
			return Issue{}, fmt.Errorf("issue %d lease expired; issue is Ready, claim it again (%w)", id, ErrNotClaimed)
		}
		if issue.Lease != nil && issue.Lease.Actor != actor {
			return Issue{}, fmt.Errorf("issue %d is held by %s until %s: %w", id, issue.Lease.Actor, issue.Lease.Until.UTC().Format(time.RFC3339Nano), ErrNotHolder)
		}
		if issue.Status == Ready {
			return Issue{}, fmt.Errorf("issue %d is Ready; claim it first (%w)", id, ErrNotClaimed)
		}
		return Issue{}, fmt.Errorf("issue %d is %s, not claimed (%w)", id, issue.Status, ErrNotClaimed)
	}
	issue, err := loadIssue(ctx, tx, id)
	if err != nil {
		return Issue{}, err
	}
	if err := tx.Commit(); err != nil {
		return Issue{}, fmt.Errorf("renew issue: %w", err)
	}
	return issue, nil
}

func Release(ctx context.Context, db *sql.DB, ref, actor string, now time.Time) (Issue, error) {
	if _, err := displayName(actor); err != nil {
		return Issue{}, err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return Issue{}, fmt.Errorf("release issue: %w", err)
	}
	defer tx.Rollback()

	id, err := resolveIssue(ctx, tx, ref)
	if err != nil {
		return Issue{}, err
	}
	if _, _, err := materializeExpiredTx(ctx, tx, id, now); err != nil {
		return Issue{}, err
	}
	res, err := tx.ExecContext(ctx, `
		UPDATE issue
		SET status = ?, lease_actor = NULL, lease_until = NULL
		WHERE id = ? AND status = ? AND lease_actor IS NOT NULL`,
		string(Ready), id, string(InProgress))
	if err != nil {
		return Issue{}, fmt.Errorf("release issue: %w", err)
	}
	if _, err := res.RowsAffected(); err != nil {
		return Issue{}, fmt.Errorf("release issue: %w", err)
	}
	issue, err := loadIssue(ctx, tx, id)
	if err != nil {
		return Issue{}, err
	}
	if err := tx.Commit(); err != nil {
		return Issue{}, fmt.Errorf("release issue: %w", err)
	}
	return issue, nil
}

func SetStatus(ctx context.Context, db *sql.DB, ref, actor, next, note string, at time.Time) (Issue, error) {
	actor, err := displayName(actor)
	if err != nil {
		return Issue{}, err
	}
	status, err := parseStatus(next)
	if err != nil {
		return Issue{}, err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return Issue{}, fmt.Errorf("set status: %w", err)
	}
	defer tx.Rollback()

	id, err := resolveIssue(ctx, tx, ref)
	if err != nil {
		return Issue{}, err
	}
	if _, _, err := materializeExpiredTx(ctx, tx, id, at); err != nil {
		return Issue{}, err
	}
	var res sql.Result
	if status == InProgress {
		res, err = tx.ExecContext(ctx,
			"UPDATE issue SET status = ? WHERE id = ? AND status != ?",
			string(status), id, string(Done))
	} else if status == Done {
		res, err = tx.ExecContext(ctx,
			"UPDATE issue SET status = ?, lease_actor = NULL, lease_until = NULL WHERE id = ?",
			string(status), id)
	} else {
		res, err = tx.ExecContext(ctx, `
			UPDATE issue
			SET status = ?, lease_actor = NULL, lease_until = NULL
			WHERE id = ? AND status != ?`,
			string(status), id, string(Done))
	}
	if err != nil {
		return Issue{}, fmt.Errorf("set status: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return Issue{}, fmt.Errorf("set status: %w", err)
	}
	if n == 0 {
		return Issue{}, fmt.Errorf("issue %d %w", id, ErrDone)
	}
	if (status == Canceled || status == Waiting) && strings.TrimSpace(note) != "" {
		if err := insertLog(ctx, tx, id, actor, at, note); err != nil {
			return Issue{}, err
		}
	}
	issue, err := loadIssue(ctx, tx, id)
	if err != nil {
		return Issue{}, err
	}
	if err := tx.Commit(); err != nil {
		return Issue{}, fmt.Errorf("set status: %w", err)
	}
	return issue, nil
}

type LogResult struct {
	IssueID       int64
	Actor         string
	At            time.Time
	WarnNotHolder bool
	LeaseExtended bool
	LeaseUntil    *time.Time
}

func AppendLog(ctx context.Context, db *sql.DB, ref, actor, body string, at time.Time) (LogResult, error) {
	actor, err := displayName(actor)
	if err != nil {
		return LogResult{}, err
	}
	if strings.TrimSpace(body) == "" {
		return LogResult{}, fmt.Errorf("body is %w", ErrRequired)
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return LogResult{}, fmt.Errorf("add log entry: %w", err)
	}
	defer tx.Rollback()

	id, err := resolveIssue(ctx, tx, ref)
	if err != nil {
		return LogResult{}, err
	}
	if _, _, err := materializeExpiredTx(ctx, tx, id, at); err != nil {
		return LogResult{}, err
	}

	var status string
	var leaseActor sql.NullString
	var leaseUntil sql.NullInt64
	err = tx.QueryRowContext(ctx,
		"SELECT status, lease_actor, lease_until FROM issue WHERE id = ?", id).
		Scan(&status, &leaseActor, &leaseUntil)
	if errors.Is(err, sql.ErrNoRows) {
		return LogResult{}, fmt.Errorf("issue %d %w", id, ErrNotFound)
	}
	if err != nil {
		return LogResult{}, fmt.Errorf("add log entry: %w", err)
	}
	if err := insertLog(ctx, tx, id, actor, at, body); err != nil {
		return LogResult{}, err
	}

	res := LogResult{
		IssueID: id,
		Actor:   actor,
		At:      at.UTC(),
	}

	nowNano := at.UTC().UnixNano()
	next := at.UTC().Add(DefaultLease)
	nextNano := next.UnixNano()
	held := status == string(InProgress) &&
		leaseActor.Valid && leaseActor.String == actor &&
		leaseUntil.Valid && leaseUntil.Int64 > nowNano
	if held {
		if leaseUntil.Int64 < nextNano {
			if _, err := tx.ExecContext(ctx, `
				UPDATE issue
				SET lease_until = ?
				WHERE id = ? AND status = ? AND lease_actor = ? AND lease_until IS NOT NULL AND lease_until > ? AND lease_until < ?`,
				nextNano, id, string(InProgress), actor, nowNano, nextNano); err != nil {
				return LogResult{}, fmt.Errorf("add log entry: %w", err)
			}
			res.LeaseExtended = true
			res.LeaseUntil = &next
		} else {
			existing := time.Unix(0, leaseUntil.Int64).UTC()
			res.LeaseUntil = &existing
		}
	}
	if err := tx.Commit(); err != nil {
		return LogResult{}, fmt.Errorf("add log entry: %w", err)
	}
	res.WarnNotHolder = (status == string(Ready) || status == string(InProgress)) && !held
	return res, nil
}

func checkLease(lease time.Duration) error {
	if lease < minLease || lease > maxLease {
		return ErrLease
	}
	return nil
}

func displayName(actor string) (string, error) {
	actor = strings.TrimSpace(actor)
	switch {
	case actor == "":
		return "", fmt.Errorf("actor is %w", ErrRequired)
	case strings.ContainsAny(actor, "\r\n\t"):
		return "", ErrName
	}
	return actor, nil
}

func loadIssue(ctx context.Context, db sqlQueryer, id int64) (Issue, error) {
	issue, err := scanIssue(db.QueryRowContext(ctx, "SELECT "+issueColumns+" FROM issue WHERE id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return Issue{}, fmt.Errorf("issue %d %w", id, ErrNotFound)
	}
	if err != nil {
		return Issue{}, fmt.Errorf("get issue %d: %w", id, err)
	}
	issue.Log, err = loadLog(ctx, db, issue.ID)
	if err != nil {
		return Issue{}, fmt.Errorf("get issue %d: %w", id, err)
	}
	return issue, nil
}
