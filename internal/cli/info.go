package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"

	"github.com/jorgerodrigues/orke/internal/store"
)

type dbInfo struct {
	Path          string `json:"path"`
	Source        string `json:"source"`
	Exists        bool   `json:"exists"`
	Readable      bool   `json:"readable"`
	Writable      bool   `json:"writable"`
	SchemaVersion *int   `json:"schema_version,omitempty"`
}

func versionLine() string {
	version := buildVersion()
	rev, dirty := buildVCS()
	showDirty := dirty && !strings.Contains(version, "+dirty")
	if rev != "" && !strings.Contains(version, rev[:min(len(rev), 12)]) {
		short := rev
		if len(short) > 12 {
			short = short[:12]
		}
		if showDirty {
			return fmt.Sprintf("orke %s (%s, modified)\n", version, short)
		}
		return fmt.Sprintf("orke %s (%s)\n", version, short)
	}
	if showDirty {
		return fmt.Sprintf("orke %s (modified)\n", version)
	}
	return fmt.Sprintf("orke %s\n", version)
}

func buildVCS() (revision string, modified bool) {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "", false
	}
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			revision = s.Value
		case "vcs.modified":
			modified = s.Value == "true"
		}
	}
	return revision, modified
}

func runDBInfo(args []string, stdout, stderr io.Writer, root *dbFlag, envDB, defaultPath string, defaultErr error, dbHelp string) int {
	var sub dbFlag
	fs := newFlagSet("orke db", stderr, &sub, dbHelp)
	asJSON := fs.Bool("json", false, "print JSON")
	if code, ok := parseArgs(fs, args, 0); !ok {
		return code
	}
	chosen, err := mergeDB(*root, sub)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	path, source, err := resolveDBPathWithSource(chosen, envDB, defaultPath, defaultErr)
	if err != nil {
		fmt.Fprintf(stderr, "database path: %v\n", err)
		return 1
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		fmt.Fprintf(stderr, "database path: %v\n", err)
		return 1
	}

	info := inspectDB(abs, source)
	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(info); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		return 0
	}

	var b strings.Builder
	fmt.Fprintf(&b, "path: %s\n", info.Path)
	fmt.Fprintf(&b, "source: %s\n", info.Source)
	fmt.Fprintf(&b, "exists: %t\n", info.Exists)
	fmt.Fprintf(&b, "readable: %t\n", info.Readable)
	fmt.Fprintf(&b, "writable: %t\n", info.Writable)
	if info.SchemaVersion != nil {
		fmt.Fprintf(&b, "schema_version: %d\n", *info.SchemaVersion)
	}
	fmt.Fprint(stdout, b.String())
	return 0
}

func inspectDB(abs, source string) dbInfo {
	info := dbInfo{
		Path:   abs,
		Source: source,
	}
	st, err := os.Stat(abs)
	if err != nil || st.IsDir() {
		return info
	}
	info.Exists = true

	if f, err := os.Open(abs); err == nil {
		_ = f.Close()
		info.Readable = true
	}
	if f, err := os.OpenFile(abs, os.O_WRONLY, 0); err == nil {
		_ = f.Close()
		info.Writable = true
	}
	if info.Readable {
		if ver, err := store.ReadSchemaVersion(abs); err == nil {
			info.SchemaVersion = &ver
		}
	}
	return info
}

func resolveDBPathWithSource(f dbFlag, env, fallback string, fallbackErr error) (path, source string, err error) {
	if f.set && f.value != "" {
		return f.value, "flag", nil
	}
	if env != "" {
		return env, "env", nil
	}
	if fallbackErr != nil {
		return "", "", fallbackErr
	}
	return fallback, "default", nil
}

func isNotExistErr(err error) bool {
	return errors.Is(err, store.ErrDBNotExist)
}
