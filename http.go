package matterwiki

import (
	"context"
	"encoding/json"
	"html/template"
	"io"
	"net/http"
	"strings"
)

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

type viewer struct {
	Token    string
	MatterID string
	UserID   string
	Roles    []string
}

func (s *Server) guard(adminOnly bool, h func(http.ResponseWriter, *http.Request, viewer)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tok := contextToken(r)
		if tok == "" {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"code": "unauthorized", "message": "a context token is required"})
			return
		}
		v, err := s.resolveViewer(r.Context(), tok)
		if err != nil {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"code": "unauthorized", "message": "the context token is not valid"})
			return
		}
		if adminOnly && !hasRole(v.Roles, "admin") {
			writeJSON(w, http.StatusForbidden, map[string]string{"code": "forbidden", "message": "admins only"})
			return
		}
		h(w, r, v)
	}
}

// contextToken reads the viewer token from the header, a POST form field, or the
// ?context= query the core puts on every frame it opens (FramePath): a tab, matter
// action or widget frame arrives with the token only in its address.
func contextToken(r *http.Request) string {
	if tok := r.Header.Get(ContextHeader); tok != "" {
		return tok
	}
	if r.Method == http.MethodPost || r.Method == http.MethodPut || r.Method == http.MethodPatch {
		_ = r.ParseForm()
		if tok := r.PostFormValue("context"); tok != "" {
			return tok
		}
	}
	return r.URL.Query().Get("context")
}

func hasRole(roles []string, want string) bool {
	for _, r := range roles {
		if r == want {
			return true
		}
	}
	return false
}

func (s *Server) resolveViewer(ctx context.Context, tok string) (viewer, error) {
	var out struct {
		UserID   string   `json:"viewer_user_id"`
		Roles    []string `json:"roles"`
		MatterID *string  `json:"matter_id"`
	}
	if err := s.call(ctx, http.MethodPost, "/api/v1/modules/"+ID+"/context-tokens/verify", tok, nil, &out); err != nil {
		return viewer{}, err
	}
	v := viewer{Token: tok, UserID: out.UserID, Roles: out.Roles}
	if out.MatterID != nil {
		v.MatterID = *out.MatterID
	}
	return v, nil
}

func (s *Server) static(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if strings.Contains(name, "/") || strings.Contains(name, "..") {
		http.NotFound(w, r)
		return
	}
	b, err := pagesFS.ReadFile("pages/" + name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if strings.HasSuffix(name, ".css") {
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
	}
	_, _ = w.Write(b)
}

func (s *Server) render(w http.ResponseWriter, title string, body template.HTML) {
	layout, err := pagesFS.ReadFile("pages/layout.html")
	if err != nil {
		http.Error(w, "layout", http.StatusInternalServerError)
		return
	}
	t, err := template.New("layout").Parse(string(layout))
	if err != nil {
		http.Error(w, "layout", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = t.Execute(w, map[string]any{"Title": title, "Body": body})
}

func (s *Server) openapi(w http.ResponseWriter, _ *http.Request) {
	paths := map[string]any{}
	for _, rt := range s.routes() {
		if !strings.HasPrefix(rt.Path, "/api/") {
			continue
		}
		p, ok := paths[rt.Path].(map[string]any)
		if !ok {
			p = map[string]any{}
			paths[rt.Path] = p
		}
		p[strings.ToLower(rt.Method)] = map[string]any{
			"summary": rt.Summary,
			"responses": map[string]any{
				"200": map[string]any{"description": "ok"},
			},
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"openapi": "3.0.3",
		"info":    map[string]any{"title": "Matter wiki", "version": Version},
		"paths":   paths,
	})
}

func readBodyJSON(r *http.Request, dst any) error {
	defer r.Body.Close()
	b, err := io.ReadAll(io.LimitReader(r.Body, int64(maxRequestBodyBytes)))
	if err != nil {
		return err
	}
	if len(b) == zero {
		return nil
	}
	return json.Unmarshal(b, dst)
}
