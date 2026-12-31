package audit

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// usedActions reads the source for every action: the constants here, and the names
// that callers write as plain text.
func usedActions(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	fset := token.NewFileSet()
	text := func(e ast.Expr) string {
		if lit, ok := e.(*ast.BasicLit); ok && lit.Kind == token.STRING {
			s, _ := strconv.Unquote(lit.Value)
			return s
		}
		return ""
	}
	self, err := parser.ParseFile(fset, "audit.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	ast.Inspect(self, func(n ast.Node) bool {
		if spec, ok := n.(*ast.ValueSpec); ok {
			for i, name := range spec.Names {
				if strings.HasPrefix(name.Name, "Action") && i < len(spec.Values) {
					out[text(spec.Values[i])] = name.Name
				}
			}
		}
		return true
	})
	if len(out) < 100 {
		t.Fatalf("found only %d constants", len(out))
	}

	action := regexp.MustCompile(`^[a-z_]+(\.[a-z_]+)+$`)
	// Settings pick the name in a switch, so theirs count wherever they are.
	setting := regexp.MustCompile(`^config\.(add|set|remove|generate)_[a-z_]+$`)
	err = filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(file, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.BasicLit:
				if s := text(n); setting.MatchString(s) {
					out[s] = path
				}
			case *ast.CallExpr:
				sel, ok := n.Fun.(*ast.SelectorExpr)
				if !ok || !strings.Contains(strings.ToLower(sel.Sel.Name), "audit") {
					break
				}
				// The name comes before the details, so other text is not looked at.
				for _, arg := range n.Args {
					if s := text(arg); action.MatchString(s) {
						out[s] = path
					}
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestEveryActionHasALabel(t *testing.T) {
	used := usedActions(t)
	for _, want := range []string{"deploy.trigger", "inbox.read", "config.set_guild"} {
		if used[want] == "" {
			t.Errorf("the search did not find %s", want)
		}
	}
	for action, where := range used {
		if labels[action] == "" {
			t.Errorf("%s (%s) has no label in labels.go", action, where)
		}
		if KindOf(action) == KindOther && action != "inbox.read" {
			t.Errorf("%s (%s) is in no group", action, where)
		}
	}
	for action := range labels {
		if used[action] == "" {
			t.Errorf("label for %s, which nothing writes", action)
		}
	}
}

func TestUnknownActionKeepsItsName(t *testing.T) {
	if got := Label("future.thing"); got != "future.thing" {
		t.Errorf("Label = %q", got)
	}
	if got := KindOf("future.thing"); got != KindOther {
		t.Errorf("KindOf = %q", got)
	}
}
