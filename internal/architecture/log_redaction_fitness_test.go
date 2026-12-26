package architecture_test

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

// TestLogStatementsNeverCarryRawErrorText covers every log sink (HTTP, MCP,
// A2A, outbox relay, sweepers, consumers, readiness, process start and stop):
// an error reaches a log only through a describing helper.
func TestLogStatementsNeverCarryRawErrorText(t *testing.T) {
	levels := map[string]bool{}
	for _, l := range []string{"Error", "Warn", "Info", "Debug"} {
		levels[l], levels[l+"Context"] = true, true
	}
	fset := token.NewFileSet()
	for _, root := range []string{"../../cmd", "../../internal"} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			return reportRawLogs(t, fset, path, levels)
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func reportRawLogs(t *testing.T, fset *token.FileSet, path string, levels map[string]bool) error {
	t.Helper()
	file, err := parser.ParseFile(fset, path, nil, 0)
	if err != nil {
		return err
	}
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok && levels[sel.Sel.Name] && rawError(call.Args) {
			t.Errorf("%s: log statement carries raw error text", fset.Position(call.Pos()))
		}
		return true
	})
	return nil
}

// rawError reports a key/value list holding an unwrapped error variable under
// an error key, or any non-sentinel .Error() call.
func rawError(args []ast.Expr) bool {
	for i, arg := range args {
		if i+1 < len(args) && errorKey(arg) && errorVariable(args[i+1]) {
			return true
		}
		if quotesError(arg) {
			return true
		}
	}
	return false
}

func errorKey(e ast.Expr) bool {
	lit, ok := e.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return false
	}
	key, _ := strconv.Unquote(lit.Value)
	return key == "error" || key == "err" || key == "panic"
}

func errorVariable(e ast.Expr) bool {
	id, ok := e.(*ast.Ident)
	return ok && strings.Contains(strings.ToLower(id.Name), "err")
}

// quotesError reports a .Error() call on anything but an Err* sentinel.
func quotesError(e ast.Expr) bool {
	found := false
	ast.Inspect(e, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) != 0 {
			return true
		}
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Error" {
			recv, sentinel := sel.X.(*ast.SelectorExpr)
			found = found || !sentinel || !strings.HasPrefix(recv.Sel.Name, "Err")
		}
		return true
	})
	return found
}
