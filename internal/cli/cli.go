// Package cli parses one orke invocation with the standard library and opens the database.
package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"

	"github.com/jorgerodrigues/orke/internal/store"
)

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
		fmt.Fprintf(stderr, "usage: orke [-db path]\n")
		fs.PrintDefaults()
	}

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(stderr, "unexpected argument %q\n", fs.Arg(0))
		fs.Usage()
		return 2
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
	if err := db.Close(); err != nil {
		fmt.Fprintf(stderr, "close database: %v\n", err)
		return 1
	}
	fmt.Fprintln(stdout, abs)
	return 0
}
