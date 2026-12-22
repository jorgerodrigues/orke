package cli

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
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

const usage = `usage: orke [-db path] issue create -title T (-description TEXT | -description-file PATH) [-project ID] [-status STATUS] [-json]
       orke [-db path] issue list [-long] [-project ID] [-status STATUS] [-open] [-json]
       orke [-db path] issue show [-last N] [-json] ID
       orke [-db path] issue update [-title T] [-description TEXT | -description-file PATH] ID
       orke [-db path] issue delete ID
       orke [-db path] issue attach -project PROJECT ID
       orke [-db path] project create -name NAME [-lead LEAD] [-repo URL] [-json]
       orke [-db path] project list [-json]
       orke [-db path] project show [-json] ID
       orke [-db path] project update [-name NAME] [-lead LEAD] [-repo URL] ID
       orke [-db path] project delete ID
       orke [-db path] claim -actor NAME [-lease DURATION] ISSUE
       orke [-db path] renew -actor NAME [-lease DURATION] [-json] ISSUE [ISSUE...]
       orke [-db path] release -actor NAME ISSUE
       orke [-db path] log -actor NAME (-body TEXT | -body-file PATH) ISSUE
       orke [-db path] status -actor NAME -status STATUS [-note TEXT] ISSUE
       orke [-db path] db [-json]
       orke guide
       orke version
       orke skill install [-agent NAME] [-json]
       orke skill check [-agent NAME] [-json]

Run orke guide for how an agent uses orke.
`

var errAlreadyReported = errors.New("already reported")

type command struct {
	readOnly bool
	run      func(ctx context.Context, db *sql.DB) (string, error)
}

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
	path, _, err := resolveDBPathWithSource(f, env, fallback, fallbackErr)
	return path, err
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
	showVersion := fs.Bool("version", false, "print the orke version")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	rest := fs.Args()
	if *showVersion {
		if len(rest) > 0 {
			fmt.Fprintf(stderr, "unexpected argument %q\n", rest[0])
			fs.Usage()
			return 2
		}
		fmt.Fprint(stdout, versionLine())
		return 0
	}
	if len(rest) >= 1 && rest[0] == "version" {
		var sub dbFlag
		vfs := newFlagSet("orke version", stderr, &sub, dbHelp)
		if code, ok := parseArgs(vfs, rest[1:], 0); !ok {
			return code
		}
		if _, err := mergeDB(root, sub); err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
		fmt.Fprint(stdout, versionLine())
		return 0
	}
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
	if len(rest) >= 1 && rest[0] == "db" {
		return runDBInfo(rest[1:], stdout, stderr, &root, envDB, defaultPath, defaultErr, dbHelp)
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
		switch rest[1] {
		case "claim", "renew", "release", "log":
			cmd, code, ok = parseActorCommand(rest[1], rest[2:], stdin, stderr, &sub, dbHelp)
		case "status":
			cmd, code, ok = parseStatusCommand(rest[2:], stderr, &sub, dbHelp)
		default:
			cmd, code, ok = parseIssue(rest[1], rest[2:], stdin, stderr, &sub, dbHelp)
		}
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

	var db *sql.DB
	if cmd.readOnly {
		db, err = store.OpenReadOnly(abs)
		if err != nil && !isNotExistErr(err) {
			fmt.Fprintln(stderr, err)
			return 1
		}
	} else {
		db, err = store.Open(abs)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
	}

	out, err := cmd.run(context.Background(), db)
	if db != nil {
		if closeErr := db.Close(); err == nil && closeErr != nil {
			err = fmt.Errorf("close database: %w", closeErr)
		}
	}
	if out != "" {
		fmt.Fprint(stdout, out)
	}
	if err != nil {
		if !errors.Is(err, errAlreadyReported) {
			fmt.Fprintln(stderr, err)
		}
		if errors.Is(err, store.ErrRequired) || errors.Is(err, store.ErrTitle) || errors.Is(err, store.ErrName) || errors.Is(err, store.ErrStatus) || errors.Is(err, store.ErrLease) {
			return 2
		}
		return 1
	}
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
		project := fs.Int64("project", 0, "optional project id")
		statusFlag := fs.String("status", "", "initial status (default Backlog)")
		asJSON := fs.Bool("json", false, "print JSON")
		if code, ok := parseArgs(fs, args, 0); !ok {
			return command{}, code, false
		}
		var descriptionSet, descriptionFileSet, projectSet, statusSet bool
		fs.Visit(func(f *flag.Flag) {
			switch f.Name {
			case "description":
				descriptionSet = true
			case "description-file":
				descriptionFileSet = true
			case "project":
				projectSet = true
			case "status":
				statusSet = true
			}
		})
		if projectSet && *project <= 0 {
			fmt.Fprintln(stderr, "project id must be positive")
			fs.Usage()
			return command{}, 2, false
		}
		var opts store.CreateIssueOptions
		if projectSet {
			pid := *project
			opts.ProjectID = &pid
		}
		if statusSet {
			parsed, err := store.ParseStatus(*statusFlag)
			if err != nil {
				fmt.Fprintln(stderr, err)
				fs.Usage()
				return command{}, 2, false
			}
			opts.Status = parsed
		}
		text, _, err := readMarkdown("-description", "-description-file", descriptionSet, *description, *descriptionFile, descriptionFileSet, stdin)
		if err != nil {
			fmt.Fprintln(stderr, err)
			fs.Usage()
			return command{}, 2, false
		}
		return command{
			run: func(ctx context.Context, db *sql.DB) (string, error) {
				issue, err := store.CreateIssueWithOptions(ctx, db, *title, text, opts)
				if err != nil {
					return "", err
				}
				if *asJSON {
					return encodeJSON(toIssueShowJSON(issue, 0))
				}
				return fmt.Sprintf("%d\n", issue.ID), nil
			},
		}, 0, true

	case "list":
		long := fs.Bool("long", false, "add lease actor, lease expiry, and log count")
		project := fs.Int64("project", 0, "filter to one project id")
		statusFlag := fs.String("status", "", "filter to one status")
		openOnly := fs.Bool("open", false, "exclude Done and Canceled issues")
		asJSON := fs.Bool("json", false, "print one JSON array")
		if code, ok := parseArgs(fs, args, 0); !ok {
			return command{}, code, false
		}
		var projectSet, statusSet bool
		fs.Visit(func(f *flag.Flag) {
			switch f.Name {
			case "project":
				projectSet = true
			case "status":
				statusSet = true
			}
		})
		if projectSet && *project <= 0 {
			fmt.Fprintln(stderr, "project id must be positive")
			fs.Usage()
			return command{}, 2, false
		}
		if statusSet && *openOnly {
			fmt.Fprintln(stderr, "cannot combine -status and -open")
			fs.Usage()
			return command{}, 2, false
		}
		var filter store.ListFilter
		if projectSet {
			pid := *project
			filter.ProjectID = &pid
		}
		if statusSet {
			parsed, err := store.ParseStatus(*statusFlag)
			if err != nil {
				fmt.Fprintln(stderr, err)
				fs.Usage()
				return command{}, 2, false
			}
			filter.Status = &parsed
		}
		filter.OpenOnly = *openOnly

		return command{
			readOnly: true,
			run: func(ctx context.Context, db *sql.DB) (string, error) {
				if db == nil {
					if *asJSON {
						return "[]\n", nil
					}
					return "", nil
				}
				summaries, err := store.ListIssueSummaries(ctx, db, filter)
				if err != nil {
					return "", err
				}
				if *asJSON {
					return encodeJSON(toIssueSummariesJSON(summaries))
				}
				return formatIssueSummaries(summaries, *long), nil
			},
		}, 0, true

	case "show":
		last := fs.Int("last", -1, "show only the last N log entries")
		asJSON := fs.Bool("json", false, "print JSON")
		id, code, ok := parseID(fs, args, "issue")
		if !ok {
			return command{}, code, false
		}
		var lastSet bool
		fs.Visit(func(f *flag.Flag) {
			if f.Name == "last" {
				lastSet = true
			}
		})
		if lastSet && *last < 0 {
			fmt.Fprintln(stderr, "-last must be 0 or greater")
			fs.Usage()
			return command{}, 2, false
		}
		limit := -1
		if lastSet {
			limit = *last
		}
		return command{
			readOnly: true,
			run: func(ctx context.Context, db *sql.DB) (string, error) {
				if db == nil {
					return "", fmt.Errorf("issue %d %w", id, store.ErrNotFound)
				}
				issue, total, err := store.GetIssueLast(ctx, db, id, limit)
				if err != nil {
					return "", err
				}
				if *asJSON {
					return encodeJSON(toIssueShowJSON(issue, total))
				}
				logHeader := "log:\n"
				if limit >= 0 && total > len(issue.Log) {
					logHeader = fmt.Sprintf("log (last %d of %d):\n", len(issue.Log), total)
				}
				return fmt.Sprintf("id: %d\nstatus: %s\ntitle: %s\n%s%sdescription:\n%s\n%s%s\n",
					issue.ID, issue.Status, issue.Title, formatProject(issue.ProjectID), formatLease(issue.Lease), issue.Description, logHeader, formatLog(issue.Log)), nil
			},
		}, 0, true

	case "update":
		title := fs.String("title", "", "one-line title")
		description := fs.String("description", "", "Markdown description, or - to read stdin")
		descriptionFile := fs.String("description-file", "", "read the Markdown description from this file")
		id, code, ok := parseID(fs, args, "issue")
		if !ok {
			return command{}, code, false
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
			return command{}, 2, false
		}
		var descriptionValue *string
		if set {
			descriptionValue = &text
		}
		if titleValue == nil && descriptionValue == nil {
			fmt.Fprintln(stderr, "missing title or description")
			fs.Usage()
			return command{}, 2, false
		}
		return command{
			run: func(ctx context.Context, db *sql.DB) (string, error) {
				_, err := store.UpdateIssue(ctx, db, id, titleValue, descriptionValue)
				return "", err
			},
		}, 0, true

	case "delete":
		id, code, ok := parseID(fs, args, "issue")
		if !ok {
			return command{}, code, false
		}
		return command{
			run: func(ctx context.Context, db *sql.DB) (string, error) {
				return "", store.DeleteIssue(ctx, db, id)
			},
		}, 0, true

	case "attach":
		project := fs.Int64("project", 0, "project id")
		id, code, ok := parseID(fs, args, "issue")
		if !ok {
			return command{}, code, false
		}
		if *project == 0 {
			fmt.Fprintln(stderr, "missing project id")
			fs.Usage()
			return command{}, 2, false
		}
		projectID := *project
		return command{
			run: func(ctx context.Context, db *sql.DB) (string, error) {
				if err := store.AttachIssue(ctx, db, id, projectID); err != nil {
					return "", err
				}
				return "", nil
			},
		}, 0, true
	}

	fmt.Fprintf(stderr, "unknown command %q\n", "issue "+name)
	fs.Usage()
	return command{}, 2, false
}

func parseProject(name string, args []string, stderr io.Writer, db *dbFlag, dbHelp string) (command, int, bool) {
	fs := newFlagSet("orke project "+name, stderr, db, dbHelp)
	switch name {
	case "create":
		nameFlag := fs.String("name", "", "project name")
		lead := fs.String("lead", "", "optional lead")
		repo := fs.String("repo", "", "optional repository URL")
		asJSON := fs.Bool("json", false, "print JSON")
		if code, ok := parseArgs(fs, args, 0); !ok {
			return command{}, code, false
		}
		return command{
			run: func(ctx context.Context, db *sql.DB) (string, error) {
				project, err := store.CreateProject(ctx, db, *nameFlag, *lead, *repo)
				if err != nil {
					return "", err
				}
				if *asJSON {
					return encodeJSON(projectJSON{
						ID:      project.ID,
						Name:    project.Name,
						Lead:    project.Lead,
						RepoURL: project.RepoURL,
					})
				}
				return fmt.Sprintf("%d\n", project.ID), nil
			},
		}, 0, true

	case "list":
		asJSON := fs.Bool("json", false, "print one JSON array")
		if code, ok := parseArgs(fs, args, 0); !ok {
			return command{}, code, false
		}
		return command{
			readOnly: true,
			run: func(ctx context.Context, db *sql.DB) (string, error) {
				if db == nil {
					if *asJSON {
						return "[]\n", nil
					}
					return "", nil
				}
				projects, err := store.ListProjects(ctx, db)
				if err != nil {
					return "", err
				}
				if *asJSON {
					out := make([]projectJSON, 0, len(projects))
					for _, p := range projects {
						out = append(out, projectJSON{
							ID:      p.ID,
							Name:    p.Name,
							Lead:    p.Lead,
							RepoURL: p.RepoURL,
						})
					}
					return encodeJSON(out)
				}
				return formatProjectList(projects), nil
			},
		}, 0, true

	case "show":
		asJSON := fs.Bool("json", false, "print JSON")
		id, code, ok := parseID(fs, args, "project")
		if !ok {
			return command{}, code, false
		}
		return command{
			readOnly: true,
			run: func(ctx context.Context, db *sql.DB) (string, error) {
				if db == nil {
					return "", fmt.Errorf("project %d %w", id, store.ErrNotFound)
				}
				summary, err := store.GetProjectSummary(ctx, db, id)
				if err != nil {
					return "", err
				}
				if *asJSON {
					return encodeJSON(toProjectShowJSON(summary))
				}
				return formatProjectSummary(summary), nil
			},
		}, 0, true

	case "update":
		nameFlag := fs.String("name", "", "project name")
		lead := fs.String("lead", "", "lead, blank to clear")
		repo := fs.String("repo", "", "repository URL, blank to clear")
		id, code, ok := parseID(fs, args, "project")
		if !ok {
			return command{}, code, false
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
			return command{}, 2, false
		}
		return command{
			run: func(ctx context.Context, db *sql.DB) (string, error) {
				_, err := store.UpdateProject(ctx, db, id, nameValue, leadValue, repoValue)
				return "", err
			},
		}, 0, true

	case "delete":
		id, code, ok := parseID(fs, args, "project")
		if !ok {
			return command{}, code, false
		}
		return command{
			run: func(ctx context.Context, db *sql.DB) (string, error) {
				return "", store.DeleteProject(ctx, db, id)
			},
		}, 0, true
	}
	fmt.Fprintf(stderr, "unknown command %q\n", "project "+name)
	fs.Usage()
	return command{}, 2, false
}

func parseActorCommand(name string, args []string, stdin io.Reader, stderr io.Writer, db *dbFlag, dbHelp string) (command, int, bool) {
	fs := newFlagSet("orke "+name, stderr, db, dbHelp)
	actor := fs.String("actor", "", "display name")
	var body, bodyFile *string
	var lease *time.Duration
	var asJSON *bool
	if name == "log" {
		body = fs.String("body", "", "Markdown body, or - to read stdin")
		bodyFile = fs.String("body-file", "", "read the Markdown body from this file")
	}
	if name == "claim" || name == "renew" {
		lease = fs.Duration("lease", store.DefaultLease, "Go duration from 1m to 12h")
	}
	if name == "renew" {
		asJSON = fs.Bool("json", false, "print one JSON array")
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return command{}, 0, false
			}
			return command{}, 2, false
		}
		if fs.NArg() < 1 {
			fmt.Fprintln(fs.Output(), "missing issue id")
			fs.Usage()
			return command{}, 2, false
		}
		refs := append([]string(nil), fs.Args()...)
		length := *lease
		wantJSON := *asJSON
		who := *actor
		return command{
			run: func(ctx context.Context, db *sql.DB) (string, error) {
				return runRenew(ctx, db, refs, who, length, wantJSON, stderr)
			},
		}, 0, true
	}
	if code, ok := parseArgs(fs, args, 1); !ok {
		return command{}, code, false
	}
	ref := fs.Arg(0)
	switch name {
	case "claim":
		length := *lease
		return command{
			run: func(ctx context.Context, db *sql.DB) (string, error) {
				issue, err := store.Claim(ctx, db, ref, *actor, time.Now(), length)
				if err != nil {
					return "", err
				}
				return leaseLine("claimed", issue, length), nil
			},
		}, 0, true
	case "release":
		return command{
			run: func(ctx context.Context, db *sql.DB) (string, error) {
				if _, err := store.Release(ctx, db, ref, *actor, time.Now()); err != nil {
					return "", err
				}
				return "", nil
			},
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
			return command{}, 2, false
		}
		who := strings.TrimSpace(*actor)
		return command{
			run: func(ctx context.Context, db *sql.DB) (string, error) {
				res, err := store.AppendLog(ctx, db, ref, who, text, time.Now())
				if err != nil {
					return "", err
				}
				if res.WarnNotHolder {
					fmt.Fprintf(stderr, "warning: %s does not hold the lease\n", who)
				}
				return formatLogConfirmation(res), nil
			},
		}, 0, true
	}
	fmt.Fprintf(stderr, "unknown command %q\n", name)
	fs.Usage()
	return command{}, 2, false
}

func runRenew(ctx context.Context, db *sql.DB, refs []string, actor string, length time.Duration, asJSON bool, stderr io.Writer) (string, error) {
	if len(refs) == 1 && !asJSON {
		issue, err := store.Renew(ctx, db, refs[0], actor, time.Now(), length)
		if err != nil {
			return "", err
		}
		return leaseLine("renewed", issue, length), nil
	}

	var out strings.Builder
	results := make([]renewResultJSON, 0, len(refs))
	anyFailed := false
	trimmedActor := strings.TrimSpace(actor)

	for _, ref := range refs {
		now := time.Now()
		issue, err := store.Renew(ctx, db, ref, actor, now, length)
		if err != nil {
			if errors.Is(err, store.ErrRequired) || errors.Is(err, store.ErrName) || errors.Is(err, store.ErrLease) {
				return "", err
			}
			anyFailed = true
			if asJSON {
				results = append(results, renewResultJSON{
					Ref:   ref,
					Actor: trimmedActor,
					OK:    false,
					Error: err.Error(),
				})
			} else {
				fmt.Fprintln(stderr, err)
			}
			continue
		}
		if asJSON {
			results = append(results, renewResultJSON{
				Ref:       ref,
				ID:        issue.ID,
				Actor:     issue.Lease.Actor,
				OK:        true,
				Until:     issue.Lease.Until.UTC().Format(time.RFC3339Nano),
				Remaining: leaseLength(length),
			})
		} else {
			out.WriteString(leaseLine("renewed", issue, length))
		}
	}

	if asJSON {
		encoded, err := encodeJSON(results)
		if err != nil {
			return "", err
		}
		if anyFailed {
			return encoded, errAlreadyReported
		}
		return encoded, nil
	}
	if anyFailed {
		return out.String(), errAlreadyReported
	}
	return out.String(), nil
}

func formatLogConfirmation(res store.LogResult) string {
	switch {
	case res.LeaseExtended && res.LeaseUntil != nil:
		return fmt.Sprintf("logged on issue %d by %s; lease extended until %s (%s)\n",
			res.IssueID, res.Actor, res.LeaseUntil.UTC().Format(time.RFC3339Nano), leaseLength(store.DefaultLease))
	case res.LeaseUntil != nil:
		return fmt.Sprintf("logged on issue %d by %s; lease unchanged until %s\n",
			res.IssueID, res.Actor, res.LeaseUntil.UTC().Format(time.RFC3339Nano))
	case res.WarnNotHolder:
		return fmt.Sprintf("logged on issue %d by %s; lease unchanged\n", res.IssueID, res.Actor)
	default:
		return fmt.Sprintf("logged on issue %d by %s\n", res.IssueID, res.Actor)
	}
}

func parseStatusCommand(args []string, stderr io.Writer, db *dbFlag, dbHelp string) (command, int, bool) {
	fs := newFlagSet("orke status", stderr, db, dbHelp)
	actor := fs.String("actor", "", "display name")
	status := fs.String("status", "", "Backlog, Ready, In Progress, Waiting, Done, or Canceled")
	note := fs.String("note", "", "optional note when canceling or waiting")
	if code, ok := parseArgs(fs, args, 1); !ok {
		return command{}, code, false
	}
	ref := fs.Arg(0)
	return command{
		run: func(ctx context.Context, db *sql.DB) (string, error) {
			if _, err := store.SetStatus(ctx, db, ref, *actor, *status, *note, time.Now()); err != nil {
				return "", err
			}
			return "", nil
		},
	}, 0, true
}

func formatIssueSummaries(summaries []store.IssueSummary, long bool) string {
	var b strings.Builder
	for _, item := range summaries {
		fmt.Fprintf(&b, "%d\t%s\t%s", item.ID, item.Status, item.Title)
		if long {
			actor, until := "", ""
			if item.Lease != nil {
				actor = item.Lease.Actor
				until = item.Lease.Until.UTC().Format(time.RFC3339Nano)
			}
			fmt.Fprintf(&b, "\t%s\t%s\t%d", actor, until, item.LogCount)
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

var summaryStatusOrder = []store.Status{
	store.InProgress,
	store.Waiting,
	store.Ready,
	store.Backlog,
	store.Done,
	store.Canceled,
}

func formatProjectSummary(summary store.ProjectSummary) string {
	var b strings.Builder
	fmt.Fprintf(&b, "name: %s\nlead: %s\nrepo: %s\n", summary.Project.Name, summary.Project.Lead, summary.Project.RepoURL)
	if len(summary.Issues) == 0 {
		b.WriteString("issues: 0\n")
		return b.String()
	}
	var parts []string
	for _, st := range summaryStatusOrder {
		if n := summary.Counts[st]; n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, st))
		}
	}
	fmt.Fprintf(&b, "issues: %d (%s)\n", len(summary.Issues), strings.Join(parts, ", "))
	for _, item := range summary.Issues {
		actor, until, latest := "", "", ""
		if item.Lease != nil {
			actor = item.Lease.Actor
			until = item.Lease.Until.UTC().Format(time.RFC3339Nano)
		}
		if item.LatestLog != nil {
			latest = formatLogPreview(*item.LatestLog)
		}
		fmt.Fprintf(&b, "%d\t%s\t%s\t%s\t%s\t%s\n", item.ID, item.Status, item.Title, actor, until, latest)
	}
	return b.String()
}

func formatLogPreview(entry store.LogEntry) string {
	first := ""
	for line := range strings.SplitSeq(entry.Body, "\n") {
		trimmed := strings.TrimSpace(strings.ReplaceAll(line, "\t", " "))
		if trimmed != "" {
			first = trimmed
			break
		}
	}
	if first == "" {
		return entry.Actor
	}
	return entry.Actor + ": " + first
}

type leaseJSON struct {
	Actor string `json:"actor"`
	Until string `json:"until"`
}

type logEntryJSON struct {
	Actor string `json:"actor"`
	At    string `json:"at"`
	Body  string `json:"body"`
}

type issueSummaryJSON struct {
	ID        int64         `json:"id"`
	Title     string        `json:"title"`
	Status    store.Status  `json:"status"`
	ProjectID *int64        `json:"project_id,omitempty"`
	Lease     *leaseJSON    `json:"lease,omitempty"`
	LogCount  int           `json:"log_count"`
	LatestLog *logEntryJSON `json:"latest_log,omitempty"`
}

type issueShowJSON struct {
	ID          int64          `json:"id"`
	Title       string         `json:"title"`
	Status      store.Status   `json:"status"`
	ProjectID   *int64         `json:"project_id,omitempty"`
	Lease       *leaseJSON     `json:"lease,omitempty"`
	Description string         `json:"description"`
	LogTotal    int            `json:"log_total"`
	Log         []logEntryJSON `json:"log"`
}

type projectJSON struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Lead    string `json:"lead,omitempty"`
	RepoURL string `json:"repo,omitempty"`
}

type projectShowJSON struct {
	ID      int64                `json:"id"`
	Name    string               `json:"name"`
	Lead    string               `json:"lead,omitempty"`
	RepoURL string               `json:"repo,omitempty"`
	Counts  map[store.Status]int `json:"counts"`
	Issues  []issueSummaryJSON   `json:"issues"`
}

type renewResultJSON struct {
	Ref       string `json:"ref"`
	ID        int64  `json:"id,omitempty"`
	Actor     string `json:"actor"`
	OK        bool   `json:"ok"`
	Until     string `json:"until,omitempty"`
	Remaining string `json:"remaining,omitempty"`
	Error     string `json:"error,omitempty"`
}

func toLeaseJSON(lease *store.Lease) *leaseJSON {
	if lease == nil {
		return nil
	}
	return &leaseJSON{
		Actor: lease.Actor,
		Until: lease.Until.UTC().Format(time.RFC3339Nano),
	}
}

func toLogEntryJSON(entry store.LogEntry) logEntryJSON {
	return logEntryJSON{
		Actor: entry.Actor,
		At:    entry.At.UTC().Format(time.RFC3339Nano),
		Body:  entry.Body,
	}
}

func toIssueSummariesJSON(summaries []store.IssueSummary) []issueSummaryJSON {
	out := make([]issueSummaryJSON, 0, len(summaries))
	for _, item := range summaries {
		entry := issueSummaryJSON{
			ID:        item.ID,
			Title:     item.Title,
			Status:    item.Status,
			ProjectID: item.ProjectID,
			Lease:     toLeaseJSON(item.Lease),
			LogCount:  item.LogCount,
		}
		if item.LatestLog != nil {
			latest := toLogEntryJSON(*item.LatestLog)
			entry.LatestLog = &latest
		}
		out = append(out, entry)
	}
	return out
}

func toIssueShowJSON(issue store.Issue, total int) issueShowJSON {
	entries := make([]logEntryJSON, 0, len(issue.Log))
	for _, e := range issue.Log {
		entries = append(entries, toLogEntryJSON(e))
	}
	return issueShowJSON{
		ID:          issue.ID,
		Title:       issue.Title,
		Status:      issue.Status,
		ProjectID:   issue.ProjectID,
		Lease:       toLeaseJSON(issue.Lease),
		Description: issue.Description,
		LogTotal:    total,
		Log:         entries,
	}
}

func toProjectShowJSON(summary store.ProjectSummary) projectShowJSON {
	counts := summary.Counts
	if counts == nil {
		counts = map[store.Status]int{}
	}
	return projectShowJSON{
		ID:      summary.Project.ID,
		Name:    summary.Project.Name,
		Lead:    summary.Project.Lead,
		RepoURL: summary.Project.RepoURL,
		Counts:  counts,
		Issues:  toIssueSummariesJSON(summary.Issues),
	}
}

func encodeJSON(v any) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return buf.String(), nil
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
