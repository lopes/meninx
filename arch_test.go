package meninx_test

import (
	"bufio"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const modulePath = "github.com/lopes/meninx"

// allowedDirectModules locks the minimalist dependency budget documented in
// AGENTS.md and MANIFESTO.md. Any addition requires explicit approval.
var allowedDirectModules = map[string]bool{
	"github.com/yuin/goldmark":        true,
	"github.com/alecthomas/chroma/v2": true,
	"go.yaml.in/yaml/v3":              true,
	"github.com/fsnotify/fsnotify":    true,
}

type layerPolicy struct {
	allowedInternal   []string
	allowedThirdParty []string
	forbiddenStdlib   []string
}

// packageLayerPolicies enforces strictly inward dependency boundaries across
// all non-test packages in the repository.
var packageLayerPolicies = map[string]layerPolicy{
	"web": {
		allowedInternal:   nil,
		allowedThirdParty: nil,
		forbiddenStdlib:   []string{"net/http", "os", "os/exec"},
	},
	"internal/config": {
		allowedInternal:   nil,
		allowedThirdParty: []string{"go.yaml.in/yaml/v3"},
		forbiddenStdlib:   []string{"net/http", "os/exec"},
	},
	"internal/gitmeta": {
		allowedInternal:   nil,
		allowedThirdParty: nil,
		forbiddenStdlib:   []string{"net/http"},
	},
	"internal/cortex": {
		allowedInternal:   []string{"internal/config"},
		allowedThirdParty: []string{"github.com/yuin/goldmark", "go.yaml.in/yaml/v3"},
		forbiddenStdlib:   []string{"net/http", "os/exec"},
	},
	"internal/scaffold": {
		allowedInternal:   []string{"internal/config"},
		allowedThirdParty: nil,
		forbiddenStdlib:   []string{"net/http", "os/exec"},
	},
	"internal/graph": {
		allowedInternal:   []string{"internal/config", "internal/cortex"},
		allowedThirdParty: nil,
		forbiddenStdlib:   []string{"net/http", "os", "os/exec"},
	},
	"internal/search": {
		allowedInternal:   []string{"internal/cortex"},
		allowedThirdParty: nil,
		forbiddenStdlib:   []string{"net/http", "os", "os/exec"},
	},
	"internal/render": {
		allowedInternal: []string{"internal/cortex"},
		allowedThirdParty: []string{
			"github.com/yuin/goldmark",
			"github.com/alecthomas/chroma/v2",
		},
		forbiddenStdlib: []string{"net/http", "os", "os/exec"},
	},
	"internal/rules": {
		allowedInternal:   []string{"internal/config", "internal/cortex", "internal/graph"},
		allowedThirdParty: nil,
		forbiddenStdlib:   []string{"net/http", "os", "os/exec"},
	},
	"internal/insights": {
		allowedInternal:   []string{"internal/config", "internal/cortex", "internal/graph", "internal/rules"},
		allowedThirdParty: nil,
		forbiddenStdlib:   []string{"net/http", "os", "os/exec"},
	},
	"internal/tagops": {
		allowedInternal:   []string{"internal/config", "internal/cortex", "internal/graph", "internal/rules"},
		allowedThirdParty: []string{"go.yaml.in/yaml/v3"},
		forbiddenStdlib:   []string{"net/http", "os", "os/exec"},
	},
	"internal/site": {
		allowedInternal: []string{
			"internal/config",
			"internal/graph",
			"internal/render",
			"internal/cortex",
			"web",
		},
		allowedThirdParty: nil,
		forbiddenStdlib:   []string{"net/http", "os/exec"},
	},
	"internal/server": {
		// Server is strictly read-only: internal/scaffold, internal/tagops, and os/exec are forbidden.
		allowedInternal: []string{
			"internal/config",
			"internal/gitmeta",
			"internal/graph",
			"internal/insights",
			"internal/render",
			"internal/rules",
			"internal/search",
			"internal/site",
			"internal/cortex",
			"web",
		},
		allowedThirdParty: []string{"github.com/fsnotify/fsnotify"},
		forbiddenStdlib:   []string{"os/exec"},
	},
	"cmd/meninx": {
		allowedInternal: []string{
			"internal/config",
			"internal/gitmeta",
			"internal/graph",
			"internal/insights",
			"internal/rules",
			"internal/scaffold",
			"internal/search",
			"internal/server",
			"internal/site",
			"internal/tagops",
			"internal/cortex",
		},
		allowedThirdParty: nil,
		forbiddenStdlib:   []string{"net/http"},
	},
}

func TestDependencyBudget(t *testing.T) {
	directMods, err := parseDirectGoModRequires("go.mod")
	if err != nil {
		t.Fatalf("parse go.mod: %v", err)
	}

	for mod := range directMods {
		if !allowedDirectModules[mod] {
			t.Errorf("go.mod declares unapproved direct dependency %q (allowed budget: %v)", mod, sortedKeys(allowedDirectModules))
		}
	}
	for mod := range allowedDirectModules {
		if !directMods[mod] {
			t.Errorf("go.mod is missing expected direct dependency %q (update arch_test.go and AGENTS.md if removed intentionally)", mod)
		}
	}

	goFiles, err := collectGoFiles(".")
	if err != nil {
		t.Fatalf("collect Go files: %v", err)
	}
	if len(goFiles) == 0 {
		t.Fatalf("no Go source files discovered")
	}

	fset := token.NewFileSet()
	for _, relPath := range goFiles {
		imports, err := extractGoImports(fset, relPath)
		if err != nil {
			t.Errorf("parse imports in %s: %v", relPath, err)
			continue
		}
		for _, imp := range imports {
			if !isThirdPartyImport(imp) {
				continue
			}
			if !matchesAnyModule(imp, sortedKeys(allowedDirectModules)) {
				t.Errorf("%s imports unapproved third-party package %q", relPath, imp)
			}
		}
	}
}

func TestInwardLayerBoundaries(t *testing.T) {
	goFiles, err := collectGoFiles(".")
	if err != nil {
		t.Fatalf("collect Go files: %v", err)
	}

	fset := token.NewFileSet()
	seenPackages := make(map[string]bool)

	for _, relPath := range goFiles {
		if strings.HasSuffix(relPath, "_test.go") {
			continue
		}
		pkgDir := filepath.ToSlash(filepath.Dir(relPath))
		seenPackages[pkgDir] = true

		policy, ok := packageLayerPolicies[pkgDir]
		if !ok {
			t.Errorf("undeclared production package %q (%s): register layer policy in arch_test.go and AGENTS.md", pkgDir, relPath)
			continue
		}

		imports, err := extractGoImports(fset, relPath)
		if err != nil {
			t.Errorf("parse imports in %s: %v", relPath, err)
			continue
		}

		for _, imp := range imports {
			switch {
			case imp == modulePath || strings.HasPrefix(imp, modulePath+"/"):
				targetPkg := strings.TrimPrefix(imp, modulePath+"/")
				if !slices.Contains(policy.allowedInternal, targetPkg) {
					t.Errorf("layer violation in %s (%s): forbidden internal import %q (allowed: %v)",
						relPath, pkgDir, targetPkg, policy.allowedInternal)
				}
			case isThirdPartyImport(imp):
				if !matchesAnyModule(imp, policy.allowedThirdParty) {
					t.Errorf("layer violation in %s (%s): forbidden third-party import %q (allowed: %v)",
						relPath, pkgDir, imp, policy.allowedThirdParty)
				}
			default:
				if matchesAnyModule(imp, policy.forbiddenStdlib) {
					t.Errorf("layer violation in %s (%s): forbidden stdlib import %q",
						relPath, pkgDir, imp)
				}
			}
		}
	}

	for pkgDir := range packageLayerPolicies {
		if !seenPackages[pkgDir] {
			t.Errorf("declared package %q has no production .go files (stale policy in arch_test.go)", pkgDir)
		}
	}
}

func parseDirectGoModRequires(path string) (map[string]bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	direct := make(map[string]bool)
	inRequireBlock := false
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		rawLine := strings.TrimSpace(sc.Text())
		if rawLine == "" || strings.HasPrefix(rawLine, "//") {
			continue
		}
		isIndirect := strings.Contains(rawLine, "// indirect")
		code := rawLine
		if idx := strings.Index(code, "//"); idx != -1 {
			code = strings.TrimSpace(code[:idx])
		}
		if code == "" {
			continue
		}

		if inRequireBlock {
			if code == ")" {
				inRequireBlock = false
				continue
			}
			fields := strings.Fields(code)
			if len(fields) >= 2 && !isIndirect {
				direct[fields[0]] = true
			}
			continue
		}

		if code == "require (" || strings.HasPrefix(code, "require (") {
			inRequireBlock = true
			continue
		}
		if strings.HasPrefix(code, "require ") {
			fields := strings.Fields(strings.TrimPrefix(code, "require "))
			if len(fields) >= 2 && !isIndirect {
				direct[fields[0]] = true
			}
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return direct, nil
}

func collectGoFiles(root string) ([]string, error) {
	var files []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			name := d.Name()
			if name == ".git" || name == "bin" || name == "dist" || name == "vendor" {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(d.Name(), ".go") {
			files = append(files, filepath.ToSlash(p))
		}
		return nil
	})
	slices.Sort(files)
	return files, err
}

func extractGoImports(fset *token.FileSet, path string) ([]string, error) {
	af, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(af.Imports))
	for _, spec := range af.Imports {
		val, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			return nil, err
		}
		out = append(out, val)
	}
	return out, nil
}

func isThirdPartyImport(imp string) bool {
	if imp == modulePath || strings.HasPrefix(imp, modulePath+"/") {
		return false
	}
	first := imp
	if slash := strings.IndexByte(imp, '/'); slash != -1 {
		first = imp[:slash]
	}
	return strings.Contains(first, ".")
}

func matchesAnyModule(imp string, mods []string) bool {
	for _, m := range mods {
		if imp == m || strings.HasPrefix(imp, m+"/") {
			return true
		}
	}
	return false
}

func sortedKeys(m map[string]bool) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
