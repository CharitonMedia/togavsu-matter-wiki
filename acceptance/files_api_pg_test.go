package acceptance

import (
	"net/http"
	"strings"
	"testing"

	matterwiki "github.com/CharitonMedia/togavsu-matter-wiki"
	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

// The Rebuild document screen's list is also GET /api/matters/{matter_id}/files: the
// matter's documents the viewer can read, each with its build state.
func TestFilesAPI_listsRebuildableDocuments(t *testing.T) {
	k := installed(t)
	w := k.world()
	built, builtVer := k.uploadFile(coretest.Attorney, w.Matter, "avery-deposition.txt", []byte(depositionMD))
	k.SeedMarkdownRendition(k.Attorney, built, builtVer, depositionMD)
	if r := k.do(coretest.Attorney, http.MethodPost, "/api/matters/"+w.Matter+"/files/"+built+"/rebuild", w.Matter, nil); r.Code != http.StatusOK {
		t.Fatalf("rebuild: %d %s", r.Code, r.Body)
	}
	fresh, _ := k.uploadFile(coretest.Attorney, w.Matter, "riley-statement.txt", []byte(depositionMD))
	secret, _ := k.uploadAttorneyOnlyFile(coretest.Attorney, w.Matter, "secret-memo.txt", []byte(depositionMD))

	r := k.do(coretest.Attorney, http.MethodGet, "/api/matters/"+w.Matter+"/files", w.Matter, nil)
	if r.Code != http.StatusOK {
		t.Fatalf("files: %d %s", r.Code, r.Body)
	}
	got := map[string]map[string]any{}
	items, _ := r.JSON["items"].([]any)
	for _, it := range items {
		m, _ := it.(map[string]any)
		id, _ := m["file_id"].(string)
		got[id] = m
	}
	if len(got) != 3 || got[built]["name"] != "avery-deposition.txt" || got[built]["state"] == "" ||
		got[fresh]["name"] != "riley-statement.txt" || got[fresh]["state"] != "" || got[secret]["attorney_only"] != true {
		t.Fatalf("attorney's list: %s", r.Body)
	}

	// Staff see the attorney-only document exactly when the core shows it to them.
	staff := k.do(coretest.Staff, http.MethodGet, "/api/matters/"+w.Matter+"/files", w.Matter, nil)
	if staff.Code != http.StatusOK || strings.Contains(staff.Body, secret) != k.coreShows(coretest.Staff, secret) || !strings.Contains(staff.Body, fresh) {
		t.Fatalf("staff list: %d %s", staff.Code, staff.Body)
	}

	// No token, or a token the core does not know, is refused.
	if r := k.Attorney.Do("GET", "/m/"+matterwiki.ID+"/api/matters/"+w.Matter+"/files", nil); r.Code != http.StatusUnauthorized {
		t.Fatalf("no token: %d %s", r.Code, r.Body)
	}
	if r := k.Attorney.Do("GET", "/m/"+matterwiki.ID+"/api/matters/"+w.Matter+"/files", nil, coretest.ContextHeader, "not-a-token"); r.Code != http.StatusUnauthorized {
		t.Fatalf("bad token: %d %s", r.Code, r.Body)
	}
}

func TestFilesAPI_wall(t *testing.T) {
	k := installed(t)
	walled := k.Walled
	fileID, _ := k.uploadFile(coretest.Attorney, walled, "walled-depo.txt", []byte(depositionMD))
	if r := k.do(coretest.Attorney, http.MethodGet, "/api/matters/"+walled+"/files", walled, nil); r.Code != http.StatusOK || !strings.Contains(r.Body, fileID) {
		t.Fatalf("attorney inside the wall: %d %s", r.Code, r.Body)
	}
	staffTok := k.ctx(coretest.Staff, k.Open)
	if staffTok == "" {
		t.Fatal("staff could not get a context token for the open matter")
	}
	r := k.Staff.Do("GET", at("/api/matters/"+walled+"/files", staffTok), nil)
	if r.Code == http.StatusOK || strings.Contains(r.Body, fileID) {
		t.Fatalf("staff outside the wall listed the walled matter: %d %s", r.Code, r.Body)
	}
}
