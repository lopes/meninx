package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"strings"

	"github.com/lopes/meninx/internal/config"
)

const defaultVersion = "0.1.0-dev"

var version = defaultVersion

func currentVersion() string {
	bi, ok := debug.ReadBuildInfo()
	return resolveVersion(version, bi, ok)
}

func resolveVersion(raw string, bi *debug.BuildInfo, ok bool) string {
	if raw != "" && raw != defaultVersion {
		return raw
	}
	if ok && bi != nil {
		if v := strings.TrimSpace(bi.Main.Version); v != "" && v != "(devel)" {
			return v
		}
		var rev string
		var dirty bool
		for _, s := range bi.Settings {
			switch s.Key {
			case "vcs.revision":
				rev = s.Value
			case "vcs.modified":
				dirty = s.Value == "true"
			}
		}
		if rev != "" {
			if len(rev) > 7 {
				rev = rev[:7]
			}
			if dirty {
				return defaultVersion + "+" + rev + "-dirty"
			}
			return defaultVersion + "+" + rev
		}
	}
	if raw != "" {
		return raw
	}
	return defaultVersion
}

type cliErrorJSON struct {
	OK      bool   `json:"ok"`
	Command string `json:"command,omitempty"`
	Error   string `json:"error"`
}

func main() {
	wd, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(os.Stderr, "meninx: %v\n", err)
		os.Exit(1)
	}
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr, wd))
}

func run(args []string, stdout, stderr io.Writer, workDir string) int {
	var globalConfig string
	var globalJSON bool
	// Extract leading global flags before the subcommand.
	i := 0
	for i < len(args) {
		a := args[i]
		if a == "--config" {
			if i+1 >= len(args) {
				emitCLIError(stdout, stderr, globalJSON || hasJSONFlag(args[i+1:]), "", "flag --config requires a path argument")
				return 2
			}
			globalConfig = args[i+1]
			i += 2
			continue
		}
		if strings.HasPrefix(a, "--config=") {
			globalConfig = strings.TrimPrefix(a, "--config=")
			i++
			continue
		}
		if a == "--json" || a == "-json" || a == "--json=true" || a == "-json=true" {
			globalJSON = true
			i++
			continue
		}
		if a == "--json=false" || a == "-json=false" {
			globalJSON = false
			i++
			continue
		}
		if a == "-h" || a == "--help" || a == "help" {
			printUsage(stdout)
			return 0
		}
		if a == "-v" || a == "--version" || a == "version" {
			v := currentVersion()
			if globalJSON || hasJSONFlag(args[i+1:]) {
				_ = writeJSON(stdout, map[string]any{"version": v})
			} else {
				fmt.Fprintf(stdout, "meninx %s\n", v)
			}
			return 0
		}
		break
	}
	if i >= len(args) {
		printUsage(stdout)
		return 0
	}

	subcmd := args[i]
	subArgs := args[i+1:]

	switch subcmd {
	case "check":
		return runCheck(subArgs, globalConfig, globalJSON, stdout, stderr, workDir)
	case "list":
		return runList(subArgs, globalConfig, globalJSON, stdout, stderr, workDir)
	case "stats":
		return runStats(subArgs, globalConfig, globalJSON, stdout, stderr, workDir)
	case "search":
		return runSearch(subArgs, globalConfig, globalJSON, stdout, stderr, workDir)
	case "graph":
		return runGraph(subArgs, globalConfig, globalJSON, stdout, stderr, workDir)
	case "inspect":
		return runInspect(subArgs, globalConfig, globalJSON, stdout, stderr, workDir)
	case "config":
		return runConfig(subArgs, globalConfig, globalJSON, stdout, stderr, workDir)
	case "new":
		return runNew(subArgs, globalConfig, globalJSON, stdout, stderr, workDir)
	case "tag":
		return runTag(subArgs, globalConfig, globalJSON, stdout, stderr, workDir)
	case "build":
		return runBuild(subArgs, globalConfig, globalJSON, stdout, stderr, workDir)
	case "serve":
		return runServe(subArgs, globalConfig, globalJSON, stdout, stderr, workDir)
	default:
		if globalJSON || hasJSONFlag(subArgs) {
			emitCLIError(stdout, stderr, true, "", fmt.Sprintf("unknown command %q", subcmd))
			return 2
		}
		fmt.Fprintf(stderr, "meninx: unknown command %q\n\n", subcmd)
		printUsage(stderr)
		return 2
	}
}

func emitCLIError(stdout, stderr io.Writer, asJSON bool, command, msg string) {
	if asJSON {
		_ = writeJSON(stdout, cliErrorJSON{
			OK:      false,
			Command: command,
			Error:   msg,
		})
		return
	}
	if command != "" {
		fmt.Fprintf(stderr, "meninx %s: %s\n", command, msg)
	} else {
		fmt.Fprintf(stderr, "meninx: %s\n", msg)
	}
}

func hasJSONFlag(args []string) bool {
	for _, a := range args {
		if a == "--" {
			break
		}
		if a == "--json" || a == "-json" || a == "--json=true" || a == "-json=true" {
			return true
		}
	}
	return false
}

func hasGraphJSONFormat(args []string) bool {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			break
		}
		if a == "--format=json" || a == "-format=json" {
			return true
		}
		if (a == "--format" || a == "-format") && i+1 < len(args) && args[i+1] == "json" {
			return true
		}
	}
	return false
}

func parseSubcommandFlags(fs *flag.FlagSet, args []string, stdout, stderr io.Writer, preJSON bool, command string) ([]string, int, bool) {
	fs.SetOutput(io.Discard)
	posArgs, err := parseInterleaved(fs, args)
	if err == nil {
		return posArgs, 0, true
	}
	if errors.Is(err, flag.ErrHelp) {
		fs.SetOutput(stdout)
		fs.Usage()
		return nil, 0, false
	}
	if preJSON {
		emitCLIError(stdout, stderr, true, command, err.Error())
		return nil, 2, false
	}
	fmt.Fprintf(stderr, "meninx %s: %v\n", command, err)
	fs.SetOutput(stderr)
	fs.Usage()
	return nil, 2, false
}

func printUsage(w io.Writer) {
	fmt.Fprint(w, `meninx — a thin membrane for plain-text notes (cortex manager & optional static site builder)

Usage:
  meninx [--config <path>] [--json] <command> [flags] [args]

Commands:
  check      Validate declarative collection rules (exit 0 clean, 1 violations)
  list       Filterable, sortable document or entry inventory
  stats      Quantitative cortex dashboard (counts, tags, links, insights)
  search     Ranked BM25 or --regex search across documents or entries
  graph      Export cross-collection knowledge graph (mermaid, dot, json)
  inspect    Deep single-document inspection (metadata, links, headings, rules)
  config     Introspect active cortex configuration, collections, and rules
  new        Scaffold a new document via exclusive create (O_CREATE|O_EXCL)
  tag        Plan read-only bulk tag refactors (rename/remove) as unified diffs or JSON
  build      Build configured public collections into a deterministic static site
  serve      Start ephemeral offline workspace (or --site static preview) on 127.0.0.1
  version    Print version
`)
}

type boolFlagger interface {
	IsBoolFlag() bool
}

// parseInterleaved parses flags appearing before, between, or after positional arguments.
func parseInterleaved(fs *flag.FlagSet, args []string) ([]string, error) {
	var flagArgs []string
	var posArgs []string

	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			posArgs = append(posArgs, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			posArgs = append(posArgs, a)
			continue
		}

		name := strings.TrimLeft(a, "-")
		hasEq := false
		if eq := strings.IndexByte(name, '='); eq != -1 {
			name = name[:eq]
			hasEq = true
		}
		fl := fs.Lookup(name)
		if fl == nil {
			// Let fs.Parse emit standard unknown-flag error.
			flagArgs = append(flagArgs, a)
			continue
		}
		isBool := false
		if bf, ok := fl.Value.(boolFlagger); ok && bf.IsBoolFlag() {
			isBool = true
		}
		flagArgs = append(flagArgs, a)
		if !isBool && !hasEq && i+1 < len(args) {
			i++
			flagArgs = append(flagArgs, args[i])
		}
	}

	if err := fs.Parse(flagArgs); err != nil {
		return nil, err
	}
	posArgs = append(posArgs, fs.Args()...)
	return posArgs, nil
}

func bindCommonFlags(fs *flag.FlagSet, cfgPath *string, collection *string) {
	fs.StringVar(cfgPath, "config", *cfgPath, "path to meninx config YAML")
	if collection != nil {
		fs.StringVar(collection, "collection", "", "filter by collection name")
		fs.StringVar(collection, "c", "", "filter by collection name (shorthand)")
	}
}

func loadConfig(cfgPath, startDir string) (*config.Config, error) {
	return config.Load(config.LoadOptions{
		StartDir:   startDir,
		ConfigPath: cfgPath,
	})
}

func validateCollectionFlag(cfg *config.Config, col string) error {
	if col == "" {
		return nil
	}
	if _, ok := cfg.Collections[col]; !ok {
		return fmt.Errorf("unknown collection %q (available: %s)", col, strings.Join(cfg.CollectionOrder, ", "))
	}
	return nil
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}
