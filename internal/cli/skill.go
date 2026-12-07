package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strconv"
)

const sharedAgent = "agents"

type skillHost struct{ agent, detect, skills string }

func skillHostTable() []skillHost {
	return []skillHost{
		{"claude", ".claude", ".claude/skills"},
		{"cursor", ".cursor", ".cursor/skills"},
		{"codex", ".codex", ".codex/skills"},
		{"copilot", ".copilot", ".copilot/skills"},
	}
}

type skillResult struct {
	Agent  string `json:"agent"`
	Path   string `json:"path"`
	Status string `json:"status"`
}

func runSkill(name string, args []string, stdout, stderr io.Writer, root *dbFlag, dbHelp string) int {
	var sub dbFlag
	fs := newFlagSet("orke skill "+name, stderr, &sub, dbHelp)
	if name != "install" && name != "check" {
		fmt.Fprintf(stderr, "unknown command %q\n", "skill "+name)
		fs.Usage()
		return 2
	}
	agent := fs.String("agent", "", "one of claude, cursor, codex, copilot, or agents")
	asJSON := fs.Bool("json", false, "print one JSON array")
	if code, ok := parseArgs(fs, args, 0); !ok {
		return code
	}
	if _, err := mergeDB(*root, sub); err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	known := slices.ContainsFunc(skillHostTable(), func(h skillHost) bool { return h.agent == *agent })
	if *agent != "" && *agent != sharedAgent && !known {
		fmt.Fprintf(stderr, "unknown agent %q\n", *agent)
		fs.Usage()
		return 2
	}
	home, err := os.UserHomeDir()
	if err != nil {
		fmt.Fprintf(stderr, "home directory: %v\n", err)
		return 1
	}

	version := buildVersion()
	wantMarker := []byte("orke\n" + version + "\n")
	wantSkill := []byte(skillDoc(version, guideText))
	results := skillDirs(home, *agent)
	code := 0
	for i, r := range results {
		_, statErr := os.Stat(r.Path)
		marker, _ := os.ReadFile(filepath.Join(r.Path, ".orke-skill"))
		skill, _ := os.ReadFile(filepath.Join(r.Path, "SKILL.md"))
		status := classifySkill(!errors.Is(statErr, os.ErrNotExist), marker, skill, wantMarker, wantSkill)
		if name == "install" && (status == "missing" || status == "drift") {
			if err := writeSkill(r.Path, wantMarker, wantSkill); err != nil {
				fmt.Fprintln(stderr, err)
				return 1
			}
			status = "installed"
		}
		if status != "installed" && status != "current" {
			code = 1
		}
		results[i].Status = status
	}

	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetEscapeHTML(false)
		enc.Encode(results)
		return code
	}
	for _, r := range results {
		fmt.Fprintf(stdout, "%s\t%s\t%s\n", r.Status, r.Agent, r.Path)
	}
	return code
}

func skillDirs(home, agent string) []skillResult {
	var dirs []skillResult
	for _, h := range skillHostTable() {
		if agent != "" && agent != h.agent {
			continue
		}
		if agent == "" {
			info, err := os.Stat(filepath.Join(home, h.detect))
			if err != nil || !info.IsDir() {
				continue
			}
		}
		dirs = append(dirs, skillResult{Agent: h.agent, Path: filepath.Join(home, h.skills, "orke")})
	}
	return append(dirs, skillResult{Agent: sharedAgent, Path: filepath.Join(home, ".agents", "skills", "orke")})
}

func classifySkill(exists bool, marker, skill, wantMarker, wantSkill []byte) string {
	switch {
	case !exists:
		return "missing"
	case !bytes.HasPrefix(marker, []byte("orke\n")):
		return "refused"
	case bytes.Equal(marker, wantMarker) && bytes.Equal(skill, wantSkill):
		return "current"
	}
	return "drift"
}

func skillDoc(version, guide string) string {
	return "---\n" +
		"name: orke\n" +
		"description: \"Read open issues, claim the one that most advances the work, write the log as the work goes, set Waiting when the work is paused, set Ready and claim it when the wait is over, and leave Done and Waiting alone.\"\n" +
		"version: " + strconv.Quote(version) + "\n" +
		"---\n" +
		"\n" +
		guide
}

func buildVersion() string {
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" {
		return info.Main.Version
	}
	return "devel"
}

func writeSkill(dir string, marker, skill []byte) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, ".orke-skill"), marker, 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "SKILL.md"), skill, 0o644)
}
