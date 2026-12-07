package cli

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jorgerodrigues/orke/internal/store"
)

const usage = `usage: orke [-db path] issue create -title T (-description TEXT | -description-file PATH)
       orke [-db path] issue list [-long]
       orke [-db path] issue show ID
       orke [-db path] issue update [-title T] [-description TEXT | -description-file PATH] ID
       orke [-db path] issue delete ID
       orke [-db path] issue attach -project PROJECT ID
       orke [-db path] project create -name NAME [-lead LEAD] [-repo URL]
       orke [-db path] project list
       orke [-db path] project show ID
       orke [-db path] project update [-name NAME] [-lead LEAD] [-repo URL] ID
       orke [-db path] project delete ID
       orke [-db path] claim -actor NAME [-lease DURATION] ISSUE
       orke [-db path] renew -actor NAME [-lease DURATION] ISSUE
       orke [-db path] release -actor NAME ISSUE
       orke [-db path] log -actor NAME (-body TEXT | -body-file PATH) ISSUE
       orke [-db path] status -actor NAME -status STATUS [-note TEXT] ISSUE
       orke guide
       orke skill install [--agent NAME] [--json]
       orke skill check [--agent NAME] [--json]

Run orke guide for how an agent uses orke.
`

type command func(ctx context.Context, db *sql.DB) (string, error)

type dbFlag struct {
	value string
	set   bool
}

func (f *dbFlag) String() string { return f.value }

func (f *dbFlag) Set(s string) error {
	if f.set && s != f.value {
		return fmt.Errorf("conflicts with -db %q", f.value)
	}
	f.set = true
	f.value = s
	return nil
}

func mergeDB(root, sub dbFlag) (dbFlag, error) {
	if root.set && sub.set && root.value != sub.value {
		return dbFlag{}, fmt.Errorf("-db %q and -db %q differ", root.value, sub.value)
	}
	if root.set {
		return root, nil
	}
	return sub, nil
}

func resolveDBPath(f dbFlag, env, fallback string, fallbackErr error) (string, error) {
	if f.set && f.value != "" {
		return f.value, nil
	}
	if env != "" {
		return env, nil
	}
	if fallbackErr != nil {
		return "", fallbackErr
	}
	return fallback, nil
}

func dbHelpText(env, fallback string, fallbackErr error) string {
	shown := fallback
	if env != "" {
		shown = env
	}
	if env == "" && fallbackErr != nil {
		return "the SQLite file at `path`"
	}
	return "the SQLite file at `path` (default " + shown + ")"
}

func newFlagSet(name string, stderr io.Writer, db *dbFlag, dbHelp string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Var(db, "db", dbHelp)
	fs.Usage = func() {
		fmt.Fprint(stderr, usage)
		fs.PrintDefaults()
	}
	return fs
}

func Run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	defaultPath, defaultErr := store.DefaultPath()
	envDB := os.Getenv("ORKE_DB")
	dbHelp := dbHelpText(envDB, defaultPath, defaultErr)
	var root dbFlag
	fs := newFlagSet("orke", stderr, &root, dbHelp)

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	rest := fs.Args()
	if len(rest) >= 1 && rest[0] == "guide" {
		var sub dbFlag
		gfs := newFlagSet("orke guide", stderr, &sub, dbHelp)
		if code, ok := parseArgs(gfs, rest[1:], 0); !ok {
			return code
		}
		if _, err := mergeDB(root, sub); err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
		fmt.Fprint(stdout, guideText)
		return 0
	}
	if len(rest) >= 2 && rest[0] == "skill" {
		return runSkill(rest[1], rest[2:], stdout, stderr, &root, dbHelp)
	}
	var (
		cmd  command
		sub  dbFlag
		code int
		ok   bool
	)
	switch {
	case len(rest) >= 2 && rest[0] == "issue":
		cmd, code, ok = parseIssue(rest[1], rest[2:], stdin, stderr, &sub, dbHelp)
	case len(rest) >= 2 && rest[0] == "project":
		cmd, code, ok = parseProject(rest[1], rest[2:], stderr, &sub, dbHelp)
	case len(rest) >= 1 && (rest[0] == "claim" || rest[0] == "renew" || rest[0] == "release" || rest[0] == "log"):
		cmd, code, ok = parseActorCommand(rest[0], rest[1:], stdin, stderr, &sub, dbHelp)
	case len(rest) >= 1 && rest[0] == "status":
		cmd, code, ok = parseStatusCommand(rest[1:], stderr, &sub, dbHelp)
	default:
		if len(rest) > 0 {
			fmt.Fprintf(stderr, "unknown command %q\n", rest[0])
		}
		fs.Usage()
		return 2
	}
	if !ok {
		return code
	}

	chosen, err := mergeDB(root, sub)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	path, err := resolveDBPath(chosen, envDB, defaultPath, defaultErr)
	if err != nil {
		fmt.Fprintf(stderr, "database path: %v\n", err)
		return 1
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		fmt.Fprintf(stderr, "database path: %v\n", err)
		return 1
	}

	db, err := store.Open(abs)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	out, err := cmd(context.Background(), db)
	if closeErr := db.Close(); err == nil && closeErr != nil {
		err = fmt.Errorf("close database: %w", closeErr)
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		if errors.Is(err, store.ErrRequired) || errors.Is(err, store.ErrTitle) || errors.Is(err, store.ErrName) || errors.Is(err, store.ErrStatus) || errors.Is(err, store.ErrLease) {
			return 2
		}
		return 1
	}
	fmt.Fprint(stdout, out)
	return 0
}

func readMarkdown(inlineName, fileName string, inlineSet bool, inline, file string, fileSet bool, stdin io.Reader) (string, bool, error) {
	if inlineSet && fileSet {
		return "", false, fmt.Errorf("both %s and %s", inlineName, fileName)
	}
	if fileSet {
		b, err := os.ReadFile(file)
		if err != nil {
			return "", false, err
		}
		return string(b), true, nil
	}
	if inlineSet && inline == "-" {
		if stdin == nil {
			return "", false, errors.New("nil stdin")
		}
		b, err := io.ReadAll(stdin)
		if err != nil {
			return "", false, err
		}
		return string(b), true, nil
	}
	if inlineSet {
		return inline, true, nil
	}
	return "", false, nil
}

func parseIssue(name string, args []string, stdin io.Reader, stderr io.Writer, db *dbFlag, dbHelp string) (command, int, bool) {
	fs := newFlagSet("orke issue "+name, stderr, db, dbHelp)

	switch name {
	case "create":
		title := fs.String("title", "", "one-line title")
		description := fs.String("description", "", "Markdown description, or - to read stdin")
		descriptionFile := fs.String("description-file", "", "read the Markdown description from this file")
		if code, ok := parseArgs(fs, args, 0); !ok {
			return nil, code, false
		}
		var descriptionSet, descriptionFileSet bool
		fs.Visit(func(f *flag.Flag) {
			switch f.Name {
			case "description":
				descriptionSet = true
			case "description-file":
				descriptionFileSet = true
			}
		})
		text, _, err := readMarkdown("-description", "-description-file", descriptionSet, *description, *descriptionFile, descriptionFileSet, stdin)
		if err != nil {
			fmt.Fprintln(stderr, err)
			fs.Usage()
			return nil, 2, false
		}
		return func(ctx context.Context, db *sql.DB) (string, error) {
			issue, err := store.CreateIssue(ctx, db, *title, text)
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("%d\n", issue.ID), nil
		}, 0, true

	case "list":
		long := fs.Bool("long", false, "add lease actor, lease expiry, and log count")
		if code, ok := parseArgs(fs, args, 0); !ok {
			return nil, code, false
		}
		return func(ctx context.Context, db *sql.DB) (string, error) {
			issues, err := store.ListIssues(ctx, db)
			if err != nil {
				return "", err
			}
			var counts map[int64]int
			if *long {
				counts, err = store.CountLogs(ctx, db)
				if err != nil {
					return "", err
				}
			}
			return formatIssueList(issues, counts, *long), nil
		}, 0, true

	case "show":
		id, code, ok := parseID(fs, args, "issue")
		if !ok {
			return nil, code, false
		}
		return func(ctx context.Context, db *sql.DB) (string, error) {
			issue, err := store.GetIssue(ctx, db, id)
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("id: %d\nstatus: %s\ntitle: %s\n%s%sdescription:\n%s\nlog:\n%s\n",
				issue.ID, issue.Status, issue.Title, formatProject(issue.ProjectID), formatLease(issue.Lease), issue.Description, formatLog(issue.Log)), nil
		}, 0, true

	case "update":
		title := fs.String("title", "", "one-line title")
		description := fs.String("description", "", "Markdown description, or - to read stdin")
		descriptionFile := fs.String("description-file", "", "read the Markdown description from this file")
		id, code, ok := parseID(fs, args, "issue")
		if !ok {
			return nil, code, false
		}
		var titleValue *string
		var descriptionSet, descriptionFileSet bool
		fs.Visit(func(f *flag.Flag) {
			switch f.Name {
			case "title":
				titleValue = title
			case "description":
				descriptionSet = true
			case "description-file":
				descriptionFileSet = true
			}
		})
		text, set, err := readMarkdown("-description", "-description-file", descriptionSet, *description, *descriptionFile, descriptionFileSet, stdin)
		if err != nil {
			fmt.Fprintln(stderr, err)
			fs.Usage()
			return nil, 2, false
		}
		var descriptionValue *string
		if set {
			descriptionValue = &text
		}
		if titleValue == nil && descriptionValue == nil {
			fmt.Fprintln(stderr, "missing title or description")
			fs.Usage()
			return nil, 2, false
		}
		return func(ctx context.Context, db *sql.DB) (string, error) {
			_, err := store.UpdateIssue(ctx, db, id, titleValue, descriptionValue)
			return "", err
		}, 0, true

	case "delete":
		id, code, ok := parseID(fs, args, "issue")
		if !ok {
			return nil, code, false
		}
		return func(ctx context.Context, db *sql.DB) (string, error) {
			return "", store.DeleteIssue(ctx, db, id)
		}, 0, true

	case "attach":
		project := fs.Int64("project", 0, "project id")
		id, code, ok := parseID(fs, args, "issue")
		if !ok {
			return nil, code, false
		}
		if *project == 0 {
			fmt.Fprintln(stderr, "missing project id")
			fs.Usage()
			return nil, 2, false
		}
		projectID := *project
		return func(ctx context.Context, db *sql.DB) (string, error) {
			if err := store.AttachIssue(ctx, db, id, projectID); err != nil {
				return "", err
			}
			return "", nil
		}, 0, true
	}

	fmt.Fprintf(stderr, "unknown command %q\n", "issue "+name)
	fs.Usage()
	return nil, 2, false
}

func parseProject(name string, args []string, stderr io.Writer, db *dbFlag, dbHelp string) (command, int, bool) {
	fs := newFlagSet("orke project "+name, stderr, db, dbHelp)
	switch name {
	case "create":
		nameFlag := fs.String("name", "", "project name")
		lead := fs.String("lead", "", "optional lead")
		repo := fs.String("repo", "", "optional repository URL")
		if code, ok := parseArgs(fs, args, 0); !ok {
			return nil, code, false
		}
		return func(ctx context.Context, db *sql.DB) (string, error) {
			project, err := store.CreateProject(ctx, db, *nameFlag, *lead, *repo)
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("%d\n", project.ID), nil
		}, 0, true

	case "list":
		if code, ok := parseArgs(fs, args, 0); !ok {
			return nil, code, false
		}
		return func(ctx context.Context, db *sql.DB) (string, error) {
			projects, err := store.ListProjects(ctx, db)
			if err != nil {
				return "", err
			}
			return formatProjectList(projects), nil
		}, 0, true

	case "show":
		id, code, ok := parseID(fs, args, "project")
		if !ok {
			return nil, code, false
		}
		return func(ctx context.Context, db *sql.DB) (string, error) {
			project, err := store.GetProject(ctx, db, id)
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("name: %s\nlead: %s\nrepo: %s\n", project.Name, project.Lead, project.RepoURL), nil
		}, 0, true

	case "update":
		nameFlag := fs.String("name", "", "project name")
		lead := fs.String("lead", "", "lead, blank to clear")
		repo := fs.String("repo", "", "repository URL, blank to clear")
		id, code, ok := parseID(fs, args, "project")
		if !ok {
			return nil, code, false
		}
		var nameValue, leadValue, repoValue *string
		fs.Visit(func(f *flag.Flag) {
			switch f.Name {
			case "name":
				nameValue = nameFlag
			case "lead":
				leadValue = lead
			case "repo":
				repoValue = repo
			}
		})
		if nameValue == nil && leadValue == nil && repoValue == nil {
			fmt.Fprintln(stderr, "missing name, lead, or repo")
			fs.Usage()
			return nil, 2, false
		}
		return func(ctx context.Context, db *sql.DB) (string, error) {
			_, err := store.UpdateProject(ctx, db, id, nameValue, leadValue, repoValue)
			return "", err
		}, 0, true

	case "delete":
		id, code, ok := parseID(fs, args, "project")
		if !ok {
			return nil, code, false
		}
		return func(ctx context.Context, db *sql.DB) (string, error) {
			return "", store.DeleteProject(ctx, db, id)
		}, 0, true
	}
	fmt.Fprintf(stderr, "unknown command %q\n", "project "+name)
	fs.Usage()
	return nil, 2, false
}

func parseActorCommand(name string, args []string, stdin io.Reader, stderr io.Writer, db *dbFlag, dbHelp string) (command, int, bool) {
	fs := newFlagSet("orke "+name, stderr, db, dbHelp)
	actor := fs.String("actor", "", "display name")
	var body, bodyFile *string
	var lease *time.Duration
	if name == "log" {
		body = fs.String("body", "", "Markdown body, or - to read stdin")
		bodyFile = fs.String("body-file", "", "read the Markdown body from this file")
	}
	if name == "claim" || name == "renew" {
		lease = fs.Duration("lease", store.DefaultLease, "Go duration from 1m to 12h")
	}
	if code, ok := parseArgs(fs, args, 1); !ok {
		return nil, code, false
	}
	ref := fs.Arg(0)
	switch name {
	case "claim":
		length := *lease
		return func(ctx context.Context, db *sql.DB) (string, error) {
			issue, err := store.Claim(ctx, db, ref, *actor, time.Now(), length)
			if err != nil {
				return "", err
			}
			return leaseLine("claimed", issue, length), nil
		}, 0, true
	case "renew":
		length := *lease
		return func(ctx context.Context, db *sql.DB) (string, error) {
			issue, err := store.Renew(ctx, db, ref, *actor, time.Now(), length)
			if err != nil {
				return "", err
			}
			return leaseLine("renewed", issue, length), nil
		}, 0, true
	case "release":
		return func(ctx context.Context, db *sql.DB) (string, error) {
			if _, err := store.Release(ctx, db, ref, *actor, time.Now()); err != nil {
				return "", err
			}
			return "", nil
		}, 0, true
	case "log":
		var bodySet, bodyFileSet bool
		fs.Visit(func(f *flag.Flag) {
			switch f.Name {
			case "body":
				bodySet = true
			case "body-file":
				bodyFileSet = true
			}
		})
		text, _, err := readMarkdown("-body", "-body-file", bodySet, *body, *bodyFile, bodyFileSet, stdin)
		if err != nil {
			fmt.Fprintln(stderr, err)
			fs.Usage()
			return nil, 2, false
		}
		who := strings.TrimSpace(*actor)
		return func(ctx context.Context, db *sql.DB) (string, error) {
			warn, err := store.AppendLog(ctx, db, ref, who, text, time.Now())
			if err != nil {
				return "", err
			}
			if warn {
				fmt.Fprintf(stderr, "warning: %s does not hold the lease\n", who)
			}
			return "", nil
		}, 0, true
	}
	fmt.Fprintf(stderr, "unknown command %q\n", name)
	fs.Usage()
	return nil, 2, false
}

func parseStatusCommand(args []string, stderr io.Writer, db *dbFlag, dbHelp string) (command, int, bool) {
	fs := newFlagSet("orke status", stderr, db, dbHelp)
	actor := fs.String("actor", "", "display name")
	status := fs.String("status", "", "Backlog, Ready, In Progress, Waiting, Done, or Canceled")
	note := fs.String("note", "", "optional note when canceling or waiting")
	if code, ok := parseArgs(fs, args, 1); !ok {
		return nil, code, false
	}
	ref := fs.Arg(0)
	return func(ctx context.Context, db *sql.DB) (string, error) {
		if _, err := store.SetStatus(ctx, db, ref, *actor, *status, *note, time.Now()); err != nil {
			return "", err
		}
		return "", nil
	}, 0, true
}

func formatIssueList(issues []store.Issue, counts map[int64]int, long bool) string {
	var b strings.Builder
	for _, issue := range issues {
		fmt.Fprintf(&b, "%d\t%s\t%s", issue.ID, issue.Status, issue.Title)
		if long {
			actor, until := "", ""
			if issue.Lease != nil {
				actor = issue.Lease.Actor
				until = issue.Lease.Until.UTC().Format(time.RFC3339Nano)
			}
			fmt.Fprintf(&b, "\t%s\t%s\t%d", actor, until, counts[issue.ID])
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func formatProjectList(projects []store.Project) string {
	var b strings.Builder
	for _, project := range projects {
		fmt.Fprintf(&b, "%d\t%s\n", project.ID, project.Name)
	}
	return b.String()
}

func leaseLine(verb string, issue store.Issue, lease time.Duration) string {
	return fmt.Sprintf("%s issue %d as %s until %s (%s)\n",
		verb, issue.ID, issue.Lease.Actor,
		issue.Lease.Until.UTC().Format(time.RFC3339Nano),
		leaseLength(lease))
}

func leaseLength(d time.Duration) string {
	switch {
	case d%time.Hour == 0:
		return strconv.FormatInt(int64(d/time.Hour), 10) + "h"
	case d%time.Minute == 0:
		return strconv.FormatInt(int64(d/time.Minute), 10) + "m"
	default:
		return d.String()
	}
}

func formatLease(lease *store.Lease) string {
	if lease == nil {
		return ""
	}
	return fmt.Sprintf("lease: %s %s\n", lease.Actor, lease.Until.UTC().Format(time.RFC3339Nano))
}

func formatProject(id *int64) string {
	if id == nil {
		return ""
	}
	return fmt.Sprintf("project: %d\n", *id)
}

func formatLog(entries []store.LogEntry) string {
	var b strings.Builder
	for i, entry := range entries {
		if i > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "%s\t%s\n%s\n", entry.At.UTC().Format(time.RFC3339Nano), entry.Actor, entry.Body)
	}
	return b.String()
}

func parseArgs(fs *flag.FlagSet, args []string, n int) (code int, ok bool) {
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0, false
		}
		return 2, false
	}
	switch {
	case fs.NArg() > n:
		fmt.Fprintf(fs.Output(), "unexpected argument %q\n", fs.Arg(n))
	case fs.NArg() < n:
		fmt.Fprintln(fs.Output(), "missing issue id")
	default:
		return 0, true
	}
	fs.Usage()
	return 2, false
}

func parseID(fs *flag.FlagSet, args []string, noun string) (id int64, code int, ok bool) {
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0, 0, false
		}
		return 0, 2, false
	}
	switch {
	case fs.NArg() > 1:
		fmt.Fprintf(fs.Output(), "unexpected argument %q\n", fs.Arg(1))
	case fs.NArg() < 1:
		fmt.Fprintf(fs.Output(), "missing %s id\n", noun)
	default:
		id, err := strconv.ParseInt(fs.Arg(0), 10, 64)
		if err == nil {
			return id, 0, true
		}
		fmt.Fprintf(fs.Output(), "%s id %q is not an integer\n", noun, fs.Arg(0))
	}
	fs.Usage()
	return 0, 2, false
}
