package acceptance

import (
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"

	matterwiki "github.com/CharitonMedia/togavsu-matter-wiki"
	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

// A user with access to both matters cannot file matter B's facts under matter A.
func TestWallLeak_crossMatterRebuildRefused(t *testing.T) {
	k := installed(t)
	a := k.world()
	b := k.world()
	fileB, verB := k.uploadFile(coretest.Attorney, b.Matter, "b-depo.txt", []byte(depositionMD))
	k.SeedMarkdownRendition(k.Attorney, fileB, verB, depositionMD)

	r := k.do(coretest.Attorney, http.MethodPost, "/api/matters/"+a.Matter+"/files/"+fileB+"/rebuild", a.Matter, nil)
	if r.Code != http.StatusNotFound {
		t.Fatalf("cross-matter rebuild: %d %s want 404", r.Code, r.Body)
	}
	var n int
	if err := k.ModuleDB(matterwiki.ID).QueryRow(`SELECT COUNT(*) FROM facts WHERE file_id = $1 AND matter_id = $2`, fileB, a.Matter).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("matter B facts filed under matter A: %d", n)
	}
}

// Staff see facts from an attorney-only file exactly when the core shows them the file.
func TestAttorneyOnlyFileFactsFollowCore(t *testing.T) {
	k := installed(t)
	w := k.world()
	fileID, versionID := k.uploadAttorneyOnlyFile(coretest.Attorney, w.Matter, "secret-depo.txt", []byte(depositionMD))
	k.SeedMarkdownRendition(k.Attorney, fileID, versionID, depositionMD)
	if r := k.do(coretest.Attorney, http.MethodPost, "/api/matters/"+w.Matter+"/files/"+fileID+"/rebuild", w.Matter, nil); r.Code != http.StatusOK {
		t.Fatalf("attorney rebuild: %d %s", r.Code, r.Body)
	}
	att := k.do(coretest.Attorney, http.MethodGet, "/api/matters/"+w.Matter+"/wiki", w.Matter, nil)
	if att.Code != http.StatusOK || !strings.Contains(att.Body, "I was at the intersection") {
		t.Fatalf("attorney should see facts: %d %s", att.Code, att.Body)
	}
	staff := k.do(coretest.Staff, http.MethodGet, "/api/matters/"+w.Matter+"/wiki", w.Matter, nil)
	if staff.Code != http.StatusOK {
		t.Fatalf("staff wiki: %d %s", staff.Code, staff.Body)
	}
	if k.coreShows(coretest.Staff, fileID) {
		if !strings.Contains(staff.Body, "I was at the intersection") {
			t.Fatalf("staff miss facts the core shows them: %s", staff.Body)
		}
		return
	}
	if strings.Contains(staff.Body, "I was at the intersection") || strings.Contains(staff.Body, fileID) {
		t.Fatalf("staff saw facts of a file the core hides from them: %s", staff.Body)
	}
	if !strings.Contains(staff.Body, `"pages":[]`) {
		t.Fatalf("staff saw wiki pages filing facts of a file the core hides from them: %s", staff.Body)
	}
}

func (k *kit) uploadAttorneyOnlyFile(who, matter, name string, data []byte) (fileID, versionID string) {
	k.t.Helper()
	u := k.As(who)
	up := u.Must(http.StatusCreated, "POST", "/api/v1/file-uploads", map[string]any{
		"file_name": name, "matter_id": matter, "size_bytes": len(data), "media_type": "text/plain",
	})
	upID, _ := up.JSON["id"].(string)
	chunk := int(up.JSON["chunk_size_bytes"].(float64))
	for off := 0; off < len(data); off += chunk {
		end := off + chunk
		if end > len(data) {
			end = len(data)
		}
		r := u.Raw("PUT", "/api/v1/file-uploads/"+upID, data[off:end],
			"Content-Type", "application/octet-stream",
			"Content-Range", fmt.Sprintf("bytes %d-%d/%d", off, end-1, len(data)))
		if r.Code != http.StatusOK {
			k.t.Fatalf("chunk: %d %s", r.Code, r.Body)
		}
	}
	u.Must(http.StatusOK, "POST", "/api/v1/file-uploads/"+upID+"/complete", map[string]any{})
	file := u.Must(http.StatusCreated, "POST", "/api/v1/files", map[string]any{"upload_id": upID, "attorney_only": true})
	fileID, _ = file.JSON["id"].(string)
	versionID, _ = file.JSON["current_version_id"].(string)
	return fileID, versionID
}

// Two concurrent builds of one file must not duplicate facts.
func TestConcurrentBuild_noDuplicateFacts(t *testing.T) {
	k := installed(t)
	w := k.world()
	fileID, versionID := k.uploadFile(coretest.Attorney, w.Matter, "avery-deposition.txt", []byte(depositionMD))
	k.SeedMarkdownRendition(k.Attorney, fileID, versionID, depositionMD)

	// Queue once, then fire two rebuilds concurrently (second claim should no-op).
	if r := k.do(coretest.Attorney, http.MethodPost, "/api/matters/"+w.Matter+"/files/"+fileID+"/rebuild", w.Matter, nil); r.Code != http.StatusOK {
		t.Fatalf("prime rebuild: %d %s", r.Code, r.Body)
	}
	db := k.ModuleDB(matterwiki.ID)
	if _, err := db.Exec(`UPDATE documents_built SET state = 'queued' WHERE file_id = $1`, fileID); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := k.do(coretest.Attorney, http.MethodPost, "/api/matters/"+w.Matter+"/files/"+fileID+"/rebuild", w.Matter, nil)
			if r.Code != http.StatusOK {
				errs <- errStr("rebuild " + strconv.Itoa(r.Code) + " " + r.Body)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}

	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM facts WHERE file_id = $1`, fileID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	// One successful build yields a stable small set (assertions + reported speech pair).
	if n < 2 || n > 8 {
		t.Fatalf("unexpected fact count after concurrent builds: %d", n)
	}
	var dup int
	if err := db.QueryRow(`SELECT COUNT(*) FROM (
SELECT text, kind, COUNT(*) c FROM facts WHERE file_id = $1 GROUP BY text, kind HAVING COUNT(*) > 1
) d`, fileID).Scan(&dup); err != nil {
		t.Fatal(err)
	}
	if dup != 0 {
		t.Fatalf("duplicate facts after concurrent builds: %d groups", dup)
	}
}

type strErr string

func (e strErr) Error() string { return string(e) }
func errStr(s string) error    { return strErr(s) }

// A trashed file's facts are removed from the wiki.
func TestTrashedFile_factsRemoved(t *testing.T) {
	k := installed(t)
	w := k.world()
	fileID, versionID := k.uploadFile(coretest.Attorney, w.Matter, "avery-deposition.txt", []byte(depositionMD))
	k.SeedMarkdownRendition(k.Attorney, fileID, versionID, depositionMD)
	if r := k.do(coretest.Attorney, http.MethodPost, "/api/matters/"+w.Matter+"/files/"+fileID+"/rebuild", w.Matter, nil); r.Code != http.StatusOK {
		t.Fatalf("rebuild: %d %s", r.Code, r.Body)
	}
	db := k.ModuleDB(matterwiki.ID)
	var before int
	if err := db.QueryRow(`SELECT COUNT(*) FROM facts WHERE file_id = $1`, fileID).Scan(&before); err != nil {
		t.Fatal(err)
	}
	if before < 1 {
		t.Fatal("expected facts before trash")
	}
	k.Attorney.Must(http.StatusOK, "POST", "/api/v1/files/"+fileID+"/trash", nil)
	_ = k.DeliverEvents()
	if k.srv != nil {
		k.srv.Wait()
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM facts WHERE file_id = $1`, fileID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("trashed file still has %d facts", n)
	}
}

// Trashing a file that was never built must not 500 (no documents_built insert with empty matter_id).
func TestTrashedFile_neverBuiltHandled(t *testing.T) {
	k := installed(t)
	w := k.world()
	fileID, _ := k.uploadFile(coretest.Attorney, w.Matter, "never-built.txt", []byte(depositionMD))
	k.Attorney.Must(http.StatusOK, "POST", "/api/v1/files/"+fileID+"/trash", nil)
	_ = k.DeliverEvents()
	if k.srv != nil {
		k.srv.Wait()
	}
	db := k.ModuleDB(matterwiki.ID)
	var recv int
	if err := db.QueryRow(`SELECT COUNT(*) FROM received_events WHERE record_id = $1`, fileID).Scan(&recv); err != nil {
		t.Fatal(err)
	}
	if recv < 1 {
		t.Fatalf("expected trashed/created events recorded, got %d; log=%s", recv, k.logs.String())
	}
	var builds int
	if err := db.QueryRow(`SELECT COUNT(*) FROM documents_built WHERE file_id = $1`, fileID).Scan(&builds); err != nil {
		t.Fatal(err)
	}
	if builds != 0 {
		t.Fatalf("never-built trash must not insert documents_built, got %d", builds)
	}
	if strings.Contains(k.logs.String(), "violates foreign key") {
		t.Fatalf("trash never-built hit FK: %s", k.logs.String())
	}
	pending := k.Count(`SELECT COUNT(*) FROM core.module_deliveries d JOIN core.modules m ON m.id = d.module_id WHERE m.id = '` + matterwiki.ID + `' AND d.status = 'pending'`)
	if pending != 0 {
		t.Fatalf("core still retrying deliveries: %d", pending)
	}
}

// The core now filters non-targeted file events at enqueue using the module's
// service-principal visibility. Walled file identifiers must never reach the module.
func TestEvent_walledFileNotQueued(t *testing.T) {
	k := installed(t)
	matter := k.Walled
	fileID, versionID := k.uploadFile(coretest.Attorney, matter, "walled-event.txt", []byte(depositionMD))
	k.SeedMarkdownRendition(k.Attorney, fileID, versionID, depositionMD)
	_ = k.DeliverEvents()
	if k.srv != nil {
		k.srv.Wait()
	}
	db := k.ModuleDB(matterwiki.ID)
	var recv int
	if err := db.QueryRow(`SELECT COUNT(*) FROM received_events WHERE record_id = $1`, fileID).Scan(&recv); err != nil {
		t.Fatal(err)
	}
	if recv != 0 {
		t.Fatalf("core delivered walled file identifiers: %d; log=%s", recv, k.logs.String())
	}
	if n := k.Count(`SELECT COUNT(*) FROM core.events WHERE record_type = 'file' AND record_id = $1`, fileID); n == 0 {
		t.Fatal("fixture emitted no file events")
	}
	if n := k.Count(`SELECT COUNT(*) FROM core.module_deliveries d JOIN core.events e ON e.id = d.event_id WHERE d.module_id = $1 AND e.record_id = $2`, matterwiki.ID, fileID); n != 0 {
		t.Fatalf("core queued %d walled file deliveries", n)
	}
	var builds int
	_ = db.QueryRow(`SELECT COUNT(*) FROM documents_built WHERE file_id = $1`, fileID).Scan(&builds)
	if builds != 0 {
		t.Fatalf("walled file must not queue a build via service principal, got %d", builds)
	}
	pending := k.Count(`SELECT COUNT(*) FROM core.module_deliveries d JOIN core.modules m ON m.id = d.module_id WHERE m.id = '` + matterwiki.ID + `' AND d.status = 'pending'`)
	if pending != 0 {
		t.Fatalf("core still retrying walled deliveries: %d; log=%s", pending, k.logs.String())
	}
}

// A new version arriving while a build runs must end built from the new version.
func TestRequeue_newVersionDuringBuild(t *testing.T) {
	k := installed(t)
	w := k.world()
	v1 := depositionMD
	v2 := depositionMD + "\n\nQ. Anything else?\nA. The truck was blue.\n"
	fileID, versionID := k.uploadFile(coretest.Attorney, w.Matter, "versioned-depo.txt", []byte(v1))
	k.SeedMarkdownRendition(k.Attorney, fileID, versionID, v1)

	hold := make(chan struct{})
	k.aiHold = hold
	db := k.ModuleDB(matterwiki.ID)

	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = k.do(coretest.Attorney, http.MethodPost, "/api/matters/"+w.Matter+"/files/"+fileID+"/rebuild", w.Matter, nil)
	}()
	for {
		var st string
		_ = db.QueryRow(`SELECT state FROM documents_built WHERE file_id = $1`, fileID).Scan(&st)
		if st == "building" {
			break
		}
		select {
		case <-done:
			t.Fatal("rebuild finished before reaching building; AI hold did not engage")
		default:
		}
	}
	newVer := k.addFileVersion(coretest.Attorney, fileID, "versioned-depo-v2.txt", []byte(v2))
	k.SeedMarkdownRendition(k.Attorney, fileID, newVer, v2)
	if r := k.do(coretest.Attorney, http.MethodPost, "/api/matters/"+w.Matter+"/files/"+fileID+"/rebuild", w.Matter, nil); r.Code != http.StatusOK {
		close(hold)
		<-done
		t.Fatalf("rebuild during build: %d %s", r.Code, r.Body)
	}
	var requeue bool
	if err := db.QueryRow(`SELECT requeue FROM documents_built WHERE file_id = $1`, fileID).Scan(&requeue); err != nil {
		close(hold)
		<-done
		t.Fatalf("requeue column: %v", err)
	}
	if !requeue {
		close(hold)
		<-done
		t.Fatal("requeue must be stored on documents_built while the build is still running")
	}
	close(hold)
	<-done
	if k.srv != nil {
		k.srv.Wait()
	}
	var layer string
	if err := db.QueryRow(`SELECT string_agg(text, '' ORDER BY page) FROM layer1_text WHERE file_id = $1`, fileID).Scan(&layer); err != nil {
		t.Fatal(err)
	}
	if layer != v2 {
		t.Fatalf("layer1 not from new version:\n got %q\nwant %q", layer, v2)
	}
	var st string
	_ = db.QueryRow(`SELECT state FROM documents_built WHERE file_id = $1`, fileID).Scan(&st)
	if st != "built" {
		t.Fatalf("state=%s want built", st)
	}
	if err := db.QueryRow(`SELECT requeue FROM documents_built WHERE file_id = $1`, fileID).Scan(&requeue); err != nil {
		t.Fatal(err)
	}
	if requeue {
		t.Fatal("requeue must be clear after buildOne finishes")
	}
	var ver string
	_ = db.QueryRow(`SELECT file_version_id FROM documents_built WHERE file_id = $1`, fileID).Scan(&ver)
	if ver != newVer {
		t.Fatalf("file_version_id=%s want %s", ver, newVer)
	}
}

// Rebuild-all skips a file that answers 404, records it in runs, and builds the rest.
func TestRebuildAll_skipsMissingFileContinues(t *testing.T) {
	k := installed(t)
	w := k.world()
	good, goodVer := k.uploadFile(coretest.Attorney, w.Matter, "good-depo.txt", []byte(depositionMD))
	k.SeedMarkdownRendition(k.Attorney, good, goodVer, depositionMD)
	missing, missVer := k.uploadFile(coretest.Attorney, w.Matter, "missing-depo.txt", []byte(depositionMD))
	k.SeedMarkdownRendition(k.Attorney, missing, missVer, depositionMD)
	k.setHideFileGet(missing)

	r := k.do(coretest.Attorney, http.MethodPost, "/api/matters/"+w.Matter+"/rebuild", w.Matter, nil)
	if r.Code != http.StatusOK {
		t.Fatalf("rebuild-all: %d %s", r.Code, r.Body)
	}
	db := k.ModuleDB(matterwiki.ID)
	var goodState string
	if err := db.QueryRow(`SELECT state FROM documents_built WHERE file_id = $1`, good).Scan(&goodState); err != nil {
		t.Fatalf("good file not built: %v", err)
	}
	if goodState != "built" {
		t.Fatalf("good file state=%s want built", goodState)
	}
	var skipErr string
	if err := db.QueryRow(`SELECT error FROM runs WHERE file_id = $1 AND trigger = 'rebuild_all' ORDER BY started_at DESC LIMIT 1`, missing).Scan(&skipErr); err != nil {
		t.Fatalf("missing file must leave a run row: %v", err)
	}
	if skipErr == "" {
		t.Fatal("skipped file run must record an error")
	}
	var missingBuilt int
	_ = db.QueryRow(`SELECT COUNT(*) FROM documents_built WHERE file_id = $1`, missing).Scan(&missingBuilt)
	if missingBuilt != 0 {
		t.Fatalf("missing file must not be queued, got documents_built=%d", missingBuilt)
	}
}

// The core opens every module frame (the Wiki tab and each matter action) with the
// viewer's context token only in the frame's address (?context=). Each must open as the
// core frames it; a token in the address still answers only for its own viewer.
func TestFrames_openAsTheCoreFramesThem(t *testing.T) {
	k := installed(t)
	w := k.world()
	fileID, versionID := k.uploadFile(coretest.Attorney, w.Matter, "avery-deposition.txt", []byte(depositionMD))
	k.SeedMarkdownRendition(k.Attorney, fileID, versionID, depositionMD)
	if r := k.do(coretest.Attorney, http.MethodPost, "/api/matters/"+w.Matter+"/files/"+fileID+"/rebuild", w.Matter, nil); r.Code != http.StatusOK {
		t.Fatalf("rebuild: %d %s", r.Code, r.Body)
	}
	tab := k.Tab(coretest.Attorney, matterwiki.ID, "wiki", w.Matter)
	if tab.Code != http.StatusOK || !strings.Contains(tab.Body, "I was at the intersection") {
		t.Fatalf("wiki tab from the core frame: %d %s", tab.Code, tab.Body)
	}
	for item, want := range map[string]string{
		"rebuild-all": "/api/matters/" + w.Matter + "/rebuild",
		"rebuild-one": "/files/" + fileID + "/rebuild",
		"export":      "/api/matters/" + w.Matter + "/export",
	} {
		page := k.matterItem(coretest.Attorney, item, w.Matter)
		if page.Code != http.StatusOK || !strings.Contains(page.Body, `action="`+matterwiki.Prefix) || !strings.Contains(page.Body, want) {
			t.Fatalf("matter action %s: %d %s", item, page.Code, page.Body)
		}
	}
	// Staff and admins get the same Export action and button as attorneys.
	for _, who := range []string{coretest.Staff, coretest.Admin} {
		page := k.matterItem(who, "export", w.Matter)
		if page.Code != http.StatusOK || !strings.Contains(page.Body, "/export\"") || strings.Contains(page.Body, "Export is for") {
			t.Fatalf("%s export action: %d %s", who, page.Code, page.Body)
		}
		if tab := k.Tab(who, matterwiki.ID, "wiki", w.Matter); tab.Code != http.StatusOK || !strings.Contains(tab.Body, "/export\"") {
			t.Fatalf("%s Wiki tab has no Export: %d %s", who, tab.Code, tab.Body)
		}
	}
	// The filter form keeps the token so a filtered view opens too.
	filtered := k.Attorney.Do("GET", at("/matter?matter_id="+w.Matter+"&declarant=Riley+Placeholder", k.ctx(coretest.Attorney, w.Matter)), nil)
	if filtered.Code != http.StatusOK || !strings.Contains(filtered.Body, `name="context"`) || !strings.Contains(filtered.Body, "the light was red") || strings.Contains(filtered.Body, "I was at the intersection") {
		t.Fatalf("filtered view: %d %s", filtered.Code, filtered.Body)
	}
	// An address with no token, or a forged one, opens nothing.
	if r := k.Attorney.Do("GET", "/m/"+matterwiki.ID+"/matter?matter_id="+w.Matter, nil); r.Code != http.StatusUnauthorized {
		t.Fatalf("no token: %d", r.Code)
	}
	if r := k.Attorney.Do("GET", at("/matter?matter_id="+w.Matter, "forged"), nil); r.Code != http.StatusUnauthorized {
		t.Fatalf("forged token: %d", r.Code)
	}
}

// matterItem opens a matter action the way the core frames it, as who.
func (k *kit) matterItem(who, item, matter string) coretest.Resp {
	k.t.Helper()
	u := k.As(who)
	page := u.Must(http.StatusOK, "GET", "/modules/"+matterwiki.ID+"/matter-items/"+item+"?matter_id="+url.QueryEscape(matter), nil)
	m := regexp.MustCompile(`<iframe[^>]*\ssrc="([^"]+)"`).FindStringSubmatch(page.Body)
	if len(m) != 2 || !strings.HasPrefix(html.UnescapeString(m[1]), "/m/"+matterwiki.ID+"/") {
		k.t.Fatalf("no frame for %s: %s", item, page.Body)
	}
	return u.Do("GET", html.UnescapeString(m[1]), nil)
}

func (k *kit) addFileVersion(who, fileID, name string, data []byte) string {
	k.t.Helper()
	u := k.As(who)
	up := u.Must(http.StatusCreated, "POST", "/api/v1/file-uploads", map[string]any{
		"file_name": name, "size_bytes": len(data), "media_type": "text/plain",
	})
	upID, _ := up.JSON["id"].(string)
	chunk := int(up.JSON["chunk_size_bytes"].(float64))
	for off := 0; off < len(data); off += chunk {
		end := off + chunk
		if end > len(data) {
			end = len(data)
		}
		r := u.Raw("PUT", "/api/v1/file-uploads/"+upID, data[off:end],
			"Content-Type", "application/octet-stream",
			"Content-Range", fmt.Sprintf("bytes %d-%d/%d", off, end-1, len(data)))
		if r.Code != http.StatusOK {
			k.t.Fatalf("chunk: %d %s", r.Code, r.Body)
		}
	}
	u.Must(http.StatusOK, "POST", "/api/v1/file-uploads/"+upID+"/complete", map[string]any{})
	ver := u.Must(http.StatusCreated, "POST", "/api/v1/files/"+fileID+"/versions", map[string]any{"upload_id": upID})
	id, _ := ver.JSON["id"].(string)
	if id == "" {
		k.t.Fatalf("version id missing: %s", ver.Body)
	}
	return id
}

// A library file (no matter) is refused by queue/rebuild.
func TestQueueFile_noMatterRefused(t *testing.T) {
	k := installed(t)
	w := k.world()
	u := k.As(coretest.Attorney)
	data := []byte("firm handbook text")
	up := u.Must(http.StatusCreated, "POST", "/api/v1/file-uploads", map[string]any{
		"file_name": "handbook.txt", "size_bytes": len(data), "media_type": "text/plain", "library": true,
	})
	upID, _ := up.JSON["id"].(string)
	chunk := int(up.JSON["chunk_size_bytes"].(float64))
	for off := 0; off < len(data); off += chunk {
		end := off + chunk
		if end > len(data) {
			end = len(data)
		}
		r := u.Raw("PUT", "/api/v1/file-uploads/"+upID, data[off:end],
			"Content-Type", "application/octet-stream",
			"Content-Range", fmt.Sprintf("bytes %d-%d/%d", off, end-1, len(data)))
		if r.Code != http.StatusOK {
			t.Fatalf("chunk: %d %s", r.Code, r.Body)
		}
	}
	u.Must(http.StatusOK, "POST", "/api/v1/file-uploads/"+upID+"/complete", map[string]any{})
	file := u.Must(http.StatusCreated, "POST", "/api/v1/files", map[string]any{"upload_id": upID, "library": true})
	fileID, _ := file.JSON["id"].(string)
	r := k.do(coretest.Attorney, http.MethodPost, "/api/matters/"+w.Matter+"/files/"+fileID+"/rebuild", w.Matter, nil)
	if r.Code != http.StatusNotFound {
		t.Fatalf("library file rebuild: %d %s want 404", r.Code, r.Body)
	}
	var n int
	_ = k.ModuleDB(matterwiki.ID).QueryRow(`SELECT COUNT(*) FROM documents_built WHERE file_id = $1`, fileID).Scan(&n)
	if n != 0 {
		t.Fatalf("library file must not be queued, got %d", n)
	}
}

// Relevance scores are stored by fact id (fake answers by id).
func TestRelevance_scoresByFactID(t *testing.T) {
	k := installed(t)
	w := k.world()
	fileID, versionID := k.uploadFile(coretest.Attorney, w.Matter, "avery-deposition.txt", []byte(depositionMD))
	k.SeedMarkdownRendition(k.Attorney, fileID, versionID, depositionMD)
	if r := k.do(coretest.Attorney, http.MethodPost, "/api/matters/"+w.Matter+"/files/"+fileID+"/rebuild", w.Matter, nil); r.Code != http.StatusOK {
		t.Fatalf("rebuild: %d %s", r.Code, r.Body)
	}
	var n int
	if err := k.ModuleDB(matterwiki.ID).QueryRow(`SELECT COUNT(*) FROM overlays o JOIN facts f ON f.id = o.fact_id WHERE f.file_id = $1 AND o.kind = 'relevance'`, fileID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n < 1 {
		t.Fatal("expected relevance overlays matched by fact_id")
	}
}
