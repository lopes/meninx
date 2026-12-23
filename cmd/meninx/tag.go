package main

import (
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/lopes/meninx/internal/cortex"
	"github.com/lopes/meninx/internal/tagops"
)

func runTag(args []string, globalCfg string, globalJSON bool, stdout, stderr io.Writer, workDir string) int {
	fs := flag.NewFlagSet("tag", flag.ContinueOnError)

	cfgPath := globalCfg
	var collection string
	var prefix, diffMode, force bool
	asJSON := globalJSON

	bindCommonFlags(fs, &cfgPath, &collection)
	fs.BoolVar(&prefix, "prefix", false, "match <tag> and all <tag><delimiter>* descendants")
	fs.BoolVar(&diffMode, "diff", false, "emit pure unified diff on stdout (for git apply)")
	fs.BoolVar(&force, "force", false, "emit patch even when pre-flight rules report new errors")
	fs.BoolVar(&asJSON, "json", globalJSON, "emit deterministic JSON plan (including diff)")

	fs.Usage = func() {
		w := fs.Output()
		fmt.Fprint(w, `Usage:
  meninx tag rename <old> <new> [flags]
  meninx tag remove <tag> [flags]

Plan read-only bulk tag refactors across YAML frontmatter tags and configured
journal entries.inline_tags_prefix lines without modifying files on disk.
Pipe --diff into git apply from the cortex root to apply.

Flags:
`)
		fs.PrintDefaults()
	}

	posArgs, code, ok := parseSubcommandFlags(fs, args, stdout, stderr, globalJSON || hasJSONFlag(args), "tag")
	if !ok {
		return code
	}

	if diffMode && asJSON {
		emitCLIError(stdout, stderr, asJSON, "tag", "--diff and --json cannot be combined")
		return 2
	}
	if len(posArgs) == 0 {
		emitCLIError(stdout, stderr, asJSON, "tag", "usage: meninx tag <rename <old> <new> | remove <tag>> [flags]")
		return 2
	}

	var opts tagops.Options
	opts.Prefix = prefix
	opts.Collection = collection
	opts.Force = force

	switch posArgs[0] {
	case "rename":
		if len(posArgs) != 3 {
			emitCLIError(stdout, stderr, asJSON, "tag", "usage: meninx tag rename <old> <new> [--prefix] [-c <col>] [--diff] [--force] [--json]")
			return 2
		}
		opts.Action = tagops.ActionRename
		opts.Old = posArgs[1]
		opts.New = posArgs[2]
	case "remove":
		if len(posArgs) != 2 {
			emitCLIError(stdout, stderr, asJSON, "tag", "usage: meninx tag remove <tag> [--prefix] [-c <col>] [--diff] [--force] [--json]")
			return 2
		}
		opts.Action = tagops.ActionRemove
		opts.Old = posArgs[1]
	default:
		emitCLIError(stdout, stderr, asJSON, "tag", fmt.Sprintf("unknown tag action %q (expected rename or remove)", posArgs[0]))
		return 2
	}

	cfg, err := loadConfig(cfgPath, workDir)
	if err != nil {
		emitCLIError(stdout, stderr, asJSON, "tag", err.Error())
		return 2
	}
	if err := validateCollectionFlag(cfg, collection); err != nil {
		emitCLIError(stdout, stderr, asJSON, "tag", err.Error())
		return 2
	}

	v, err := cortex.Load(cfg)
	if err != nil {
		emitCLIError(stdout, stderr, asJSON, "tag", err.Error())
		return 2
	}

	plan, err := tagops.BuildPlan(cfg, v, opts)
	if err != nil {
		exitCode := 1
		if errors.Is(err, tagops.ErrInvalidOp) {
			exitCode = 2
		}
		emitCLIError(stdout, stderr, asJSON, "tag", err.Error())
		return exitCode
	}

	if asJSON {
		_ = writeJSON(stdout, plan)
		if !plan.OK {
			return 1
		}
		return 0
	}

	if diffMode {
		if !plan.OK {
			printTagDiagnostics(stderr, plan)
			fmt.Fprintf(stderr, "meninx tag: %s\n", plan.Error)
			return 1
		}
		fmt.Fprint(stdout, plan.Diff)
		printTagDiagnostics(stderr, plan)
		return 0
	}

	printTagPreview(stdout, plan)
	if !plan.OK {
		return 1
	}
	return 0
}

func printTagPreview(w io.Writer, plan *tagops.Plan) {
	if plan.FilesChanged == 0 {
		fmt.Fprintf(w, "No matching tags found (%d files scanned).\n", plan.FilesScanned)
	} else {
		fmt.Fprintf(w, "%d file(s) would change (%d tag edit(s), %d files scanned):\n",
			plan.FilesChanged, plan.TagsChanged, plan.FilesScanned)
		for _, fc := range plan.Changes {
			for _, ed := range fc.Edits {
				switch ed.Kind {
				case "rename":
					fmt.Fprintf(w, "  %s:%d [%s] %s -> %s\n", fc.File, ed.Line, ed.Location, ed.From, ed.To)
				case "dedup":
					fmt.Fprintf(w, "  %s:%d [%s] %s (dedup)\n", fc.File, ed.Line, ed.Location, ed.From)
				case "remove":
					fmt.Fprintf(w, "  %s:%d [%s] -%s\n", fc.File, ed.Line, ed.Location, ed.From)
				}
			}
		}
	}

	printTagDiagnostics(w, plan)

	if !plan.OK {
		fmt.Fprintf(w, "\nBLOCKED: %s\n", plan.Error)
		return
	}
	if plan.FilesChanged > 0 {
		fmt.Fprintln(w, "\nRead-only preview. Pipe --diff into git apply from cortex root to apply.")
	}
}

func printTagDiagnostics(w io.Writer, plan *tagops.Plan) {
	if len(plan.ValidationErrors) > 0 {
		fmt.Fprintf(w, "\nPre-flight rule errors (%d):\n", len(plan.ValidationErrors))
		for _, d := range plan.ValidationErrors {
			fmt.Fprint(w, "  ")
			printDiagnostic(w, d)
		}
	}
	if len(plan.ValidationWarnings) > 0 {
		fmt.Fprintf(w, "\nPre-flight rule warnings (%d):\n", len(plan.ValidationWarnings))
		for _, d := range plan.ValidationWarnings {
			fmt.Fprint(w, "  ")
			printDiagnostic(w, d)
		}
	}
	if len(plan.ConfigDrift) > 0 {
		fmt.Fprintf(w, "\nConfig drift advisories (%d, config.yaml is never modified):\n", len(plan.ConfigDrift))
		for _, cd := range plan.ConfigDrift {
			scope := cd.Collection
			if cd.Override != "" {
				scope = fmt.Sprintf("%s (%s)", cd.Collection, cd.Override)
			}
			fmt.Fprintf(w, "  [%s] %s: %s\n", scope, cd.Field, cd.Message)
		}
	}
	if len(plan.ManualWarnings) > 0 {
		fmt.Fprintf(w, "\nManual review warnings (%d):\n", len(plan.ManualWarnings))
		for _, mw := range plan.ManualWarnings {
			loc := mw.File
			if mw.Line > 0 {
				loc = fmt.Sprintf("%s:%d", mw.File, mw.Line)
			}
			fmt.Fprintf(w, "  %s [%s]: %s\n", loc, mw.Kind, mw.Message)
		}
	}
}
