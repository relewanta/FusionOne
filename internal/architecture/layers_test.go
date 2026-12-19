package architecture

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func domainInfrastructureImport(name string) bool {
	internal := strings.HasPrefix(name, "remnawave-fusion/internal/")
	pure := strings.HasPrefix(name, "remnawave-fusion/internal/domain/") || strings.HasPrefix(name, "remnawave-fusion/internal/contracts/")
	return (internal && !pure) || strings.HasPrefix(name, "net/") || name == "net" || name == "database/sql"
}

func TestDomainInfrastructureImports(t *testing.T) {
	for name, forbidden := range map[string]bool{
		"remnawave-fusion/internal/domain/billing":  false,
		"remnawave-fusion/internal/contracts/order": false,
		"remnawave-fusion/internal/domainx/billing": true,
		"remnawave-fusion/internal/repository":      true,
		"remnawave-fusion/internal/service":         true,
		"database/sql":                              true, "net/http": true, "net": true, "time": false,
	} {
		if domainInfrastructureImport(name) != forbidden {
			t.Errorf("wrong infrastructure classification for %s", name)
		}
	}
}

// These checks protect dependency direction rather than a particular folder
// count or implementation shape. Refactors can freely split or rename files.
func TestBackendLayerBoundaries(t *testing.T) {
	err := filepath.WalkDir("..", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			return err
		}
		slash := filepath.ToSlash(path)
		for _, im := range file.Imports {
			name, _ := strconv.Unquote(im.Path.Value)
			if (strings.Contains(slash, "/domain/") || strings.Contains(slash, "/contracts/")) && domainInfrastructureImport(name) {
				t.Errorf("domain must not depend on infrastructure: %s imports %s", path, name)
			}
			if strings.Contains(slash, "/service/") && (strings.HasPrefix(name, "remnawave-fusion/internal/http") || name == "remnawave-fusion/internal/container") {
				t.Errorf("application use case depends on entry point: %s imports %s", path, name)
			}
		}
		if strings.Contains(slash, "/http/") {
			ast.Inspect(file, func(node ast.Node) bool {
				call, ok := node.(*ast.CallExpr)
				if !ok {
					return true
				}
				selector, ok := call.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				switch selector.Sel.Name {
				case "ExecContext", "QueryContext", "QueryRowContext", "BeginTx":
					t.Errorf("SQL belongs to repository, not HTTP: %s calls %s", path, selector.Sel.Name)
				}
				return true
			})
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
