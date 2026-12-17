package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/lopes/meninx/internal/config"
)

var version = "0.1.0-dev"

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
	// Extract leading global flags before the subcommand.
	i := 0
	for i < len(args) {
		a := args[i]
		if a == "--config" && i+1 < len(args) {
			globalConfig = args[i+1]
			i += 2
			continue
		}
		if strings.HasPrefix(a, "--config=") {
			globalConfig = strings.TrimPrefix(a, "--config=")
			i++
			continue
		}
		if a == "-h" || a == "--help" || a == "help" {
			printUsage(stdout)
			return 0
		}
		if a == "-v" || a == "--version" || a == "version" {
			fmt.Fprintf(stdout, "meninx %s\n", version)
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
		return runCheck(subArgs, globalConfig, stdout, stderr, workDir)
	case "list":
		return runList(subArgs, globalConfig, stdout, stderr, workDir)
	case "stats":
		return runStats(subArgs, globalConfig, stdout, stderr, workDir)
	case "search":
		return runSearch(subArgs, globalConfig, stdout, stderr, workDir)
	case "graph":
		return runGraph(subArgs, globalConfig, stdout, stderr, workDir)
	case "new":
		return runNew(subArgs, globalConfig, stdout, stderr, workDir)
	case "serve":
		return runServe(subArgs, globalConfig, stdout, stderr, workDir)
	default:
		fmt.Fprintf(stderr, "meninx: unknown command %q\n\n", subcmd)
		printUsage(stderr)
		return 2
	}
}

func printUsage(w io.Writer) {
	fmt.Fprint(w, `meninx — standalone offline Markdown vault manager

Usage:
  meninx [--config <path>] <command> [flags] [args]

Commands:
  check      Validate declarative collection rules (exit 0 clean, 1 violations)
  list       Filterable, sortable document or entry inventory
  stats      Quantitative vault dashboard (counts, tags, links, markers)
  search     Ranked BM25 or --regex search across documents or entries
  graph      Export cross-collection knowledge graph (mermaid, dot, json)
  new        Scaffold a new document via exclusive create (O_CREATE|O_EXCL)
  serve      Start ephemeral offline HTML workspace on 127.0.0.1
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
