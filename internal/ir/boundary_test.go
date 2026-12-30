package ir

import (
	"bufio"
	"bytes"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	gotoken "go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const syntaxPath = "github.com/addrummond/djnz51/internal/parse"

// Follow actual Go types through aliases and inferred variables. A token
// carries provenance and is safe to retain. Grammar nodes belong to parse.
func syntaxType(t types.Type) string {
	if t == nil {
		return ""
	}
	t = types.Unalias(t)
	if ptr, ok := t.(*types.Pointer); ok {
		t = types.Unalias(ptr.Elem())
	}
	if n, ok := t.(*types.Named); ok {
		obj := n.Obj()
		if obj.Pkg() != nil && obj.Pkg().Path() == syntaxPath {
			return obj.Name()
		}
	}
	return ""
}

func phaseViolations(file *ast.File, info *types.Info, report func(gotoken.Pos, string)) {
	for _, decl := range file.Decls {
		fn, _ := decl.(*ast.FuncDecl)
		lowering, entry := false, false
		if fn != nil {
			entry = fn.Name.Name == "readUnit"
			if fn.Recv != nil {
				recv := fn.Recv.List[0].Type
				if ptr, ok := recv.(*ast.StarExpr); ok {
					recv = ptr.X
				}
				if id, ok := recv.(*ast.Ident); ok {
					lowering = id.Name == "lowerer"
				}
			}
		}
		ast.Inspect(decl, func(node ast.Node) bool {
			switch n := node.(type) {
			case *ast.CompositeLit:
				if k := syntaxType(info.TypeOf(n)); k != "" && k != "Token" {
					report(n.Pos(), "syntax construction")
				}
			case *ast.AssignStmt:
				for _, lhs := range n.Lhs {
					if s, ok := lhs.(*ast.SelectorExpr); ok {
						if k := syntaxType(info.TypeOf(s.X)); k != "" && k != "Token" && !(entry && k == "Options") {
							report(s.Pos(), "syntax mutation")
						}
					}
				}
				for _, rhs := range n.Rhs {
					if v, ok := rhs.(*ast.StarExpr); ok {
						if k := syntaxType(info.TypeOf(v)); k != "" && k != "Token" {
							report(v.Pos(), "syntax copy")
						}
					}
				}
			case *ast.SelectorExpr:
				if obj := info.Uses[n.Sel]; obj != nil && obj.Pkg() != nil && obj.Pkg().Path() == syntaxPath {
					if _, ok := obj.(*types.Func); ok && !entry {
						switch obj.Name() {
						case "Lex", "Parse", "ParseUnit", "Unit", "Expression", "Declarator", "Statement", "Initializer", "Declaration", "TypeSpecifiers":
							report(n.Pos(), "parser entry")
						}
					}
					if lowering && obj.Name() != "Token" && obj.Name() != "Line" && obj.Name() != "Col" && obj.Name() != "File" {
						report(n.Pos(), "syntax in lowering")
					}
				}
			}
			return true
		})
	}
}

func TestPhaseBoundary(t *testing.T) {
	// Use the build's export files so aliases resolve identically in tests
	// and in the compiler, including dependencies from this module.
	cmd := exec.Command("go", "list", "-deps", "-export", "-f", "{{if .Export}}{{.ImportPath}} {{.Export}}{{end}}", ".")
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	exports := map[string]string{}
	scan := bufio.NewScanner(bytes.NewReader(out))
	for scan.Scan() {
		name, path, _ := strings.Cut(scan.Text(), " ")
		exports[name] = path
	}
	if err := scan.Err(); err != nil {
		t.Fatal(err)
	}
	fs := gotoken.NewFileSet()
	conf := types.Config{Importer: importer.ForCompiler(fs, "gc", func(path string) (io.ReadCloser, error) { return os.Open(exports[path]) })}
	var files []*ast.File
	for _, dir := range []string{".", "../parse"} {
		paths, err := filepath.Glob(dir + "/*.go")
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range paths {
			if strings.HasSuffix(path, "_test.go") {
				continue
			}
			f, err := parser.ParseFile(fs, path, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			if dir == "." {
				files = append(files, f)
				continue
			}
			for _, imp := range f.Imports {
				if msg := forbiddenParserDependency(imp.Path.Value); msg != "" {
					t.Errorf("%s: %s", path, msg)
				}
			}
		}
	}
	const negative = `package ir
 import grammar "github.com/addrummond/djnz51/internal/parse"
 type nodeAlias = grammar.Expr
 func boundaryProbe(e *nodeAlias) {
 _ = &nodeAlias{}
 duplicate:=*e
 duplicate.Left=e
 _,_=grammar.Parse("","")
 }
 func(p *lowerer) badLower(v *grammar.Expr){_ = v.At.Text}
 `
	fixture, err := parser.ParseFile(fs, "negative.go", negative, 0)
	if err != nil {
		t.Fatal(err)
	}
	info := &types.Info{Types: map[ast.Expr]types.TypeAndValue{}, Uses: map[*ast.Ident]types.Object{}}
	if _, err := conf.Check("github.com/addrummond/djnz51/internal/ir", fs, append(files, fixture), info); err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		phaseViolations(f, info, func(pos gotoken.Pos, reason string) { t.Errorf("%s: %s", fs.Position(pos), reason) })
	}
	seen := map[string]bool{}
	phaseViolations(fixture, info, func(_ gotoken.Pos, msg string) { seen[msg] = true })
	for _, msg := range []string{"syntax construction", "syntax mutation", "syntax copy", "parser entry", "syntax in lowering"} {
		if !seen[msg] {
			t.Errorf("guard missed %s", msg)
		}
	}
	if forbiddenParserDependency(`"github.com/addrummond/djnz51/internal/ir"`) == "" {
		t.Fatal("reverse import accepted")
	}
}

func forbiddenParserDependency(path string) string {
	if strings.Contains(path, "/internal/") && !strings.HasSuffix(path, `/internal/literal"`) {
		return fmt.Sprintf("parser depends on %s", path)
	}
	return ""
}

func TestPlanTypes(t *testing.T) {
	checking := false
	seen := map[reflect.Type]bool{}
	var visit func(reflect.Type, string)
	visit = func(typ reflect.Type, path string) {
		if seen[typ] {
			return
		}
		seen[typ] = true
		if checking {
			switch typ {
			case reflect.TypeFor[addressPlan](), reflect.TypeFor[Program](), reflect.TypeFor[Func](), reflect.TypeFor[callbackGraph]():
				t.Errorf("%s retains emission state %s", path, typ)
				return
			}
		} else if typ.PkgPath() == syntaxPath && typ.Name() != "Token" {
			t.Errorf("%s retains %s", path, typ)
			return
		}
		switch typ.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Array:
			visit(typ.Elem(), path)
		case reflect.Map:
			visit(typ.Key(), path)
			visit(typ.Elem(), path)
		case reflect.Struct:
			for i := range typ.NumField() {
				f := typ.Field(i)
				visit(f.Type, path+"."+f.Name)
			}
		}
	}
	visit(reflect.TypeFor[checkedModule](), "module")
	visit(reflect.TypeFor[lowerer](), "lowerer")
	clear(seen)
	checking = true
	visit(reflect.TypeFor[frontend](), "checker")
}
