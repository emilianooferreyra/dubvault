package conventions

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var routeWithMethod = regexp.MustCompile(`^(GET|HEAD|POST|PUT|PATCH|DELETE|OPTIONS) /`)

// routeViolations reports every Handle/HandleFunc call whose literal pattern
// does not start with an HTTP method (Go 1.22+ ServeMux patterns).
func routeViolations(path string, src []byte) ([]string, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, src, 0)
	if err != nil {
		return nil, err
	}
	var out []string
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) == 0 {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || (sel.Sel.Name != "Handle" && sel.Sel.Name != "HandleFunc") {
			return true
		}
		lit, ok := call.Args[0].(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		pattern, err := strconv.Unquote(lit.Value)
		if err != nil || routeWithMethod.MatchString(pattern) {
			return true
		}
		out = append(out, fmt.Sprintf(
			"%s: route %q has no HTTP method; write it as \"GET %s\" (net/http method routing, Go 1.22+). "+
				"Convention: CLAUDE.md (Stack: HTTP)", fset.Position(lit.Pos()), pattern, pattern))
		return true
	})
	return out, nil
}

func TestRoutesDeclareMethod(t *testing.T) {
	for _, f := range repoFiles(t, ".go") {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		vs, err := routeViolations(f, readRepoFile(t, f))
		if err != nil {
			t.Fatalf("parse %s: %v", f, err)
		}
		for _, v := range vs {
			t.Error(v)
		}
	}
}

func TestRouteRule(t *testing.T) {
	red := []byte(`package p
func f() { mux.HandleFunc("/items/{id}", h); mux.Handle("/healthz", h) }`)
	got, err := routeViolations("red.go", red)
	if err != nil || len(got) != 2 {
		t.Errorf("red: got %v (err %v), want 2 violations", got, err)
	}

	green := []byte(`package p
func f() { mux.HandleFunc("GET /items/{id}", h); mux.Handle("POST /me/plays", h) }`)
	got, err = routeViolations("green.go", green)
	if err != nil || len(got) != 0 {
		t.Errorf("green: got %v (err %v), want none", got, err)
	}
}
