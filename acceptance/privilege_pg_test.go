package acceptance

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	matterwiki "github.com/CharitonMedia/togavsu-matter-wiki"
	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

const (
	flaggedLine      = "Privileged facts are flagged."
	notAvailableLine = "Discovery's privilege log was not available. Only facts from firm-only files are flagged."
	privilegeView    = "/views/privilege_log"
)

// buildDoc uploads a document with its Markdown copy and builds its wiki.
func (k *kit) buildDoc(matter, name string, attorneyOnly bool) string {
	k.t.Helper()
	up := k.uploadFile
	if attorneyOnly {
		up = k.uploadAttorneyOnlyFile
	}
	fileID, versionID := up(coretest.Attorney, matter, name, []byte(depositionMD))
	k.SeedMarkdownRendition(k.Attorney, fileID, versionID, depositionMD)
	if r := k.do(coretest.Attorney, http.MethodPost, "/api/matters/"+matter+"/files/"+fileID+"/rebuild", matter, nil); r.Code != http.StatusOK {
		k.t.Fatalf("rebuild %s: %d %s", name, r.Code, r.Body)
	}
	return fileID
}

// flags is each document's facts in the wiki API: how many there are and how many are
// flagged privileged, by file name.
func (k *kit) flags(matter string) map[string][2]int {
	k.t.Helper()
	r := k.do(coretest.Attorney, http.MethodGet, "/api/matters/"+matter+"/wiki", matter, nil)
	if r.Code != http.StatusOK {
		k.t.Fatalf("wiki: %d %s", r.Code, r.Body)
	}
	var data struct {
		Facts []struct {
			FileName   string `json:"file_name"`
			Privileged bool   `json:"privileged"`
		} `json:"facts"`
	}
	if err := json.Unmarshal([]byte(r.Body), &data); err != nil {
		k.t.Fatal(err)
	}
	out := map[string][2]int{}
	for _, f := range data.Facts {
		n := out[f.FileName]
		n[0]++
		if f.Privileged {
			n[1]++
		}
		out[f.FileName] = n
	}
	return out
}

func (k *kit) wikiTab(matter, query string) string {
	k.t.Helper()
	r := k.do(coretest.Attorney, http.MethodGet, "/matter?matter_id="+matter+query, matter, nil)
	if r.Code != http.StatusOK || strings.Contains(r.Body, "Could not load the wiki") {
		k.t.Fatalf("wiki tab: %d %s", r.Code, r.Body)
	}
	return r.Body
}

// export exports the matter's wiki and returns the file's name and text.
func (k *kit) export(matter string) (name, text string) {
	k.t.Helper()
	exp := k.do(coretest.Attorney, http.MethodPost, "/api/matters/"+matter+"/export", matter, nil)
	if exp.Code != http.StatusCreated {
		k.t.Fatalf("export: %d %s", exp.Code, exp.Body)
	}
	id, _ := exp.JSON["file_id"].(string)
	f := k.Attorney.Must(http.StatusOK, "GET", "/api/v1/files/"+id, nil)
	version, _ := f.JSON["current_version_id"].(string)
	name, _ = f.JSON["name"].(string)
	return name, k.Attorney.Must(http.StatusOK, "GET", "/api/v1/files/"+id+"/versions/"+version+"/download", nil).Body
}

// wantFlags checks one document's flags in the API, on the tab and in the export.
func (k *kit) wantFlags(matter string, want map[string]bool) {
	k.t.Helper()
	got := k.flags(matter)
	flagged := 0
	_, text := k.export(matter)
	for name, privileged := range want {
		n := got[name]
		if n[0] == 0 || (privileged && n[1] != n[0]) || (!privileged && n[1] != 0) {
			k.t.Fatalf("API: %s has %d of %d facts flagged, want privileged=%t", name, n[1], n[0], privileged)
		}
		flagged += n[1]
		for _, line := range strings.Split(text, "\n") {
			if strings.Contains(line, "[source: "+name) && strings.HasPrefix(line, "[privileged] ") != privileged {
				k.t.Fatalf("export: %q, want privileged=%t", line, privileged)
			}
		}
	}
	if n := strings.Count(k.wikiTab(matter, ""), `class="fact privileged"`); n != flagged {
		k.t.Fatalf("tab: %d facts flagged, want %d", n, flagged)
	}
}

// installedWithDiscovery installs the discovery fixture, then the wiki with every
// permission approved except those in declined.
func installedWithDiscovery(t *testing.T, declined ...string) *kit {
	t.Helper()
	k := newKit(t)
	k.installDiscovery()
	k.Install(k.signed)
	if len(declined) == 0 {
		k.ApproveAll(matterwiki.ID)
	} else {
		no := map[string]bool{}
		for _, scope := range declined {
			no[scope] = true
		}
		mod := k.Admin.Must(http.StatusOK, "GET", "/api/v1/modules/"+matterwiki.ID, nil)
		var decisions []map[string]string
		perms, _ := mod.JSON["permissions"].([]any)
		for _, raw := range perms {
			perm, _ := raw.(map[string]any)
			scope, _ := perm["scope"].(string)
			d := "approve"
			if no[scope] {
				d = "decline"
				delete(no, scope)
			}
			decisions = append(decisions, map[string]string{"scope": scope, "decision": d})
		}
		if len(no) != 0 {
			t.Fatalf("the module doesn't ask for %v: %s", no, mod.Body)
		}
		k.Admin.Must(http.StatusOK, "POST", "/api/v1/modules/"+matterwiki.ID+"/permissions", map[string]any{"decisions": decisions})
	}
	k.configureAI()
	return k
}

// The flag is worked out when the wiki is read: a privilege log entry added after the
// build flags that file's facts everywhere, and removing it clears them, with no rebuild.
// An entry about a question names no file and flags nothing.
func TestPrivilege_followsTheLogWithoutRebuild(t *testing.T) {
	k := installedWithDiscovery(t)
	w := k.world()
	depo := k.buildDoc(w.Matter, "avery-deposition.txt", false)
	k.buildDoc(w.Matter, "riley-statement.txt", false)
	none := map[string]bool{"avery-deposition.txt": false, "riley-statement.txt": false}
	k.wantFlags(w.Matter, none)
	k.logPrivilege("question", w.Matter, "", "q-1")
	k.wantFlags(w.Matter, none)
	k.logPrivilege("file", w.Matter, depo, "")
	k.wantFlags(w.Matter, map[string]bool{"avery-deposition.txt": true, "riley-statement.txt": false})
	if _, text := k.export(w.Matter); !strings.Contains(text, flaggedLine) || strings.Contains(text, notAvailableLine) {
		t.Fatalf("export with the log read: %s", text)
	}
	k.removePrivilege("file")
	k.wantFlags(w.Matter, none)
}

// A firm-only file's facts are flagged with no privilege log entry.
func TestPrivilege_attorneyOnlyFile(t *testing.T) {
	k := installedWithDiscovery(t)
	w := k.world()
	k.buildDoc(w.Matter, "secret-memo.txt", true)
	k.buildDoc(w.Matter, "riley-statement.txt", false)
	k.wantFlags(w.Matter, map[string]bool{"secret-memo.txt": true, "riley-statement.txt": false})
}

// Without discovery, with it turned off, or with its view permission declined, the wiki
// opens, firm-only files are still flagged, and the export says the log wasn't available.
func TestPrivilege_logNotAvailable(t *testing.T) {
	for name, start := range map[string]func(*testing.T) *kit{
		"not installed": installed,
		"turned off": func(t *testing.T) *kit {
			k := installedWithDiscovery(t)
			k.Admin.Must(http.StatusOK, "POST", "/api/v1/modules/discovery/disable", nil)
			return k
		},
		"permission declined": func(t *testing.T) *kit {
			return installedWithDiscovery(t, "views:discovery.privilege_log:read")
		},
	} {
		t.Run(name, func(t *testing.T) {
			k := start(t)
			w := k.world()
			k.buildDoc(w.Matter, "secret-memo.txt", true)
			k.buildDoc(w.Matter, "riley-statement.txt", false)
			k.wantFlags(w.Matter, map[string]bool{"secret-memo.txt": true, "riley-statement.txt": false})
			if _, text := k.export(w.Matter); !strings.Contains(text, notAvailableLine) || strings.Contains(text, flaggedLine) {
				t.Fatalf("export without the log: %s", text)
			}
		})
	}
}

// When the log is there but can't be read, the export is refused and saves no file.
func TestPrivilege_logErrorRefusesExport(t *testing.T) {
	k := installedWithDiscovery(t)
	w := k.world()
	k.buildDoc(w.Matter, "avery-deposition.txt", false)
	files := func() int { return k.Count(`SELECT COUNT(*) FROM core.files WHERE matter_id = $1`, w.Matter) }
	before := files()
	k.setFailGet(privilegeView, http.StatusInternalServerError)
	r := k.do(coretest.Attorney, http.MethodPost, "/api/matters/"+w.Matter+"/export", w.Matter, nil)
	if r.Code != http.StatusBadGateway || r.JSON["message"] != "The privilege log could not be read, so nothing was exported. Try again." {
		t.Fatalf("export with a failing log: %d %s", r.Code, r.Body)
	}
	if n := files(); n != before {
		t.Fatalf("a refused export left %d files, want %d", n, before)
	}
	k.setFailGet("", 0)
	k.export(w.Matter)
}

// The two settings work: the lowest score hides facts on the tab unless the address says
// otherwise, and the suffix names the export. When they can't be read, defaults apply.
func TestSettings_scoreAndSuffix(t *testing.T) {
	k := installed(t)
	w := k.world()
	k.buildDoc(w.Matter, "avery-deposition.txt", false)
	facts := func(query string) int { return strings.Count(k.wikiTab(w.Matter, query), `<div class="fact`) }
	if n := facts(""); n != 4 {
		t.Fatalf("default score shows %d facts, want 4", n)
	}
	if name, _ := k.export(w.Matter); name != "matter-wiki-work-product.md" {
		t.Fatalf("default export name %q", name)
	}
	// The fake AI scores the four facts 90, 80, 70 and 60.
	k.Admin.Must(http.StatusOK, "PUT", "/api/v1/modules/"+matterwiki.ID+"/settings", map[string]string{
		"relevance_min_score": "75", "export_filename_suffix": "-firm-notes"})
	if n := facts(""); n != 2 {
		t.Fatalf("a lowest score of 75 shows %d facts, want 2", n)
	}
	if n := facts("&min_score=65"); n != 3 {
		t.Fatalf("min_score=65 in the address shows %d facts, want 3", n)
	}
	if n := facts("&min_score=0"); n != 4 {
		t.Fatalf("min_score=0 in the address shows %d facts, want 4", n)
	}
	if name, _ := k.export(w.Matter); name != "matter-firm-notes.md" {
		t.Fatalf("export name with the suffix changed: %q", name)
	}
	k.setFailGet("/modules/"+matterwiki.ID+"/settings", http.StatusInternalServerError)
	if n := facts(""); n != 4 {
		t.Fatalf("with settings unreadable the tab shows %d facts, want 4", n)
	}
	if name, _ := k.export(w.Matter); name != "matter-wiki-work-product.md" {
		t.Fatalf("export name with settings unreadable: %q", name)
	}
	if !strings.Contains(k.logs.String(), "using the default") {
		t.Fatal("the failed settings read was not logged")
	}
}

// A matter with more documents than one page of the core's list: the files API lists
// them all, Rebuild document offers the last, and Rebuild from documents builds it.
func TestDocuments_pastTheFirstPage(t *testing.T) {
	const total, pageSize = 65, 64
	k := installed(t)
	w := k.world()
	versions := map[string]string{}
	for i := range total {
		id, version := k.uploadFile(coretest.Attorney, w.Matter, fmt.Sprintf("document-%02d.txt", i+1), []byte(depositionMD))
		versions[id] = version
	}
	var first struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	r := k.Attorney.Must(http.StatusOK, "GET", fmt.Sprintf("/api/v1/files?matter_id=%s&limit=%d", w.Matter, pageSize), nil)
	if err := json.Unmarshal([]byte(r.Body), &first); err != nil {
		t.Fatal(err)
	}
	past := map[string]bool{}
	for id := range versions {
		past[id] = true
	}
	for _, f := range first.Data {
		delete(past, f.ID)
	}
	if len(past) != 1 {
		t.Fatalf("%d documents past the first page, want 1", len(past))
	}
	last := ""
	for id := range past {
		last = id
	}

	list := k.do(coretest.Attorney, http.MethodGet, "/api/matters/"+w.Matter+"/files", w.Matter, nil)
	if items, _ := list.JSON["items"].([]any); len(items) != total || !strings.Contains(list.Body, last) {
		t.Fatalf("the files API lists %d documents, want %d", len(items), total)
	}
	page := k.do(coretest.Attorney, http.MethodGet, "/matter/rebuild-one?matter_id="+w.Matter, w.Matter, nil)
	if page.Code != http.StatusOK || !strings.Contains(page.Body, "/files/"+last+"/rebuild") {
		t.Fatalf("Rebuild document doesn't offer the last document: %d", page.Code)
	}
	k.SeedMarkdownRendition(k.Attorney, last, versions[last], depositionMD)
	if r := k.do(coretest.Attorney, http.MethodPost, "/api/matters/"+w.Matter+"/rebuild", w.Matter, nil); r.Code != http.StatusOK {
		t.Fatalf("rebuild from documents: %d %s", r.Code, r.Body)
	}
	var state string
	if err := k.ModuleDB(matterwiki.ID).QueryRow(`SELECT state FROM documents_built WHERE file_id = $1`, last).Scan(&state); err != nil || state != "built" {
		t.Fatalf("the last document: state %q, %v", state, err)
	}
}

// A document the core fails to return is not the same as one the viewer can't read: the
// export is refused and saves nothing, and the tab says documents are missing. A document
// the core refuses with 403 or 404 is left out and the export goes ahead.
func TestDocuments_failedReadIsNotHidden(t *testing.T) {
	const notice = "Some documents couldn't be loaded"
	k := installed(t)
	w := k.world()
	k.buildDoc(w.Matter, "riley-statement.txt", false)
	depo := k.buildDoc(w.Matter, "avery-deposition.txt", false)
	files := func() int { return k.Count(`SELECT COUNT(*) FROM core.files WHERE matter_id = $1`, w.Matter) }
	notLoaded := func() any {
		return k.do(coretest.Attorney, http.MethodGet, "/api/matters/"+w.Matter+"/wiki", w.Matter, nil).JSON["documents_not_loaded"]
	}
	if tab := k.wikiTab(w.Matter, ""); strings.Contains(tab, notice) || notLoaded() != float64(0) {
		t.Fatal("a wiki with every document loaded says some are missing")
	}
	before := files()
	k.setFailGet("/api/v1/files/"+depo, http.StatusInternalServerError)
	r := k.do(coretest.Attorney, http.MethodPost, "/api/matters/"+w.Matter+"/export", w.Matter, nil)
	if r.Code != http.StatusBadGateway || r.JSON["message"] != "Some documents could not be loaded, so nothing was exported. Try again." {
		t.Fatalf("export with a document that failed to load: %d %s", r.Code, r.Body)
	}
	if n := files(); n != before {
		t.Fatalf("a refused export left %d files, want %d", n, before)
	}
	if tab := k.wikiTab(w.Matter, ""); !strings.Contains(tab, notice) || !strings.Contains(tab, "riley-statement.txt") || strings.Contains(tab, "avery-deposition.txt") {
		t.Fatalf("the tab doesn't show what loaded and say the rest is missing: %s", tab)
	}
	if n := notLoaded(); n != float64(1) {
		t.Fatalf("documents_not_loaded is %v, want 1", n)
	}
	for _, status := range []int{http.StatusForbidden, http.StatusNotFound} {
		k.setFailGet("/api/v1/files/"+depo, status)
		if tab := k.wikiTab(w.Matter, ""); strings.Contains(tab, notice) || strings.Contains(tab, "avery-deposition.txt") {
			t.Fatalf("%d: a document the viewer can't read should be left out quietly", status)
		}
		if _, text := k.export(w.Matter); !strings.Contains(text, "riley-statement.txt") || strings.Contains(text, "avery-deposition.txt") {
			t.Fatalf("%d: export %s", status, text)
		}
	}
}
