package matterwiki

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/CharitonMedia/togavsu/pkg/modulekit"
)

// layoutCore is a fake core for the layout tests: it verifies context tokens as a staff
// user, answers the matter and file reads the action pages make, and keeps one
// arrangement per page, starting from the manifest's order and changing it on panel
// posts the way the core does.
type layoutCore struct {
	mu    sync.Mutex
	pages map[string]*modulekit.LayoutArrangement
	calls []string
}

func (c *layoutCore) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls = append(c.calls, r.Method+" "+r.URL.Path+" "+r.Header.Get("Authorization")+" "+r.Header.Get(modulekit.ContextHeader))
	switch {
	case r.URL.Path == "/api/v1/modules/"+ID+"/context-tokens/verify":
		writeJSON(w, http.StatusOK, map[string]any{"viewer_user_id": "user-staff", "roles": []string{"staff"}})
		return
	case strings.HasPrefix(r.URL.Path, "/api/v1/matters/"):
		writeJSON(w, http.StatusOK, map[string]any{"id": "m-1"})
		return
	case r.URL.Path == "/api/v1/files":
		writeJSON(w, http.StatusOK, map[string]any{"data": []any{}})
		return
	}
	rest, ok := strings.CutPrefix(r.URL.Path, "/api/v1/modules/"+ID+"/layout-pages/")
	if !ok || r.Header.Get(modulekit.ContextHeader) == "" {
		writeJSON(w, http.StatusNotFound, map[string]any{"code": "not_found", "message": "not found"})
		return
	}
	parts := strings.Split(rest, "/")
	a := c.pages[parts[0]]
	if a == nil {
		d := declaredLayout(parts[0])
		a = &d
		c.pages[parts[0]] = a
	}
	if len(parts) == len([]string{"page", "panels", "id", "op"}) && parts[1] == "panels" {
		var body struct {
			Past string `json:"past"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		at := slices.IndexFunc(a.Panels, func(p modulekit.LayoutPanel) bool { return p.ID == parts[2] })
		past := slices.IndexFunc(a.Panels, func(p modulekit.LayoutPanel) bool { return p.ID == body.Past })
		switch parts[3] {
		case modulekit.PanelHide:
			a.Panels[at].Hidden = true
		case modulekit.PanelShow:
			a.Panels[at].Hidden = false
		case modulekit.PanelSide, modulekit.PanelMain:
			a.Panels[at].Side = parts[3] == modulekit.PanelSide
		case modulekit.PanelUp, modulekit.PanelDown:
			a.Panels[at], a.Panels[past] = a.Panels[past], a.Panels[at]
		}
	}
	writeJSON(w, http.StatusOK, a)
}

// newLayoutCore starts the fake core and a server that calls it; modTok is the module's
// core token and ctx the viewer's context token, both made at run time.
func newLayoutCore(t *testing.T) (c *layoutCore, s *Server, modTok, ctx string) {
	t.Helper()
	c = &layoutCore{pages: map[string]*modulekit.LayoutArrangement{}}
	srv := httptest.NewServer(c)
	t.Cleanup(srv.Close)
	modTok, ctx = testToken(t), testToken(t)
	return c, New(Config{Core: srv.URL, Token: modTok}), modTok, ctx
}

var panelIDs = regexp.MustCompile(`<section class="card panel" id="panel-([a-z-]+)">`)

func panels(body string) []string {
	var ids []string
	for _, m := range panelIDs.FindAllStringSubmatch(body, -1) {
		ids = append(ids, m[one])
	}
	return ids
}

func declaredIDs(page string) []string {
	var ids []string
	for _, side := range []bool{false, true} {
		for _, p := range declaredLayout(page).Panels {
			if p.Side == side && !p.Hidden {
				ids = append(ids, p.ID)
			}
		}
	}
	return ids
}

// drawn draws page with a stub body per panel, the way each screen calls draw.
func drawn(s *Server, r *http.Request, page string) string {
	var b strings.Builder
	s.layout(r, viewer{Token: contextToken(r)}, page).draw(&b, func(panel string) string { return "<p>" + panel + "</p>" })
	return b.String()
}

// Every screen is declared with at least two panels and draws them in the declared
// order with the setup bar; the action pages do so through their real handlers.
func TestScreensDrawDeclaredOrder(t *testing.T) {
	_, s, _, ctx := newLayoutCore(t)
	for _, page := range []string{"wiki", "source", "rebuild", "rebuild-one", "export"} {
		if len(declaredLayout(page).Panels) < two {
			t.Fatalf("%s: the manifest declares %d panels", page, len(declaredLayout(page).Panels))
		}
		html := drawn(s, httptest.NewRequest(http.MethodGet, "/matter?context="+ctx, nil), page)
		if got := panels(html); !slices.Equal(got, declaredIDs(page)) || !strings.Contains(html, `id="page-setups"`) {
			t.Fatalf("%s drew %v, want %v with the setup bar", page, got, declaredIDs(page))
		}
	}
	h := s.Handler()
	for path, page := range map[string]string{"/matter/rebuild": "rebuild", "/matter/rebuild-one": "rebuild-one", "/matter/export": "export"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path+"?matter_id=m-1&context="+ctx, nil))
		body := w.Body.String()
		if w.Code != http.StatusOK || !slices.Equal(panels(body), declaredIDs(page)) || !strings.Contains(body, `href="/ui/static/app.css"`) || !strings.Contains(body, `action="/m/matter-wiki/layout/reset"`) {
			t.Fatalf("%s: %d %v (stylesheet linked %t)", path, w.Code, panels(body), strings.Contains(body, `href="/ui/static/app.css"`))
		}
	}
}

// A Customize post goes through the module to the core as the viewer, and the screen
// then draws the new order; Hide takes a panel off the screen.
func TestLayoutFormRoundTrip(t *testing.T) {
	c, s, modTok, ctx := newLayoutCore(t)
	h := s.Handler()
	post := func(f url.Values) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/layout/panel", strings.NewReader(f.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	screen := func() []string {
		return panels(drawn(s, httptest.NewRequest(http.MethodGet, "/matter?context="+ctx, nil), "wiki"))
	}
	if got := screen(); !slices.Equal(got, []string{"actions", "filters", "status", "pages"}) {
		t.Fatalf("before: %v", got)
	}
	back := "/m/matter-wiki/matter?context=" + ctx
	w := post(url.Values{"context": {ctx}, "page": {"wiki"}, "back": {back}, "panel": {"pages"}, "op": {"up"}, "past": {"status"}, "edit": {"1"}})
	if loc := w.Header().Get("Location"); w.Code != http.StatusSeeOther || !strings.HasPrefix(loc, "/m/matter-wiki/matter?") || !strings.Contains(loc, "edit=1") {
		t.Fatalf("panel post: %d, back to the screen in Customize %t", w.Code, strings.HasPrefix(loc, "/m/matter-wiki/matter?") && strings.Contains(loc, "edit=1"))
	}
	if last := c.calls[len(c.calls)-1]; last != "POST /api/v1/modules/matter-wiki/layout-pages/wiki/panels/pages/up Bearer "+modTok+" "+ctx {
		t.Fatalf("core call: %s (module token sent %t, context sent %t)", strings.Fields(last)[one], strings.Contains(last, modTok), strings.HasSuffix(last, ctx))
	}
	if got := screen(); !slices.Equal(got, []string{"actions", "filters", "pages", "status"}) {
		t.Fatalf("after move: %v", got)
	}
	post(url.Values{"context": {ctx}, "page": {"wiki"}, "back": {back}, "panel": {"filters"}, "op": {"hide"}})
	if got := screen(); !slices.Equal(got, []string{"actions", "pages", "status"}) {
		t.Fatalf("after hide: %v", got)
	}
	n := len(c.calls)
	if w := post(url.Values{"page": {"wiki"}, "panel": {"actions"}, "op": {"hide"}}); w.Code != http.StatusUnauthorized || len(c.calls) != n {
		t.Fatalf("no context: %d, %d core calls", w.Code, len(c.calls)-n)
	}
}

// With no core to answer, each screen still draws in the declared order, without the
// setup bar or Customize buttons.
func TestScreensFallBackWithNoCore(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close()
	s := New(Config{Core: srv.URL, Token: testToken(t)})
	ctx := testToken(t)
	for _, page := range []string{"wiki", "source", "rebuild", "rebuild-one", "export"} {
		html := drawn(s, httptest.NewRequest(http.MethodGet, "/matter?context="+ctx+"&edit=1", nil), page)
		if got := panels(html); !slices.Equal(got, declaredIDs(page)) || strings.Contains(html, "page-setups") || strings.Contains(html, "panel-ops") {
			t.Fatalf("%s fallback drew %v", page, got)
		}
	}
}
