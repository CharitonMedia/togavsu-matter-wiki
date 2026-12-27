package acceptance

import (
	"encoding/json"
	"html"
	"net/http"
	"regexp"
	"strings"
	"testing"

	matterwiki "github.com/CharitonMedia/togavsu-matter-wiki"
	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

// F04: every wiki view fetches the module stylesheet from the module's asset base,
// never a bare root, and the stylesheet itself is served under the module prefix.
func TestF04_viewsStyleFromModulePrefix(t *testing.T) {
	k := installed(t)
	w := k.world()
	k.buildDoc(w.Matter, "avery-deposition.txt", false)

	wantsStyle := func(name string, page coretest.Resp) {
		t.Helper()
		if page.Code != http.StatusOK {
			t.Fatalf("%s: %d", name, page.Code)
		}
		if !strings.Contains(page.Body, `href="`+matterwiki.Prefix+`/static/style.css"`) {
			t.Fatalf("%s does not link the module stylesheet under the prefix: %s", name, page.Body)
		}
		if strings.Contains(page.Body, `href="/static/style.css"`) {
			t.Fatalf("%s still links a bare-root stylesheet: %s", name, page.Body)
		}
	}
	tab := k.Tab(coretest.Attorney, matterwiki.ID, "wiki", w.Matter)
	wantsStyle("wiki tab", tab)
	for _, item := range []string{"rebuild-all", "rebuild-one", "export"} {
		wantsStyle(item, k.matterItem(coretest.Attorney, item, w.Matter))
	}
	// The source view, opened the way a fact's citation opens it.
	link := regexp.MustCompile(`<a href="([^"]*?/source\?[^"]*)">`).FindStringSubmatch(tab.Body)
	if len(link) != 2 {
		t.Fatalf("no citation link on the wiki tab: %s", tab.Body)
	}
	src := k.Attorney.Do("GET", html.UnescapeString(link[1]), nil)
	wantsStyle("source view", src)

	// The stylesheet itself answers under the module prefix.
	css := k.Attorney.Do("GET", "/m/"+matterwiki.ID+"/static/style.css", nil)
	if css.Code != http.StatusOK || !strings.Contains(css.Body, ".fact") {
		t.Fatalf("static style.css under the module prefix: %d %s", css.Code, css.Body)
	}
}

var refRe = regexp.MustCompile(`reference ([0-9a-f-]+)`)

// A failed rebuild shows an actionable, sanitized message quoting the reference the
// full error was logged under; the document's existing facts survive the failure and
// a later good rebuild recovers them.
func TestF04_failedRebuildKeepsFactsAndSanitizesError(t *testing.T) {
	k := installed(t)
	w := k.world()
	fileID := k.buildDoc(w.Matter, "avery-deposition.txt", false)
	db := k.ModuleDB(matterwiki.ID)
	count := func() int {
		t.Helper()
		var n int
		if err := db.QueryRow(`SELECT COUNT(*) FROM facts WHERE file_id = $1`, fileID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := count()
	if before == 0 {
		t.Fatal("the first build produced no facts")
	}

	// The relevance pass answers garbage: the run fails, the stored facts stay.
	k.setReply(matterwiki.TaskRelevance, `{"scores":[{"fact_id":"a","score":"not-a-number"}]}`)
	r := k.do(coretest.Attorney, http.MethodPost, "/api/matters/"+w.Matter+"/files/"+fileID+"/rebuild", w.Matter, nil)
	if r.Code != http.StatusInternalServerError {
		t.Fatalf("failed rebuild answered %d: %s", r.Code, r.Body)
	}
	msg, _ := r.JSON["message"].(string)
	wantSanitized(t, msg)

	var state, errMsg string
	if err := db.QueryRow(`SELECT state, error FROM documents_built WHERE file_id = $1`, fileID).Scan(&state, &errMsg); err != nil {
		t.Fatal(err)
	}
	if state != "failed" {
		t.Fatalf("state=%s want failed", state)
	}
	wantSanitized(t, errMsg)
	// The same reference ties the stored message to the full error in the log.
	ref := refRe.FindStringSubmatch(errMsg)
	if len(ref) != 2 {
		t.Fatalf("stored error carries no reference: %q", errMsg)
	}
	if logs := k.logs.String(); !strings.Contains(logs, ref[1]) || !strings.Contains(logs, "relevance JSON") {
		t.Fatalf("the log does not carry the full error under reference %s:\n%s", ref[1], logs)
	}
	// The run history says the same, not the raw error.
	var runErr string
	if err := db.QueryRow(`SELECT error FROM runs WHERE file_id = $1 ORDER BY started_at DESC LIMIT 1`, fileID).Scan(&runErr); err != nil {
		t.Fatal(err)
	}
	wantSanitized(t, runErr)

	if after := count(); after != before {
		t.Fatalf("a failed rebuild changed the facts: %d -> %d", before, after)
	}
	if tab := k.wikiTab(w.Matter, ""); !strings.Contains(tab, "I was at the intersection") {
		t.Fatal("the failed rebuild hid the document's facts from the wiki tab")
	}

	// A good rebuild recovers: the document builds, the error clears, the facts and
	// the export are back.
	k.dropReply(matterwiki.TaskRelevance)
	if r := k.do(coretest.Attorney, http.MethodPost, "/api/matters/"+w.Matter+"/files/"+fileID+"/rebuild", w.Matter, nil); r.Code != http.StatusOK {
		t.Fatalf("recovered rebuild: %d %s", r.Code, r.Body)
	}
	if err := db.QueryRow(`SELECT state, error FROM documents_built WHERE file_id = $1`, fileID).Scan(&state, &errMsg); err != nil {
		t.Fatal(err)
	}
	if state != "built" || errMsg != "" {
		t.Fatalf("state=%s error=%q want built and no error", state, errMsg)
	}
	if after := count(); after != before {
		t.Fatalf("the recovered rebuild changed the facts: %d -> %d", before, after)
	}
	if _, text := k.export(w.Matter); !strings.Contains(text, "I was at the intersection") {
		t.Fatal("the export after recovery lacks the facts")
	}
}

// A pass that fails before any row is written leaves the stored facts untouched too:
// all four passes run first, then one transaction replaces the document's rows.
func TestF04_failedEarlyPassKeepsFacts(t *testing.T) {
	k := installed(t)
	w := k.world()
	fileID := k.buildDoc(w.Matter, "avery-deposition.txt", false)
	db := k.ModuleDB(matterwiki.ID)
	var before int
	if err := db.QueryRow(`SELECT COUNT(*) FROM facts WHERE file_id = $1`, fileID).Scan(&before); err != nil {
		t.Fatal(err)
	}
	if before == 0 {
		t.Fatal("the first build produced no facts")
	}

	k.setReply(matterwiki.TaskAssertions, `{"assertions":oops}`)
	r := k.do(coretest.Attorney, http.MethodPost, "/api/matters/"+w.Matter+"/files/"+fileID+"/rebuild", w.Matter, nil)
	if r.Code != http.StatusInternalServerError {
		t.Fatalf("failed rebuild answered %d: %s", r.Code, r.Body)
	}
	var state, errMsg string
	if err := db.QueryRow(`SELECT state, error FROM documents_built WHERE file_id = $1`, fileID).Scan(&state, &errMsg); err != nil {
		t.Fatal(err)
	}
	if state != "failed" {
		t.Fatalf("state=%s want failed", state)
	}
	wantSanitized(t, errMsg)
	var after int
	if err := db.QueryRow(`SELECT COUNT(*) FROM facts WHERE file_id = $1`, fileID).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if after != before {
		t.Fatalf("a failed pass changed the facts: %d -> %d", before, after)
	}
	k.dropReply(matterwiki.TaskAssertions)
}

// A wiki with no facts because a build failed says so; a matter with nothing to say
// says that instead. The JSON carries the same distinction.
func TestF04_unavailableInferenceIsNotAnEmptyWiki(t *testing.T) {
	k := installed(t)
	w := k.world()
	fileID, versionID := k.uploadFile(coretest.Attorney, w.Matter, "avery-deposition.txt", []byte(depositionMD))
	k.SeedMarkdownRendition(k.Attorney, fileID, versionID, depositionMD)

	// Nothing has been asked of the wiki yet: an empty wiki, and the JSON says
	// inference is available.
	wikiJSON := func() map[string]any {
		t.Helper()
		r := k.do(coretest.Attorney, http.MethodGet, "/api/matters/"+w.Matter+"/wiki", w.Matter, nil)
		if r.Code != http.StatusOK {
			t.Fatalf("wiki: %d %s", r.Code, r.Body)
		}
		var data map[string]any
		if err := json.Unmarshal([]byte(r.Body), &data); err != nil {
			t.Fatal(err)
		}
		return data
	}
	if data := wikiJSON(); data["inference_unavailable"] != false {
		t.Fatalf("an empty wiki says inference_unavailable=%v", data["inference_unavailable"])
	}
	if tab := k.wikiTab(w.Matter, ""); !strings.Contains(tab, "No facts yet.") {
		t.Fatalf("an empty wiki does not say so: %s", tab)
	}

	// A build that fails leaves the wiki with no facts: the wiki must not call that
	// an empty matter.
	k.setReply(matterwiki.TaskStructure, `{"pages":oops}`)
	if r := k.do(coretest.Attorney, http.MethodPost, "/api/matters/"+w.Matter+"/files/"+fileID+"/rebuild", w.Matter, nil); r.Code != http.StatusInternalServerError {
		t.Fatalf("failed rebuild: %d %s", r.Code, r.Body)
	}
	k.dropReply(matterwiki.TaskStructure)
	data := wikiJSON()
	if data["inference_unavailable"] != true {
		t.Fatalf("a failed build's empty wiki says inference_unavailable=%v", data["inference_unavailable"])
	}
	docs, _ := data["documents"].([]any)
	if len(docs) != 1 {
		t.Fatalf("documents: %v", data["documents"])
	}
	if state, _ := docs[0].(map[string]any)["state"].(string); state != "failed" {
		t.Fatalf("document state %q want failed", state)
	}
	tab := k.wikiTab(w.Matter, "")
	if strings.Contains(tab, "No facts yet.") {
		t.Fatalf("a failed build's empty wiki calls itself empty: %s", tab)
	}
	if !strings.Contains(tab, "waiting for a rebuild") {
		t.Fatalf("the tab does not say the facts are waiting on a rebuild: %s", tab)
	}
}

// wantSanitized checks a message a viewer sees: it quotes a reference and carries
// nothing of the raw error, the core's paths or an internal host.
func wantSanitized(t *testing.T, msg string) {
	t.Helper()
	if msg == "" {
		t.Fatal("a failed operation left no message")
	}
	if !strings.Contains(msg, "reference ") {
		t.Fatalf("message carries no reference: %q", msg)
	}
	for _, leak := range []string{"unmarshal", "relevance JSON", "assertions JSON", "structure JSON", "/api/v1/", "http://", "127.0.0.1"} {
		if strings.Contains(msg, leak) {
			t.Fatalf("message leaks %q: %q", leak, msg)
		}
	}
}
