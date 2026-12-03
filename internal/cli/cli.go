package cli

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jorgerodrigues/orke/internal/store"
)

const usage = `usage: orke [-db path] issue create -title T -description D
       orke [-db path] issue list
       orke [-db path] issue show ID
`

type command func(ctx context.Context, db *sql.DB) (string, error)

// Run executes one invocation. args are the arguments after the program name.
func Run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("orke", flag.ContinueOnError)
	fs.SetOutput(stderr)

	defaultPath, defaultErr := store.DefaultPath()
	dbHelp := "SQLite file"
	if defaultErr == nil {
		dbHelp = "SQLite file (default " + defaultPath + ")"
	}
	dbFlag := fs.String("db", "", dbHelp)
	fs.Usage = func() {
		fmt.Fprint(stderr, usage)
		fs.PrintDefaults()
	}

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	rest := fs.Args()
	if len(rest) > 0 && rest[0] != "issue" {
		fmt.Fprintf(stderr, "unknown command %q\n", rest[0])
	}
	if len(rest) < 2 || rest[0] != "issue" {
		fs.Usage()
		return 2
	}
	cmd, code, ok := parseIssue(rest[1], rest[2:], stderr)
	if !ok {
		return code
	}

	path := *dbFlag
	if path == "" {
		if defaultErr != nil {
			fmt.Fprintf(stderr, "database path: %v\n", defaultErr)
			return 1
		}
		path = defaultPath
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
		if errors.Is(err, store.ErrRequired) || errors.Is(err, store.ErrTitle) {
			return 2
		}
		return 1
	}
	fmt.Fprint(stdout, out)
	return 0
}

func parseIssue(name string, args []string, stderr io.Writer) (command, int, bool) {
	fs := flag.NewFlagSet("orke issue "+name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprint(stderr, usage)
		fs.PrintDefaults()
	}

	switch name {
	case "create":
		title := fs.String("title", "", "one-line title")
		description := fs.String("description", "", "Markdown description")
		if code, ok := parseArgs(fs, args, 0); !ok {
			return nil, code, false
		}
		return func(ctx context.Context, db *sql.DB) (string, error) {
			issue, err := store.CreateIssue(ctx, db, *title, *description)
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("%d\n", issue.ID), nil
		}, 0, true

	case "list":
		if code, ok := parseArgs(fs, args, 0); !ok {
			return nil, code, false
		}
		return func(ctx context.Context, db *sql.DB) (string, error) {
			issues, err := store.ListIssues(ctx, db)
			if err != nil {
				return "", err
			}
			var b strings.Builder
			for _, issue := range issues {
				fmt.Fprintf(&b, "%d\t%s\t%s\n", issue.ID, issue.Status, issue.Title)
			}
			return b.String(), nil
		}, 0, true

	case "show":
		if code, ok := parseArgs(fs, args, 1); !ok {
			return nil, code, false
		}
		id, err := strconv.ParseInt(fs.Arg(0), 10, 64)
		if err != nil {
			fmt.Fprintf(stderr, "issue id %q is not an integer\n", fs.Arg(0))
			fs.Usage()
			return nil, 2, false
		}
		return func(ctx context.Context, db *sql.DB) (string, error) {
			issue, err := store.GetIssue(ctx, db, id)
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("id: %d\nstatus: %s\ntitle: %s\ndescription:\n%s\nlog:\n%s\n",
				issue.ID, issue.Status, issue.Title, issue.Description, formatLog(issue.Log)), nil
		}, 0, true
	}

	fmt.Fprintf(stderr, "unknown command %q\n", "issue "+name)
	fs.Usage()
	return nil, 2, false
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
