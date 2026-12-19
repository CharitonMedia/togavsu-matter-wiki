package matterwiki

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/CharitonMedia/togavsu/pkg/modulekit"
)

// A duplicate setup name on save and on rename is the core's conflict; the module
// answers it as 409 conflict, not as an outage.
func TestLayoutAPIConflictOnSaveAndRename(t *testing.T) {
	core := &apiCore{status: http.StatusConflict, body: `{"code":"conflict","message":"you already have a setup with that name"}`}
	srv := httptest.NewServer(core)
	defer srv.Close()
	h := New(Config{Core: srv.URL, Token: testToken(t)}).Handler()
	ctxTok := testToken(t)
	for _, path := range []string{"/api/layouts/wiki/setups", "/api/layouts/wiki/setups/s-1/rename"} {
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"name":"Daily"}`))
		r.Header.Set(ContextHeader, ctxTok)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var p map[string]string
		_ = json.Unmarshal(w.Body.Bytes(), &p)
		if w.Code != http.StatusConflict || p["code"] != "conflict" {
			t.Errorf("POST %s: %d %s", path, w.Code, w.Body.String())
		}
	}
}

// The caller's Idempotency-Key reaches the core on a layout write, and openapi.json lists
// the header on every layout write.
func TestLayoutAPIPassesIdempotencyKey(t *testing.T) {
	core := &apiCore{status: http.StatusOK, body: `{"acknowledged":true}`}
	srv := httptest.NewServer(core)
	defer srv.Close()
	s := New(Config{Core: srv.URL, Token: testToken(t)})
	h := s.Handler()
	key := testToken(t)
	r := httptest.NewRequest(http.MethodPost, "/api/layouts/wiki/panels/pages/up", strings.NewReader(`{"past":"status"}`))
	r.Header.Set(ContextHeader, testToken(t))
	r.Header.Set(idempotencyHeader, key)
	h.ServeHTTP(httptest.NewRecorder(), r)
	if got, _ := core.last(); got.Key != key {
		t.Fatalf("the core got Idempotency-Key %t", got.Key == key)
	}
	r = httptest.NewRequest(http.MethodGet, "/api/layouts/wiki", nil)
	r.Header.Set(ContextHeader, testToken(t))
	h.ServeHTTP(httptest.NewRecorder(), r)
	if got, _ := core.last(); got.Key != "" {
		t.Fatal("a call without a key sent one to the core")
	}

	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/openapi.json", nil))
	var doc struct {
		Paths map[string]map[string]struct {
			Parameters []struct {
				Name, In string
				Required bool
			} `json:"parameters"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	for _, rt := range s.layoutRoutes() {
		if rt.Method == http.MethodGet {
			continue
		}
		op := doc.Paths[rt.Path][strings.ToLower(rt.Method)]
		if !slices.ContainsFunc(op.Parameters, func(p struct {
			Name, In string
			Required bool
		}) bool {
			return p.Name == idempotencyHeader && p.In == "header" && !p.Required
		}) {
			t.Errorf("%s %s does not list an optional Idempotency-Key header", rt.Method, rt.Path)
		}
	}
}

// When the core can't be reached, or fails, while checking the context token, the
// caller gets 502 unavailable; only the core's refusal of the token is 401.
func TestTokenCheckOutageIsNotUnauthorized(t *testing.T) {
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"code": "internal"})
	}))
	defer failing.Close()
	refusing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"code": "unauthenticated"})
	}))
	defer refusing.Close()
	for _, tc := range []struct {
		name, core string
		want       int
	}{{"unreachable", gone.URL, http.StatusBadGateway}, {"failing", failing.URL, http.StatusBadGateway}, {"refusing", refusing.URL, http.StatusUnauthorized}} {
		h := New(Config{Core: tc.core, Token: testToken(t)}).Handler()
		for _, path := range []string{"/api/layouts/wiki", "/api/matters/m-1/wiki"} {
			r := httptest.NewRequest(http.MethodGet, path, nil)
			r.Header.Set(ContextHeader, testToken(t))
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tc.want {
				t.Errorf("%s core, %s: %d %s", tc.name, path, w.Code, w.Body.String())
			}
		}
	}
}

// A core that takes the layout read and never answers does not hold the screen: it
// draws in the manifest's order, without the setup bar, within the wait.
func TestScreenDrawsWhenLayoutStalls(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)
	s := New(Config{Core: srv.URL, Token: testToken(t)})
	start := time.Now()
	html := drawn(s, httptest.NewRequest(http.MethodGet, "/matter?context="+testToken(t), nil), "wiki")
	took := time.Since(start)
	if got := panels(html); !slices.Equal(got, declaredIDs("wiki")) || strings.Contains(html, "page-setups") {
		t.Fatalf("stalled core drew %v", got)
	}
	if took > layoutWait+layoutWait/time.Duration(two) {
		t.Fatalf("the screen waited %s for a stalled core; the wait is %s", took, layoutWait)
	}
}

// The screen, the layout read and the layout forms all act as the one viewer guard
// verified: a header token wins over a different query token, a header-only screen
// gives the kit that token, and a form whose context field differs is refused.
func TestOneViewerTokenPerRequest(t *testing.T) {
	c, s, _, header := newLayoutCore(t)
	h := s.Handler()
	query := testToken(t)

	r := httptest.NewRequest(http.MethodGet, "/matter/rebuild?matter_id=m-1&context="+query, nil)
	r.Header.Set(ContextHeader, header)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	body := w.Body.String()
	if w.Code != http.StatusOK || strings.Contains(body, query) || !strings.Contains(body, `name="context" value="`+header+`"`) {
		t.Fatalf("conflicting tokens: %d, the query token drawn %t, the verified token drawn %t", w.Code, strings.Contains(body, query), strings.Contains(body, header))
	}
	for _, call := range c.calls {
		if strings.Contains(call, query) {
			t.Fatal("the query token reached the core although the header token was verified")
		}
	}

	r = httptest.NewRequest(http.MethodGet, "/matter/rebuild?matter_id=m-1", nil)
	r.Header.Set(ContextHeader, header)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if body = w.Body.String(); !strings.Contains(body, `id="page-setups"`) || !strings.Contains(body, url.Values{"context": {header}}.Encode()) {
		t.Fatalf("header-only screen: setup bar %t, back address carries the verified token %t", strings.Contains(body, `id="page-setups"`), strings.Contains(body, url.Values{"context": {header}}.Encode()))
	}

	post := func(f url.Values) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/layout/panel", strings.NewReader(f.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set(ContextHeader, header)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	n := len(c.calls)
	if w := post(url.Values{"context": {query}, "page": {"wiki"}, "back": {"/m/matter-wiki/matter"}, "panel": {"pages"}, "op": {"hide"}}); w.Code != http.StatusUnauthorized {
		t.Fatalf("form with a different context: %d", w.Code)
	}
	for _, call := range c.calls[n:] {
		if strings.Contains(call, "/layout-pages/") {
			t.Fatal("a refused form changed a layout")
		}
	}
	if w := post(url.Values{"page": {"wiki"}, "back": {"/m/matter-wiki/matter"}, "panel": {"pages"}, "op": {"hide"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("header-only form: %d", w.Code)
	}
	last := c.calls[len(c.calls)-one]
	if !strings.Contains(last, "/layout-pages/wiki/panels/pages/hide") || !strings.HasSuffix(last, " "+header) {
		t.Fatal("the header-only form did not change the layout as the verified viewer")
	}
}

// A panel with nothing to show on this request is left out, and the Customize buttons
// move past only the panels that are drawn.
func TestEmptyPanelIsLeftOutOfCustomize(t *testing.T) {
	_, s, _, ctx := newLayoutCore(t)
	var b strings.Builder
	r := httptest.NewRequest(http.MethodGet, "/matter?edit=1&context="+ctx, nil)
	s.layout(r, viewer{Token: ctx}, "wiki").draw(&b, func(panel string) string {
		if panel == "filters" {
			return ""
		}
		return "<p>" + panel + "</p>"
	})
	html := b.String()
	if got := panels(html); !slices.Equal(got, []string{"actions", "status", "pages"}) {
		t.Fatalf("drew %v", got)
	}
	if strings.Contains(html, `name="past" value="filters"`) {
		t.Fatal("a Customize button moves past the panel that is not drawn")
	}
	if !strings.Contains(html, `name="panel" value="actions"><input type="hidden" name="op" value="down"><input type="hidden" name="past" value="status"`) {
		t.Fatal("Move down on the first panel does not step past the next drawn panel")
	}
}

// With every main panel hidden, a side panel still sits in the side column; with no
// side panel the grid takes one column.
func TestSidePanelStaysInSideColumn(t *testing.T) {
	l := screenLayout{LayoutView: modulekit.LayoutView{Page: "wiki", Arrangement: declaredLayout("wiki")}}
	for i := range l.Arrangement.Panels {
		l.Arrangement.Panels[i].Hidden = l.Arrangement.Panels[i].ID != "pages"
		if l.Arrangement.Panels[i].ID == "pages" {
			l.Arrangement.Panels[i].Side, l.Arrangement.Panels[i].Column = true, "side"
		}
	}
	var b strings.Builder
	l.draw(&b, func(panel string) string { return "<p>" + panel + "</p>" })
	if html := b.String(); !strings.Contains(html, `<div class="matter-grid"><div class="matter-main"></div><div class="matter-side"><section class="card panel" id="panel-pages">`) {
		t.Fatalf("side panel with an empty main column: %s", html)
	}
	b.Reset()
	screenLayout{LayoutView: modulekit.LayoutView{Page: "wiki", Arrangement: declaredLayout("wiki")}}.draw(&b, func(panel string) string { return "<p>" + panel + "</p>" })
	if !strings.HasPrefix(b.String(), `<div class="matter-grid one">`) {
		t.Fatal("no side panels, but the grid keeps a side column")
	}
}
