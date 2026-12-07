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
	ErrRequired  = errors.New("required")
	ErrTitle     = errors.New("title must be one line")
	ErrName      = errors.New("name must be one line")
	ErrNotFound  = errors.New("not found")
	ErrNotReady  = errors.New("not ready")
	ErrNotHolder = errors.New("not the lease holder")
	ErrAmbiguous = errors.New("ambiguous")
	ErrDone      = errors.New("done stays done")
	ErrStatus    = errors.New("unknown status")
	ErrLease     = errors.New("lease must be from 1m to 12h")
)

const schemaVersion = 4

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

func CreateIssue(ctx context.Context, db *sql.DB, title, description string) (Issue, error) {
	title, err := issueTitle(title)
	if err != nil {
		return Issue{}, err
	}
	if err := checkDescription(description); err != nil {
		return Issue{}, err
	}

	issue := Issue{Title: title, Description: description, Status: Backlog}
	res, err := db.ExecContext(ctx,
		"INSERT INTO issue (title, description, status) VALUES (?, ?, ?)",
		issue.Title, issue.Description, string(issue.Status))
	if err != nil {
		return Issue{}, fmt.Errorf("create issue: %w", err)
	}
	if issue.ID, err = res.LastInsertId(); err != nil {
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

func requireRow(ctx context.Context, db *sql.DB, table string, id int64) error {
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
	if err := expireLeases(ctx, db, time.Now()); err != nil {
		return nil, err
	}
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

func CountLogs(ctx context.Context, db *sql.DB) (map[int64]int, error) {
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

func GetIssue(ctx context.Context, db *sql.DB, id int64) (Issue, error) {
	if err := expireLeases(ctx, db, time.Now()); err != nil {
		return Issue{}, err
	}
	return loadIssue(ctx, db, id)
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

func insertLog(ctx context.Context, ex sqlExec, issueID int64, actor string, at time.Time, body string) error {
	_, err := ex.ExecContext(ctx,
		"INSERT INTO log_entry (issue_id, actor, at, body) VALUES (?, ?, ?, ?)",
		issueID, actor, at.UTC().Format(time.RFC3339Nano), body)
	if err != nil {
		return fmt.Errorf("add log entry: %w", err)
	}
	return nil
}

func loadLog(ctx context.Context, db *sql.DB, issueID int64) ([]LogEntry, error) {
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

func expireLeases(ctx context.Context, db *sql.DB, now time.Time) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("expire leases: %w", err)
	}
	defer tx.Rollback()

	rows, err := tx.QueryContext(ctx, `
		SELECT id, lease_actor FROM issue
		WHERE status = ? AND lease_until IS NOT NULL AND lease_until <= ?`,
		string(InProgress), now.UTC().UnixNano())
	if err != nil {
		return fmt.Errorf("expire leases: %w", err)
	}
	defer rows.Close()
	type expiredLease struct {
		id    int64
		actor sql.NullString
	}
	var expired []expiredLease
	for rows.Next() {
		var item expiredLease
		if err := rows.Scan(&item.id, &item.actor); err != nil {
			return fmt.Errorf("expire leases: %w", err)
		}
		expired = append(expired, item)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("expire leases: %w", err)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("expire leases: %w", err)
	}

	for _, item := range expired {
		res, err := tx.ExecContext(ctx, `
			UPDATE issue
			SET status = ?, lease_actor = NULL, lease_until = NULL
			WHERE id = ? AND status = ? AND lease_until IS NOT NULL AND lease_until <= ?`,
			string(Ready), item.id, string(InProgress), now.UTC().UnixNano())
		if err != nil {
			return fmt.Errorf("expire leases: %w", err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("expire leases: %w", err)
		}
		if n == 0 || !item.actor.Valid || item.actor.String == "" {
			continue
		}
		body := fmt.Sprintf("lease for %s expired; returned to Ready", item.actor.String)
		if err := insertLog(ctx, tx, item.id, "orke", now, body); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("expire leases: %w", err)
	}
	return nil
}

func resolveIssue(ctx context.Context, db *sql.DB, ref string) (int64, error) {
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
	if err := expireLeases(ctx, db, now); err != nil {
		return Issue{}, err
	}
	id, err := resolveIssue(ctx, db, ref)
	if err != nil {
		return Issue{}, err
	}
	until := now.UTC().Add(lease)
	res, err := db.ExecContext(ctx, `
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
		return Issue{}, fmt.Errorf("issue %d %w", id, ErrNotReady)
	}
	return loadIssue(ctx, db, id)
}

func Renew(ctx context.Context, db *sql.DB, ref, actor string, now time.Time, lease time.Duration) (Issue, error) {
	actor, err := displayName(actor)
	if err != nil {
		return Issue{}, err
	}
	if err := checkLease(lease); err != nil {
		return Issue{}, err
	}
	if err := expireLeases(ctx, db, now); err != nil {
		return Issue{}, err
	}
	id, err := resolveIssue(ctx, db, ref)
	if err != nil {
		return Issue{}, err
	}
	until := now.UTC().Add(lease)
	res, err := db.ExecContext(ctx, `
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
		issue, loadErr := loadIssue(ctx, db, id)
		if loadErr != nil {
			return Issue{}, loadErr
		}
		if issue.Lease != nil && issue.Lease.Actor != actor {
			return Issue{}, fmt.Errorf("issue %d %w", id, ErrNotHolder)
		}
		return Issue{}, fmt.Errorf("issue %d %w", id, ErrNotReady)
	}
	return loadIssue(ctx, db, id)
}

func Release(ctx context.Context, db *sql.DB, ref, actor string, now time.Time) (Issue, error) {
	if _, err := displayName(actor); err != nil {
		return Issue{}, err
	}
	if err := expireLeases(ctx, db, now); err != nil {
		return Issue{}, err
	}
	id, err := resolveIssue(ctx, db, ref)
	if err != nil {
		return Issue{}, err
	}
	res, err := db.ExecContext(ctx, `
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
	return loadIssue(ctx, db, id)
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
	id, err := resolveIssue(ctx, db, ref)
	if err != nil {
		return Issue{}, err
	}
	var res sql.Result
	if status == InProgress {
		res, err = db.ExecContext(ctx,
			"UPDATE issue SET status = ? WHERE id = ? AND status != ?",
			string(status), id, string(Done))
	} else if status == Done {
		res, err = db.ExecContext(ctx,
			"UPDATE issue SET status = ?, lease_actor = NULL, lease_until = NULL WHERE id = ?",
			string(status), id)
	} else {
		res, err = db.ExecContext(ctx, `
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
		if err := AddLogEntry(ctx, db, id, actor, at, note); err != nil {
			return Issue{}, err
		}
	}
	return loadIssue(ctx, db, id)
}

func AppendLog(ctx context.Context, db *sql.DB, ref, actor, body string, at time.Time) (bool, error) {
	actor, err := displayName(actor)
	if err != nil {
		return false, err
	}
	if strings.TrimSpace(body) == "" {
		return false, fmt.Errorf("body is %w", ErrRequired)
	}
	id, err := resolveIssue(ctx, db, ref)
	if err != nil {
		return false, err
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("add log entry: %w", err)
	}
	defer tx.Rollback()

	var status string
	var leaseActor sql.NullString
	var leaseUntil sql.NullInt64
	err = tx.QueryRowContext(ctx,
		"SELECT status, lease_actor, lease_until FROM issue WHERE id = ?", id).
		Scan(&status, &leaseActor, &leaseUntil)
	if errors.Is(err, sql.ErrNoRows) {
		return false, fmt.Errorf("issue %d %w", id, ErrNotFound)
	}
	if err != nil {
		return false, fmt.Errorf("add log entry: %w", err)
	}
	if err := insertLog(ctx, tx, id, actor, at, body); err != nil {
		return false, err
	}

	nowNano := at.UTC().UnixNano()
	next := at.UTC().Add(DefaultLease).UnixNano()
	held := status == string(InProgress) &&
		leaseActor.Valid && leaseActor.String == actor &&
		leaseUntil.Valid && leaseUntil.Int64 > nowNano
	if held && leaseUntil.Int64 < next {
		if _, err := tx.ExecContext(ctx, `
			UPDATE issue
			SET lease_until = ?
			WHERE id = ? AND status = ? AND lease_actor = ? AND lease_until IS NOT NULL AND lease_until > ? AND lease_until < ?`,
			next, id, string(InProgress), actor, nowNano, next); err != nil {
			return false, fmt.Errorf("add log entry: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("add log entry: %w", err)
	}
	return (status == string(Ready) || status == string(InProgress)) && !held, nil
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

func loadIssue(ctx context.Context, db *sql.DB, id int64) (Issue, error) {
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
