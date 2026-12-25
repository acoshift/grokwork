package web

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/usermcp"
)

// TestUserMCPSchemasListEveryArgument reads the package source: from
// callUserMCPTool it follows, per tool, every function that gets the argument
// map, and compares the keys read on the way with the published schema. An
// agent only knows what the schema says, so an argument that is missing there
// does not exist for it, and one that no handler reads is a promise not kept.
func TestUserMCPSchemasListEveryArgument(t *testing.T) {
	src := loadArgSource(t)
	usedAnywhere := map[string]bool{}
	for _, def := range usermcp.ToolDefs() {
		reads := src.toolReads(def.Name)
		for _, p := range reads.problems {
			t.Errorf("%s: %s", def.Name, p)
		}
		props, _ := def.InputSchema["properties"].(map[string]any)
		// callUserMCPToolOnce reads this one, before the handlers.
		if _, listed := props[usermcp.ArgIdempotencyKey]; listed != usermcp.TakesIdempotencyKey(def.Name) {
			t.Errorf("%s: lists idempotencyKey = %v", def.Name, listed)
		}
		delete(props, usermcp.ArgIdempotencyKey)
		hidden := userMCPHiddenArgs[def.Name]
		for _, arg := range slices.Sorted(maps.Keys(reads.keys)) {
			_, listed := props[arg]
			_, everywhere := userMCPHiddenEverywhere[arg]
			_, here := hidden[arg]
			switch {
			case listed && (everywhere || here):
				t.Errorf("%s: %q is in the schema and in the allowlist of hidden arguments", def.Name, arg)
			case everywhere:
				usedAnywhere[arg] = true
			case !listed && !here:
				t.Errorf("%s: the handler reads %q (%s), but the schema does not list it: add it in internal/usermcp/tools.go, or name it in userMCPHiddenArgs with the reason", def.Name, arg, reads.keys[arg])
			}
		}
		for arg := range hidden {
			if _, ok := reads.keys[arg]; !ok {
				t.Errorf("%s: the allowlist names %q, which the handler does not read", def.Name, arg)
			}
		}
		if reads.stub {
			continue
		}
		for _, arg := range slices.Sorted(maps.Keys(props)) {
			if _, ok := reads.keys[arg]; !ok {
				t.Errorf("%s: the schema lists %q, but no handler reads it", def.Name, arg)
			}
		}
	}
	for tool := range userMCPHiddenArgs {
		if _, ok := userMCPKnownTool(tool); !ok {
			t.Errorf("the allowlist names an unknown tool %q", tool)
		}
	}
	for arg := range userMCPHiddenEverywhere {
		if !usedAnywhere[arg] {
			t.Errorf("the allowlist names %q, which no handler reads", arg)
		}
	}
}

// TestArgReadsFollowsCalls checks the reader itself on the shapes handlers use,
// and that a use it cannot follow is reported rather than missed.
func TestArgReadsFollowsCalls(t *testing.T) {
	const head = `package web
func argString(args map[string]any, key string) string { v, _ := args[key].(string); return v }
func first(args map[string]any, keys ...string) string {
	for _, k := range keys { if v := argString(args, k); v != "" { return v } }
	return ""
}
`
	for _, tt := range []struct {
		name, body string
		want       []string
		problem    bool
	}{
		{name: "direct", body: `_ = args["a"]; if _, ok := args["b"]; ok {}`, want: []string{"a", "b"}},
		{name: "helper", body: `_ = first(args, "a", "b")`, want: []string{"a", "b"}},
		{name: "range", body: `for _, k := range []string{"a", "b"} { _ = argString(args, k) }`, want: []string{"a", "b"}},
		{name: "constant", body: `const k = "a"; _ = args[k]`, want: []string{"a"}},
		{name: "copy", body: `m := maps.Clone(args); _ = m["a"]`, want: []string{"a"}},
		{name: "closure", body: `f := func() { _ = argString(args, "a") }; f()`, want: []string{"a"}},
		{name: "other tool", body: `switch name { case usermcp.ToolWhoami: _ = args["a"]; case usermcp.ToolSearch: _ = args["b"] }`, want: []string{"b"}},
		{name: "default", body: `switch name { case usermcp.ToolWhoami: _ = args["a"]; default: _ = args["b"] }`, want: []string{"b"}},
		{name: "if name", body: `if name == usermcp.ToolWhoami { _ = args["a"] } else { _ = args["b"] }`, want: []string{"b"}},
		{name: "changed name", body: `name = strings.ToLower(name); switch name { case usermcp.ToolWhoami: _ = args["a"] }`, want: []string{"a"}},
		{name: "changed key", body: `k := "a"; k = somewhere(); _ = args[k]`, problem: true},
		{name: "method value", body: `h := s.other; h(args)`, problem: true},
		{name: "if init", body: `if v := args["a"]; name == usermcp.ToolSearch { _ = v }`, want: []string{"a"}},
		{name: "write", body: `args["a"] = 1`},
		{name: "unknown key", body: `_ = args[somewhere()]`, problem: true},
		{name: "escape", body: `json.Marshal(args)`, problem: true},
		{name: "every key", body: `for k := range args { _ = k }`, problem: true},
		{name: "stored", body: `x := opts{Args: args}; _ = x`, problem: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			src := newArgSource(toolConstNames(t))
			src.add(t, "x.go", head+"func (s *Server) callUserMCPTool(name string, args map[string]any) {\n"+tt.body+"\n}\n")
			got := src.toolReads(usermcp.ToolSearch)
			if keys := slices.Sorted(maps.Keys(got.keys)); !slices.Equal(keys, tt.want) {
				t.Errorf("keys = %v, want %v", keys, tt.want)
			}
			if (len(got.problems) > 0) != tt.problem {
				t.Errorf("problems = %v, want any: %v", got.problems, tt.problem)
			}
		})
	}
}

// argSource is the parsed package, enough of it to follow the argument map.
type argSource struct {
	fset  *token.FileSet
	funcs map[string][]*ast.FuncDecl
	// consts are string constants: the package's own by name, usermcp's as "usermcp.Name".
	consts map[string]string
}

type argReads struct {
	keys     map[string]token.Position // argument -> first read
	problems []string
	stub     bool // the handler is not written yet
	seen     map[string]bool
}

func newArgSource(consts map[string]string) *argSource {
	return &argSource{fset: token.NewFileSet(), funcs: map[string][]*ast.FuncDecl{}, consts: consts}
}

func loadArgSource(t *testing.T) *argSource {
	t.Helper()
	src := newArgSource(toolConstNames(t))
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if !strings.HasSuffix(f, "_test.go") {
			src.add(t, f, nil)
		}
	}
	return src
}

func toolConstNames(t *testing.T) map[string]string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), filepath.Join("..", "usermcp", "tools.go"), nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	collectStringConsts(f, "usermcp.", out)
	if out["usermcp.ToolWhoami"] != usermcp.ToolWhoami {
		t.Fatal("tool constants not found in internal/usermcp/tools.go")
	}
	return out
}

func collectStringConsts(n ast.Node, prefix string, out map[string]string) {
	ast.Inspect(n, func(n ast.Node) bool {
		spec, ok := n.(*ast.ValueSpec)
		if !ok {
			return true
		}
		for i, id := range spec.Names {
			if i < len(spec.Values) {
				if lit, ok := spec.Values[i].(*ast.BasicLit); ok && lit.Kind == token.STRING {
					out[prefix+id.Name], _ = strconv.Unquote(lit.Value)
				}
			}
		}
		return true
	})
}

func (s *argSource) add(t *testing.T, name string, text any) {
	t.Helper()
	f, err := parser.ParseFile(s.fset, name, text, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			s.funcs[d.Name.Name] = append(s.funcs[d.Name.Name], d)
		case *ast.GenDecl:
			if d.Tok == token.CONST {
				collectStringConsts(d, "", s.consts)
			}
		}
	}
}

func (s *argSource) toolReads(tool string) *argReads {
	out := &argReads{keys: map[string]token.Position{}, seen: map[string]bool{}}
	for _, fn := range s.funcs["callUserMCPTool"] {
		s.follow(fn, argBinding{args: map[string]bool{"args": true}, vals: map[string][]string{"name": {tool}}}, out)
	}
	if len(out.seen) == 0 {
		out.problems = append(out.problems, "callUserMCPTool not found")
	}
	return out
}

// argBinding is what one function's identifiers hold: the argument map, or
// strings known from the source.
type argBinding struct {
	args map[string]bool
	vals map[string][]string
	site token.Position // the call that named the keys, when a helper reads them
}

func (s *argSource) follow(fn *ast.FuncDecl, b argBinding, out *argReads) {
	// Every tool passes this gate, which looks for a chat's id in any argument.
	if fn.Name.Name == "userMCPChatRefusal" || fn.Body == nil {
		return
	}
	key := fmt.Sprint(s.fset.Position(fn.Pos()), b.args, b.vals)
	if out.seen[key] {
		return
	}
	out.seen[key] = true
	(&argWalk{argSource: s, b: b, out: out, ok: map[*ast.Ident]bool{}}).walk(fn.Body)
}

type argWalk struct {
	*argSource
	b   argBinding
	out *argReads
	ok  map[*ast.Ident]bool // uses of the argument map already accounted for
}

func (w *argWalk) problem(n ast.Node, format string, a ...any) {
	w.out.problems = append(w.out.problems, fmt.Sprintf("%s: ", w.fset.Position(n.Pos()))+fmt.Sprintf(format, a...))
}

func (w *argWalk) walk(n ast.Node) {
	if n == nil { // no init or else clause
		return
	}
	ast.Inspect(n, w.visit)
}

// visit sees a parent before its children, so a parent that understands a use of
// the map marks it, and an unmarked one that is reached is a use nobody follows.
func (w *argWalk) visit(n ast.Node) bool {
	switch n := n.(type) {
	case *ast.SwitchStmt:
		if vals, ok := w.strings(n.Tag); ok && len(vals) == 1 {
			w.walkCase(n, vals[0])
			return false
		}
	case *ast.IfStmt:
		if truth, ok := w.nameTest(n.Cond); ok {
			w.walk(n.Init)
			if truth {
				w.walk(n.Body)
			} else if n.Else != nil {
				w.walk(n.Else)
			}
			return false
		}
	case *ast.ValueSpec:
		for i, id := range n.Names {
			if i < len(n.Values) {
				w.assign(id, n.Values[i])
			}
		}
	case *ast.AssignStmt:
		for i, lhs := range n.Lhs {
			if ix, ok := lhs.(*ast.IndexExpr); ok && w.isArgs(ix.X) {
				w.accept(ix.X) // a write
				w.walk(ix.Index)
				continue
			}
			if id, ok := lhs.(*ast.Ident); ok && w.b.args[id.Name] {
				w.ok[id] = true
			}
			if id, ok := lhs.(*ast.Ident); ok {
				if len(n.Lhs) == len(n.Rhs) {
					w.assign(id, n.Rhs[i])
				} else {
					delete(w.b.vals, id.Name)
				}
			}
		}
		for _, lhs := range n.Lhs {
			if ix, ok := lhs.(*ast.IndexExpr); !ok || !w.isArgs(ix.X) {
				w.walk(lhs)
			}
		}
		for _, rhs := range n.Rhs {
			w.walk(rhs)
		}
		return false
	case *ast.RangeStmt:
		if id, ok := n.Value.(*ast.Ident); ok {
			delete(w.b.vals, id.Name)
		}
		if id, ok := n.Value.(*ast.Ident); ok {
			if vals, ok := w.strings(n.X); ok {
				w.b.vals[id.Name] = vals
			}
		}
	case *ast.BinaryExpr:
		if id, ok := n.Y.(*ast.Ident); ok && id.Name == "nil" {
			w.accept(n.X)
		}
	case *ast.IndexExpr:
		if w.isArgs(n.X) {
			w.accept(n.X)
			keys, ok := w.strings(n.Index)
			if !ok {
				w.problem(n, "cannot tell which argument is read here")
			}
			for _, k := range keys {
				if _, ok := w.out.keys[k]; !ok {
					w.out.keys[k] = w.fset.Position(n.Pos())
					if w.b.site.IsValid() {
						w.out.keys[k] = w.b.site
					}
				}
			}
		}
	case *ast.CallExpr:
		w.call(n)
	case *ast.SelectorExpr:
		w.walk(n.X)
		return false
	case *ast.KeyValueExpr:
		if _, ok := n.Key.(*ast.Ident); ok { // a struct field's name
			w.walk(n.Value)
			return false
		}
	case *ast.FuncType:
		return false
	case *ast.BasicLit:
		if n.Value == `"not implemented"` {
			w.out.stub = true
		}
	case *ast.Ident:
		if w.b.args[n.Name] && !w.ok[n] {
			w.problem(n, "the argument map is used in a way this test cannot follow: read arguments by name")
		}
	}
	return true
}

func (w *argWalk) walkCase(n *ast.SwitchStmt, val string) {
	w.walk(n.Init)
	var chosen *ast.CaseClause
	for _, st := range n.Body.List {
		cc := st.(*ast.CaseClause)
		if cc.List == nil && chosen == nil {
			chosen = cc
		}
		for _, e := range cc.List {
			got, ok := w.strings(e)
			if !ok {
				w.problem(e, "cannot tell which tool this case is for")
			}
			if slices.Contains(got, val) {
				for _, st := range cc.Body {
					w.walk(st)
				}
				return
			}
		}
	}
	if chosen != nil {
		for _, st := range chosen.Body {
			w.walk(st)
		}
	}
}

// nameTest decides "x == constant" when x is known, such as the tool's name.
func (w *argWalk) nameTest(e ast.Expr) (truth, ok bool) {
	b, isBin := e.(*ast.BinaryExpr)
	if !isBin || b.Op != token.EQL && b.Op != token.NEQ {
		return false, false
	}
	x, okX := w.strings(b.X)
	y, okY := w.strings(b.Y)
	if !okX || !okY || len(x) != 1 || len(y) != 1 {
		return false, false
	}
	return (x[0] == y[0]) == (b.Op == token.EQL), true
}

func (w *argWalk) assign(id *ast.Ident, rhs ast.Expr) {
	if w.isArgs(rhs) {
		w.accept(rhs)
		w.b.args[id.Name] = true
		w.ok[id] = true
	}
	if vals, ok := w.strings(rhs); ok {
		// Both values count when a variable is set twice.
		vals = append(slices.Clone(w.b.vals[id.Name]), vals...)
		slices.Sort(vals)
		w.b.vals[id.Name] = slices.Compact(vals)
	} else {
		delete(w.b.vals, id.Name)
	}
}

// isArgs reports whether e is the argument map or a clone of it.
func (w *argWalk) isArgs(e ast.Expr) bool {
	switch e := e.(type) {
	case *ast.Ident:
		return w.b.args[e.Name]
	case *ast.ParenExpr:
		return w.isArgs(e.X)
	case *ast.CallExpr:
		return len(e.Args) == 1 && exprName(e.Fun) == "maps.Clone" && w.isArgs(e.Args[0])
	}
	return false
}

func (w *argWalk) accept(e ast.Expr) {
	switch e := e.(type) {
	case *ast.Ident:
		w.ok[e] = true
	case *ast.ParenExpr:
		w.accept(e.X)
	case *ast.CallExpr:
		for _, a := range e.Args {
			w.accept(a)
		}
	}
}

func exprName(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.SelectorExpr:
		return exprName(e.X) + "." + e.Sel.Name
	}
	return ""
}

// strings resolves e to the string values it can have, when the source says.
func (w *argWalk) strings(e ast.Expr) ([]string, bool) {
	switch e := e.(type) {
	case *ast.BasicLit:
		if e.Kind == token.STRING {
			v, err := strconv.Unquote(e.Value)
			return []string{v}, err == nil
		}
	case *ast.ParenExpr:
		return w.strings(e.X)
	case *ast.Ident, *ast.SelectorExpr:
		if v, ok := w.b.vals[exprName(e)]; ok {
			return v, true
		}
		if v, ok := w.consts[exprName(e)]; ok {
			return []string{v}, true
		}
	case *ast.CompositeLit:
		if len(e.Elts) == 0 {
			return nil, false
		}
		var out []string
		for _, el := range e.Elts {
			v, ok := w.strings(el)
			if !ok {
				return nil, false
			}
			out = append(out, v...)
		}
		return out, true
	}
	return nil, false
}

// call follows a call that gets the argument map into the function it names.
func (w *argWalk) call(n *ast.CallExpr) {
	if !slices.ContainsFunc(n.Args, w.isArgs) {
		return
	}
	switch exprName(n.Fun) {
	case "maps.Clone", "len":
		for _, a := range n.Args {
			w.accept(a)
		}
		return
	}
	var fns []*ast.FuncDecl
	switch f := n.Fun.(type) {
	case *ast.Ident:
		fns = w.funcs[f.Name]
	case *ast.SelectorExpr:
		if recv := exprName(f.X); recv == "s" { // Server's methods; anything else is another package
			fns = w.funcs[f.Sel.Name]
		}
	}
	if len(fns) == 0 {
		return // the map is still unmarked, so visit reports it
	}
	for _, a := range n.Args {
		if w.isArgs(a) {
			w.accept(a)
		}
	}
	for _, fn := range fns {
		b := argBinding{args: map[string]bool{}, vals: map[string][]string{}, site: w.b.site}
		if slices.ContainsFunc(n.Args, func(a ast.Expr) bool { _, ok := a.(*ast.BasicLit); return ok }) {
			b.site = w.fset.Position(n.Pos())
		}
		i := 0
		for _, field := range fn.Type.Params.List {
			_, variadic := field.Type.(*ast.Ellipsis)
			for _, id := range field.Names {
				rest := n.Args[min(i, len(n.Args)):]
				if !variadic && len(rest) > 1 {
					rest = rest[:1]
				}
				for _, a := range rest {
					if w.isArgs(a) {
						b.args[id.Name] = true
					}
					if v, ok := w.strings(a); ok {
						b.vals[id.Name] = append(b.vals[id.Name], v...)
					}
				}
				i++
			}
		}
		w.follow(fn, b, w.out)
	}
}

// userMCPHiddenEverywhere are arguments no schema lists, whichever tool reads them.
var userMCPHiddenEverywhere = map[string]string{
	"attachments": "base64 files from the phone app; an agent uses uploads, which stay out of its context",
}

// userMCPHiddenArgs are arguments a handler reads that its schema leaves out on
// purpose, with the reason.
var userMCPHiddenArgs = map[string]map[string]string{
	usermcp.ToolSessionsList:                  {"owner": "owner=mine is another spelling of mine"},
	usermcp.ToolSessionContinue:               {"mode": "alias of intent"},
	usermcp.ToolCaseCreate:                    {"ref": "alias of customerRef"},
	usermcp.ToolCaseCustomerUpdate:            {"text": "alias of body"},
	usermcp.ToolIssueImplement:                {"extra": "read by the handler it shares with issue_fix, and ignored here"},
	usermcp.ToolErrorInvestigate:              {"extra": "read by the handler it shares with error_fix, and ignored here"},
	usermcp.ToolIssueItemStart:                {"rawLine": "alias of item"},
	usermcp.ToolDeployTrigger:                 {"expect_sha": "alias of expectSha"},
	usermcp.ToolCommitForcePush:               {"shas": "the web API's spelling of sha, one item"},
	usermcp.ToolFilesList:                     {"path": "alias of prefix"},
	usermcp.ToolFilesDownload:                 {"object": "alias of key"},
	usermcp.ToolFilesUpload:                   {"object": "alias of key"},
	usermcp.ToolFilesDelete:                   {"object": "alias of key"},
	usermcp.ToolConfigProjectDisabled:         {"name": "alias of project"},
	usermcp.ToolConfigProjectMembersAdd:       {"name": "alias of project", "userId": "alias of id"},
	usermcp.ToolConfigProjectMembersRemove:    {"name": "alias of project", "userId": "alias of id"},
	usermcp.ToolConfigProjectTeamSet:          {"name": "alias of project"},
	usermcp.ToolConfigProjectTeamRemove:       {"name": "alias of project"},
	usermcp.ToolConfigProjectTeamMemberAdd:    {"name": "alias of project", "userId": "alias of id"},
	usermcp.ToolConfigProjectTeamMemberRemove: {"name": "alias of project", "userId": "alias of id"},
	usermcp.ToolConfigProjectMode:             {"name": "alias of project", "mode": "alias of defaultMode"},
	usermcp.ToolConfigProjectShip:             {"name": "alias of project"},
	usermcp.ToolConfigProjectSafeTeam:         {"name": "alias of project"},
	usermcp.ToolConfigChannelAdd:              {"name": "alias of project"},
}
