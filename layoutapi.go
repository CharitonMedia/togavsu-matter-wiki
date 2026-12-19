package matterwiki

import (
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/CharitonMedia/togavsu/pkg/modulekit"
)

// Agent endpoints for screen layouts (PRD 8.6). Each layout action on a screen (the
// setup bar and the Customize buttons) is also a JSON call under /api/layouts/, so an
// agent can read and change a person's arrangement of a matter-wiki screen as that
// person. The module checks the page is one it declares, then passes the call to the
// core with the viewer's context token; the core keeps the layout and decides who may
// do what (only admins set a role's starting layout).

// layoutRoutes are the layout endpoints; routes() lists them so openapi.json does.
func (s *Server) layoutRoutes() []route {
	return []route{
		{Method: "GET", Path: "/api/layouts/{page}", OperationID: "getLayout", Summary: "Read the viewer's arrangement of a screen: its panels in order, saved setups and Reset choices", h: s.layoutGetAPI},
		{Method: "POST", Path: "/api/layouts/{page}/panels/{panel}/{op}", Idempotent: true, OperationID: "changeLayoutPanel", Summary: "Move, hide or show one panel of a screen (op is hide, show, up, down, side or main; body {\"past\": panel id} names the shown panel to move past)", Body: []bodyField{{"past", "string", "The shown panel to move past; left out, the next shown panel of the column"}}, h: s.layoutPanelAPI},
		{Method: "POST", Path: "/api/layouts/{page}/setups", Idempotent: true, OperationID: "saveLayoutSetup", Summary: "Save the viewer's arrangement of a screen as a named setup (body {\"name\", \"default\"})", Body: []bodyField{{"name", "string", "The setup's name"}, {"default", "boolean", "Make it the viewer's default for the screen"}}, h: s.layoutSaveAPI},
		{Method: "POST", Path: "/api/layouts/{page}/setups/{setup_id}/apply", Idempotent: true, OperationID: "applyLayoutSetup", Summary: "Open one of the viewer's saved setups of a screen", h: s.layoutSetupAPI("apply")},
		{Method: "POST", Path: "/api/layouts/{page}/setups/{setup_id}/default", Idempotent: true, OperationID: "defaultLayoutSetup", Summary: "Make a saved setup the viewer's default for a screen and open it", h: s.layoutSetupAPI("default")},
		{Method: "POST", Path: "/api/layouts/{page}/setups/{setup_id}/rename", Idempotent: true, OperationID: "renameLayoutSetup", Summary: "Rename one of the viewer's saved setups of a screen (body {\"name\"})", Body: []bodyField{{"name", "string", "The new name"}}, h: s.layoutSetupAPI("rename")},
		{Method: "POST", Path: "/api/layouts/{page}/setups/{setup_id}/overwrite", Idempotent: true, OperationID: "overwriteLayoutSetup", Summary: "Replace a saved setup with the viewer's arrangement of a screen", h: s.layoutSetupAPI("overwrite")},
		{Method: "DELETE", Path: "/api/layouts/{page}/setups/{setup_id}", Idempotent: true, OperationID: "deleteLayoutSetup", Summary: "Delete one of the viewer's saved setups of a screen", h: s.layoutSetupAPI("delete")},
		{Method: "POST", Path: "/api/layouts/{page}/reset", Idempotent: true, OperationID: "resetLayout", Summary: "Reset a screen to a setup (body {\"setup_id\"}), or with no setup to the viewer's default, else the standard layout", Body: []bodyField{{"setup_id", "string", "The Reset choice to open; left out, the viewer's default, else the standard layout"}}, h: s.layoutResetAPI},
		{Method: "POST", Path: "/api/layouts/{page}/role-layout", Idempotent: true, OperationID: "setRoleLayout", Summary: "Make the viewer's arrangement of a screen the starting layout for a role (body {\"role\"}; admins only, the core decides)", Body: []bodyField{{"role", "string", "The role that starts from this layout, such as staff"}}, h: s.layoutRoleAPI},
	}
}

// layoutClientFor is the layout client for one agent call: it passes the caller's
// Idempotency-Key on to the core, so a retried call is not made twice.
func (s *Server) layoutClientFor(r *http.Request) modulekit.LayoutClient {
	lc := s.layoutClient()
	key := r.Header.Get(idempotencyHeader)
	if key == "" {
		return lc
	}
	base := lc.HTTP
	if base == nil {
		base = http.DefaultClient
	}
	c := *base
	c.Transport = keyTransport{next: c.Transport, key: key}
	lc.HTTP = &c
	return lc
}

// idempotencyHeader is the header that makes a write safe to retry.
const idempotencyHeader = "Idempotency-Key"

// keyTransport adds one Idempotency-Key to the requests it sends.
type keyTransport struct {
	next http.RoundTripper
	key  string
}

func (t keyTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	next := t.next
	if next == nil {
		next = http.DefaultTransport
	}
	r = r.Clone(r.Context())
	r.Header.Set(idempotencyHeader, t.key)
	return next.RoundTrip(r)
}

// layoutPanelOps are the panel changes a call may name.
var layoutPanelOps = map[string]bool{modulekit.PanelHide: true, modulekit.PanelShow: true, modulekit.PanelUp: true,
	modulekit.PanelDown: true, modulekit.PanelSide: true, modulekit.PanelMain: true}

// layoutReady answers "not available" when the module has no core address or token, so
// a layout call never reaches the core half set up. A call with no context token is
// left to guard, which answers 401 as on every other endpoint.
func (s *Server) layoutReady(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if contextToken(r) != "" && (strings.TrimSpace(s.c.Core) == "" || strings.TrimSpace(s.c.Token) == "") {
			writeJSON(w, http.StatusBadGateway, map[string]string{"code": "unavailable", "message": "screen layouts are not available right now"})
			return
		}
		h(w, r)
	}
}

// layoutPage is the {page} of a layout call when the manifest declares it; it answers
// 404 for any other page.
func layoutPage(w http.ResponseWriter, r *http.Request) (string, bool) {
	page := r.PathValue("page")
	if _, ok := declaredPage(page); !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"code": "not_found", "message": "that screen has no layout"})
		return "", false
	}
	return page, true
}

// layoutBody reads a layout call's optional JSON body into dst.
func layoutBody(w http.ResponseWriter, r *http.Request, dst any) bool {
	if err := readBodyJSON(r, dst); err != nil && !errors.Is(err, io.EOF) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"code": "invalid_input", "message": "the body is not valid JSON"})
		return false
	}
	return true
}

// layoutAnswer ends a layout call: the arrangement as the core answered it, or the core's
// refusal in this module's problem shape.
func layoutAnswer(w http.ResponseWriter, a modulekit.LayoutArrangement, err error) {
	if err != nil {
		status, code, message := layoutProblem(err)
		writeJSON(w, status, map[string]string{"code": code, "message": message})
		return
	}
	if a.Page == "" {
		// The core made the change but answered no arrangement (a token without
		// layouts:read); pass on what it said.
		writeJSON(w, http.StatusOK, map[string]bool{"acknowledged": true})
		return
	}
	writeJSON(w, http.StatusOK, a)
}

// layoutProblem maps the core's problem code for a layout call to this module's status,
// code and message.
func layoutProblem(err error) (int, string, string) {
	switch modulekit.Code(err) {
	case "validation", "validation_failed", "invalid_input":
		return http.StatusBadRequest, "invalid_input", "the core refused the layout change as not valid"
	case "unauthenticated", "unauthorized":
		return http.StatusUnauthorized, "unauthorized", "the context token is not valid"
	case "forbidden":
		return http.StatusForbidden, "forbidden", "the core does not let this viewer make that layout change"
	case "scope_denied":
		return http.StatusForbidden, "scope_denied", "the module lacks the layout permission this call needs"
	case "not_found":
		return http.StatusNotFound, "not_found", "that screen, panel or setup was not found"
	case "layout_limit":
		return http.StatusConflict, "layout_limit", "this screen already has as many saved setups as a person may keep"
	case "conflict":
		return http.StatusConflict, "conflict", "the viewer already has a saved setup of this screen with that name"
	case "idempotency_conflict":
		return http.StatusConflict, "idempotency_conflict", "that Idempotency-Key was already used for a different layout call"
	default:
		return http.StatusBadGateway, "unavailable", "could not reach the core's screen layouts"
	}
}

func (s *Server) layoutGetAPI(w http.ResponseWriter, r *http.Request, v viewer) {
	page, ok := layoutPage(w, r)
	if !ok {
		return
	}
	a, err := s.layoutClientFor(r).Arrangement(r.Context(), v.Token, page)
	layoutAnswer(w, a, err)
}

func (s *Server) layoutPanelAPI(w http.ResponseWriter, r *http.Request, v viewer) {
	page, ok := layoutPage(w, r)
	if !ok {
		return
	}
	op := r.PathValue("op")
	if !layoutPanelOps[op] {
		writeJSON(w, http.StatusBadRequest, map[string]string{"code": "invalid_input", "message": "op is hide, show, up, down, side or main"})
		return
	}
	var body struct {
		Past string `json:"past"`
	}
	if !layoutBody(w, r, &body) {
		return
	}
	a, err := s.layoutClientFor(r).PanelOp(r.Context(), v.Token, page, r.PathValue("panel"), op, body.Past)
	layoutAnswer(w, a, err)
}

func (s *Server) layoutSaveAPI(w http.ResponseWriter, r *http.Request, v viewer) {
	page, ok := layoutPage(w, r)
	if !ok {
		return
	}
	var body struct {
		Name    string `json:"name"`
		Default bool   `json:"default"`
	}
	if !layoutBody(w, r, &body) {
		return
	}
	a, err := s.layoutClientFor(r).SaveSetup(r.Context(), v.Token, page, strings.TrimSpace(body.Name), body.Default)
	layoutAnswer(w, a, err)
}

// layoutSetupAPI handles the calls on one saved setup: apply, default, rename, overwrite
// and delete.
func (s *Server) layoutSetupAPI(action string) func(http.ResponseWriter, *http.Request, viewer) {
	return func(w http.ResponseWriter, r *http.Request, v viewer) {
		page, ok := layoutPage(w, r)
		if !ok {
			return
		}
		lc, setup := s.layoutClientFor(r), modulekit.ID(r.PathValue("setup_id"))
		var a modulekit.LayoutArrangement
		var err error
		switch action {
		case "apply":
			a, err = lc.ApplySetup(r.Context(), v.Token, page, setup)
		case "default":
			a, err = lc.DefaultSetup(r.Context(), v.Token, page, setup)
		case "overwrite":
			a, err = lc.OverwriteSetup(r.Context(), v.Token, page, setup)
		case "delete":
			a, err = lc.DeleteSetup(r.Context(), v.Token, page, setup)
		case "rename":
			var body struct {
				Name string `json:"name"`
			}
			if !layoutBody(w, r, &body) {
				return
			}
			a, err = lc.RenameSetup(r.Context(), v.Token, page, strings.TrimSpace(body.Name), setup)
		}
		layoutAnswer(w, a, err)
	}
}

func (s *Server) layoutResetAPI(w http.ResponseWriter, r *http.Request, v viewer) {
	page, ok := layoutPage(w, r)
	if !ok {
		return
	}
	var body struct {
		SetupID string `json:"setup_id"`
	}
	if !layoutBody(w, r, &body) {
		return
	}
	a, err := s.layoutClientFor(r).Reset(r.Context(), v.Token, page, modulekit.ID(body.SetupID))
	layoutAnswer(w, a, err)
}

func (s *Server) layoutRoleAPI(w http.ResponseWriter, r *http.Request, v viewer) {
	page, ok := layoutPage(w, r)
	if !ok {
		return
	}
	var body struct {
		Role string `json:"role"`
	}
	if !layoutBody(w, r, &body) {
		return
	}
	a, err := s.layoutClientFor(r).SetRoleLayout(r.Context(), v.Token, page, body.Role)
	layoutAnswer(w, a, err)
}
