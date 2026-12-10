package matterwiki

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

type apiOp struct {
	OperationID string `json:"operationId"`
	Summary     string `json:"summary"`
}

// Every operation the module serves becomes an agent tool named after its operationId,
// so each one needs a unique operationId and a summary, and every /api/ route needs an
// operation.
func TestOpenAPIListsEveryAPIRoute(t *testing.T) {
	s := New(Config{})
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/openapi.json", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("openapi.json: %d", w.Code)
	}
	var doc struct {
		Servers []map[string]string         `json:"servers"`
		Paths   map[string]map[string]apiOp `json:"paths"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Servers) != 1 || doc.Servers[0]["url"] != Prefix {
		t.Fatalf("servers: %v", doc.Servers)
	}
	seen := map[string]string{}
	for p, methods := range doc.Paths {
		for m, op := range methods {
			if op.OperationID == "" || op.Summary == "" {
				t.Errorf("%s %s lacks an operationId or a summary", m, p)
			}
			if prev, dup := seen[op.OperationID]; dup {
				t.Errorf("operationId %s is on %s and %s %s", op.OperationID, prev, m, p)
			}
			seen[op.OperationID] = m + " " + p
		}
	}
	want := func(method, path string) {
		if _, ok := doc.Paths[path][strings.ToLower(method)]; !ok {
			t.Errorf("%s %s is registered but not in openapi.json", method, path)
		}
	}
	for _, rt := range s.routes() {
		if strings.HasPrefix(rt.Path, "/api/") && !docRoute(rt.Path) {
			want(rt.Method, rt.Path)
		}
	}
	// A route registered with a literal pattern outside routes() must be listed too.
	for _, pat := range literalPatterns(t) {
		method, path, _ := strings.Cut(pat, " ")
		if strings.HasPrefix(path, "/api/") && !docRoute(path) {
			want(method, path)
		}
	}
}

// literalPatterns reads every HandleFunc and Handle pattern written as a string literal
// in the module's Go files. The rest come from routes().
func literalPatterns(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	fs := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(fs, name, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) == 0 {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || (sel.Sel.Name != "HandleFunc" && sel.Sel.Name != "Handle") {
				return true
			}
			if lit, ok := call.Args[0].(*ast.BasicLit); ok && lit.Kind == token.STRING {
				s, err := strconv.Unquote(lit.Value)
				if err != nil {
					t.Fatal(err)
				}
				out = append(out, s)
			}
			return true
		})
	}
	return out
}

// Every /api/ route but the document refuses a call without a context token.
func TestAPIRefusesWithoutContextToken(t *testing.T) {
	s := New(Config{})
	h := s.Handler()
	for _, rt := range s.routes() {
		if !strings.HasPrefix(rt.Path, "/api/") || docRoute(rt.Path) {
			continue
		}
		path := strings.NewReplacer("{matter_id}", "m1", "{file_id}", "f1", "{page}", "1").Replace(rt.Path)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(rt.Method, path, nil))
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s %s without a token: %d %s", rt.Method, path, w.Code, w.Body.String())
		}
	}
}
