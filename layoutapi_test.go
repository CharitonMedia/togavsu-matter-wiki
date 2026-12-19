package matterwiki

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// testToken is a fake token made at run time; tests never carry a token literal.
func testToken(t *testing.T) string {
	t.Helper()
	b := make([]byte, two*two*two*two)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

// apiCore is a fake core for the layout endpoints: it verifies any context token as a
// staff user and answers each layout call with status and body, recording what the
// module sent.
type apiCore struct {
	mu     sync.Mutex
	status int
	body   string
	seen   []apiCall
}

type apiCall struct{ Method, Path, Auth, Context, Key, Body string }

func (c *apiCore) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/api/v1/modules/"+ID+"/context-tokens/verify" {
		writeJSON(w, http.StatusOK, map[string]any{"viewer_user_id": "user-staff", "roles": []string{"staff"}})
		return
	}
	raw, _ := io.ReadAll(r.Body)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.seen = append(c.seen, apiCall{r.Method, r.URL.Path, r.Header.Get("Authorization"), r.Header.Get(ContextHeader), r.Header.Get(idempotencyHeader), string(raw)})
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(c.status)
	_, _ = io.WriteString(w, c.body)
}

func (c *apiCore) last() (apiCall, int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.seen) == zero {
		return apiCall{}, zero
	}
	return c.seen[len(c.seen)-one], len(c.seen)
}

type layoutAPICase struct {
	method, path, body string
	corePath, coreBody string
}

// Each layout endpoint passes the call to the core's module layout API for the
// declared page, as the viewer, with the body the kit sends, and answers the
// arrangement.
func TestLayoutAPIForwardsEachCall(t *testing.T) {
	core := &apiCore{status: http.StatusOK, body: `{"page":"m.matter-wiki.wiki","title":"Wiki tab","panels":[{"id":"actions","column":"main"}],"setups":[],"reset_options":[],"current":"","setup_limit":10,"can_save":true}`}
	srv := httptest.NewServer(core)
	defer srv.Close()
	modTok, ctxTok := testToken(t), testToken(t)
	h := New(Config{Core: srv.URL, Token: modTok}).Handler()
	base := "/api/v1/modules/" + ID + "/layout-pages/wiki"
	cases := []layoutAPICase{
		{"GET", "/api/layouts/wiki", "", base, ""},
		{"POST", "/api/layouts/wiki/panels/pages/up", `{"past":"status"}`, base + "/panels/pages/up", `{"past":"status"}`},
		{"POST", "/api/layouts/wiki/panels/filters/hide", "", base + "/panels/filters/hide", `{"past":""}`},
		{"POST", "/api/layouts/wiki/setups", `{"name":" Review ","default":true}`, base + "/setups", `{"default":true,"name":"Review"}`},
		{"POST", "/api/layouts/wiki/setups/s-1/apply", "", base + "/setups/s-1/apply", ""},
		{"POST", "/api/layouts/wiki/setups/s-1/default", "", base + "/setups/s-1/default", ""},
		{"POST", "/api/layouts/wiki/setups/s-1/rename", `{"name":"Daily"}`, base + "/setups/s-1/rename", `{"name":"Daily"}`},
		{"POST", "/api/layouts/wiki/setups/s-1/overwrite", "", base + "/setups/s-1/overwrite", `{}`},
		{"DELETE", "/api/layouts/wiki/setups/s-1", "", base + "/setups/s-1", ""},
		{"POST", "/api/layouts/wiki/reset", `{"setup_id":"s-2"}`, base + "/reset", `{"setup_id":"s-2"}`},
		{"POST", "/api/layouts/wiki/reset", "", base + "/reset", `{"setup_id":""}`},
		{"POST", "/api/layouts/wiki/role-layout", `{"role":"staff"}`, base + "/role-layout", `{"role":"staff"}`},
	}
	for _, tc := range cases {
		r := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		r.Header.Set(ContextHeader, ctxTok)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var out struct {
			Page string `json:"page"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		if w.Code != http.StatusOK || out.Page != "m.matter-wiki.wiki" {
			t.Errorf("%s %s: %d %s", tc.method, tc.path, w.Code, w.Body.String())
			continue
		}
		got, _ := core.last()
		if got.Method != tc.method || got.Path != tc.corePath || got.Auth != "Bearer "+modTok || got.Context != ctxTok || !sameJSON(got.Body, tc.coreBody) {
			t.Errorf("%s %s reached the core as %s %s (module token %t, context %t) body %s", tc.method, tc.path, got.Method, got.Path,
				got.Auth == "Bearer "+modTok, got.Context == ctxTok, got.Body)
		}
	}
}

func sameJSON(a, b string) bool {
	if a == "" || b == "" {
		return a == b
	}
	var x, y any
	if json.Unmarshal([]byte(a), &x) != nil || json.Unmarshal([]byte(b), &y) != nil {
		return false
	}
	xs, _ := json.Marshal(x)
	ys, _ := json.Marshal(y)
	return string(xs) == string(ys)
}

// The core's refusals come back in the module's problem shape with a fitting status.
func TestLayoutAPIMapsCoreErrors(t *testing.T) {
	core := &apiCore{}
	srv := httptest.NewServer(core)
	defer srv.Close()
	h := New(Config{Core: srv.URL, Token: testToken(t)}).Handler()
	ctxTok := testToken(t)
	for _, tc := range []struct {
		status   int
		code     string
		want     int
		wantCode string
	}{
		{http.StatusUnprocessableEntity, "validation", http.StatusBadRequest, "invalid_input"},
		{http.StatusForbidden, "forbidden", http.StatusForbidden, "forbidden"},
		{http.StatusNotFound, "not_found", http.StatusNotFound, "not_found"},
		{http.StatusConflict, "layout_limit", http.StatusConflict, "layout_limit"},
		{http.StatusConflict, "conflict", http.StatusConflict, "conflict"},
		{http.StatusConflict, "idempotency_conflict", http.StatusConflict, "idempotency_conflict"},
		{http.StatusForbidden, "scope_denied", http.StatusForbidden, "scope_denied"},
		{http.StatusUnauthorized, "unauthenticated", http.StatusUnauthorized, "unauthorized"},
		{http.StatusInternalServerError, "", http.StatusBadGateway, "unavailable"},
	} {
		core.mu.Lock()
		core.status, core.body = tc.status, `{"code":"`+tc.code+`","message":"refused"}`
		core.mu.Unlock()
		r := httptest.NewRequest(http.MethodPost, "/api/layouts/wiki/setups", strings.NewReader(`{"name":"Review"}`))
		r.Header.Set(ContextHeader, ctxTok)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var p map[string]string
		_ = json.Unmarshal(w.Body.Bytes(), &p)
		if w.Code != tc.want || p["code"] != tc.wantCode || p["message"] == "" {
			t.Errorf("core %d %q: answered %d %s", tc.status, tc.code, w.Code, w.Body.String())
		}
	}
}

// A page the manifest doesn't declare, or an op that isn't one, is refused before the
// core is called; a change the core only acknowledges is passed on as is.
func TestLayoutAPIRefusesUnknownPageAndOp(t *testing.T) {
	core := &apiCore{status: http.StatusOK, body: `{"acknowledged":true}`}
	srv := httptest.NewServer(core)
	defer srv.Close()
	h := New(Config{Core: srv.URL, Token: testToken(t)}).Handler()
	ctxTok := testToken(t)
	do := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set(ContextHeader, ctxTok)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	for _, path := range []string{"/api/layouts/home", "/api/layouts/m.matter-wiki.wiki"} {
		if w := do(http.MethodGet, path, ""); w.Code != http.StatusNotFound {
			t.Errorf("GET %s: %d %s", path, w.Code, w.Body.String())
		}
	}
	if w := do(http.MethodPost, "/api/layouts/other/panels/text/hide", ""); w.Code != http.StatusNotFound {
		t.Errorf("unknown page panel op: %d", w.Code)
	}
	if w := do(http.MethodPost, "/api/layouts/wiki/panels/pages/sideways", ""); w.Code != http.StatusBadRequest {
		t.Errorf("unknown op: %d", w.Code)
	}
	if w := do(http.MethodPost, "/api/layouts/wiki/setups", "{not json"); w.Code != http.StatusBadRequest {
		t.Errorf("bad body: %d", w.Code)
	}
	if _, n := core.last(); n != zero {
		t.Fatalf("refused calls reached the core %d times", n)
	}
	if w := do(http.MethodPost, "/api/layouts/source/panels/back/hide", ""); w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"acknowledged":true}` {
		t.Errorf("acknowledged: %d %s", w.Code, w.Body.String())
	}
}

// With no core address or token, a layout call answers "not available" and never panics.
func TestLayoutAPINotAvailableWithoutCore(t *testing.T) {
	for _, c := range []Config{{}, {Core: "http://core.invalid"}, {Token: testToken(t)}} {
		h := New(c).Handler()
		r := httptest.NewRequest(http.MethodGet, "/api/layouts/wiki", nil)
		r.Header.Set(ContextHeader, testToken(t))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusBadGateway || !strings.Contains(w.Body.String(), `"unavailable"`) {
			t.Errorf("core set %t, token set %t: %d %s", c.Core != "", c.Token != "", w.Code, w.Body.String())
		}
	}
}
