package matterwiki

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFirmMember(t *testing.T) {
	for _, tc := range []struct {
		roles []string
		want  bool
	}{
		{[]string{"attorney"}, true},
		{[]string{"staff"}, true},
		{[]string{"admin"}, true},
		{[]string{"client"}, false},
		{[]string{"accountant"}, false},
		{nil, false},
	} {
		if got := firmMember(tc.roles); got != tc.want {
			t.Errorf("firmMember(%v) = %v, want %v", tc.roles, got, tc.want)
		}
	}
}

func TestExport_refusesNonFirmViewer(t *testing.T) {
	for _, role := range []string{"accountant", "client"} {
		t.Run(role, func(t *testing.T) {
			core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/v1/modules/" + ID + "/context-tokens/verify":
					_ = json.NewEncoder(w).Encode(map[string]any{
						"viewer_user_id": "u-ext",
						"roles":          []string{role},
						"matter_id":      "m-1",
					})
				case "/api/v1/matters/m-1":
					_ = json.NewEncoder(w).Encode(map[string]any{"id": "m-1"})
				default:
					http.NotFound(w, r)
				}
			}))
			defer core.Close()

			srv := New(Config{Core: core.URL, HTTP: core.Client()})
			h := srv.Handler()

			// API endpoint refuses with 403 not_allowed.
			req := httptest.NewRequest(http.MethodPost, "/api/matters/m-1/export", nil)
			req.Header.Set(ContextHeader, "tok-"+role)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"not_allowed"`) {
				t.Fatalf("export API as %s: %d %s", role, rec.Code, rec.Body.String())
			}

			// Export action page shows the refusal message with no Export form.
			pageReq := httptest.NewRequest(http.MethodGet, "/matter/export?matter_id=m-1&context=tok-"+role, nil)
			pageRec := httptest.NewRecorder()
			h.ServeHTTP(pageRec, pageReq)
			if pageRec.Code != http.StatusOK || strings.Contains(pageRec.Body.String(), `/export"`) ||
				!strings.Contains(pageRec.Body.String(), "Export is for the firm's attorneys, staff and admins") {
				t.Fatalf("export page as %s: %d %s", role, pageRec.Code, pageRec.Body.String())
			}
		})
	}
}
