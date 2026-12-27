package matterwiki

import (
	"context"
	"encoding/json"
	"errors"
	"html/template"
	"io"
	"net/http"
	"regexp"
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
			if !tokenRefused(err) {
				// The core could not be reached or failed while checking the token:
				// the caller's token may be fine, so this is an outage, not a sign-in.
				writeJSON(w, http.StatusBadGateway, map[string]string{"code": "unavailable", "message": "could not reach the core to check the context token"})
				return
			}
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

// firmMember is true for a person on the firm's side: an attorney, a staff member or
// an admin. They all get the same work tools; only settings stay with admins.
func firmMember(roles []string) bool {
	return hasRole(roles, "attorney") || hasRole(roles, "staff") || hasRole(roles, "admin")
}

// tokenRefused says whether a context-token check failed because the core refused the
// token (a 4xx answer), as opposed to a core that could not be reached or failed (a
// transport error or a 5xx answer).
func tokenRefused(err error) bool {
	var ce *coreError
	return errors.As(err, &ce) && ce.Status >= http.StatusBadRequest && ce.Status < http.StatusInternalServerError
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
	s.renderPage(w, title, body, false)
}

// renderScreen draws a screen whose panels the viewer arranges; it links the core's
// stylesheet, which styles the setup bar and Customize buttons.
func (s *Server) renderScreen(w http.ResponseWriter, title string, body template.HTML) {
	s.renderPage(w, title, body, true)
}

func (s *Server) renderPage(w http.ResponseWriter, title string, body template.HTML, screen bool) {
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
	// Prefix is the module's own asset base: the core serves the module under it, so
	// every view's stylesheet is fetched from the module, never from a bare root.
	_ = t.Execute(w, map[string]any{"Title": title, "Body": body, "Screen": screen, "Prefix": Prefix})
}

// pathParams are the {name} parts of a route's path.
var pathParams = regexp.MustCompile(`\{([a-z_]+)\}`)

// openapi describes the agent endpoints. The core turns every operation into an agent
// tool named after its operationId.
func (s *Server) openapi(w http.ResponseWriter, _ *http.Request) {
	problem := map[string]any{"description": "A problem", "content": map[string]any{"application/json": map[string]any{
		"schema": map[string]any{"$ref": "#/components/schemas/Problem"}}}}
	paths := map[string]any{}
	for _, rt := range s.routes() {
		if !strings.HasPrefix(rt.Path, "/api/") || docRoute(rt.Path) {
			continue
		}
		p, ok := paths[rt.Path].(map[string]any)
		if !ok {
			p = map[string]any{}
			paths[rt.Path] = p
		}
		params := []any{}
		for _, m := range pathParams.FindAllStringSubmatch(rt.Path, -1) {
			params = append(params, map[string]any{"name": m[one], "in": "path", "required": true, "schema": map[string]any{"type": "string"}})
		}
		for _, q := range rt.Query {
			params = append(params, map[string]any{"name": q.Name, "in": "query", "required": false, "description": q.About,
				"schema": map[string]any{"type": "string"}})
		}
		if rt.Idempotent {
			params = append(params, map[string]any{"name": idempotencyHeader, "in": "header", "required": false,
				"description": "Makes the call safe to retry: the core makes a call with the same key once", "schema": map[string]any{"type": "string"}})
		}
		ok200 := "200"
		if rt.Created {
			ok200 = "201"
		}
		op := map[string]any{
			"operationId": rt.OperationID,
			"summary":     rt.Summary,
			"responses": map[string]any{
				ok200: map[string]any{"description": "OK", "content": map[string]any{"application/json": map[string]any{
					"schema": map[string]any{"type": "object"}}}},
				"default": problem,
			},
		}
		if len(params) > 0 {
			op["parameters"] = params
		}
		if len(rt.Body) > 0 {
			props := map[string]any{}
			for _, f := range rt.Body {
				props[f.Name] = map[string]any{"type": f.Type, "description": f.About}
			}
			op["requestBody"] = map[string]any{"required": false, "content": map[string]any{"application/json": map[string]any{
				"schema": map[string]any{"type": "object", "properties": props}}}}
		}
		p[strings.ToLower(rt.Method)] = op
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"openapi": "3.0.3",
		"info": map[string]any{"title": "Matter wiki", "version": Version,
			"description": "Agent API of the matter-wiki Togavsu module, served by the core under /m/matter-wiki/api/. Every call carries the viewer's X-Togavsu-Context-Token, and the module acts only as that viewer can."},
		"servers":  []map[string]string{{"url": Prefix}},
		"security": []map[string]any{{"contextToken": []string{}}},
		"paths":    paths,
		"components": map[string]any{
			"securitySchemes": map[string]any{"contextToken": map[string]any{"type": "apiKey", "in": "header", "name": ContextHeader}},
			"schemas": map[string]any{"Problem": map[string]any{"type": "object", "properties": map[string]any{
				"code": map[string]any{"type": "string"}, "message": map[string]any{"type": "string"}}}},
		},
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
