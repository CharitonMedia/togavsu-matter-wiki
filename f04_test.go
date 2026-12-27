package matterwiki

import (
	"bytes"
	"encoding/json"
	"errors"
	"html/template"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// F04 regressions: the module's own stylesheet is fetched from the module's asset
// base, a failed operation shows a sanitized message quoting a log reference instead
// of the raw error, and a wiki with no facts says whether that is inference the
// module could not run or a matter with nothing to say.

// Every view links the module stylesheet under the module prefix, never a bare root.
// A screen keeps the core's own stylesheet for its setup bar.
func TestF04_stylesheetUsesModulePrefix(t *testing.T) {
	s := New(Config{})
	for _, screen := range []bool{false, true} {
		w := httptest.NewRecorder()
		s.renderPage(w, "Wiki", template.HTML("<p>x</p>"), screen)
		body := w.Body.String()
		if !strings.Contains(body, `href="`+Prefix+`/static/style.css"`) {
			t.Fatalf("screen=%t: view does not link the module stylesheet under the prefix: %s", screen, body)
		}
		if strings.Contains(body, `href="/static/style.css"`) {
			t.Fatalf("screen=%t: view still links a bare-root stylesheet: %s", screen, body)
		}
		if screen != strings.Contains(body, `href="/ui/static/app.css"`) {
			t.Fatalf("screen=%t: core stylesheet linked %t", screen, strings.Contains(body, `href="/ui/static/app.css"`))
		}
	}
}

// The full error goes to the log under a unique reference; the message a viewer sees
// quotes the reference and carries nothing of the raw error.
func TestF04_logRefKeepsRawErrorOutOfTheViewer(t *testing.T) {
	var buf bytes.Buffer
	s := New(Config{Log: log.New(&buf, "", 0)})
	raw := errors.New(`core /api/v1/ai/calls: 500 {"detail":"upstream http://internal.provider.test failed"}`)

	ref := s.logRef("build", raw)
	if ref == "" {
		t.Fatal("logRef returned no reference")
	}
	if ref2 := s.logRef("build", raw); ref2 == ref {
		t.Fatal("logRef reused a reference")
	}
	logged := buf.String()
	if !strings.Contains(logged, raw.Error()) {
		t.Fatalf("the log does not carry the full error: %s", logged)
	}
	if !strings.Contains(logged, ref) {
		t.Fatalf("the log does not carry the reference: %s", logged)
	}

	msg := refMessage("The wiki build failed.", ref)
	if want := "The wiki build failed. Try again; if it keeps failing, quote reference " + ref + " to support."; msg != want {
		t.Fatalf("the viewer message is not the fixed reference text: %s", msg)
	}
	for _, leak := range []string{"/api/v1/", "internal.provider.test", "upstream"} {
		if strings.Contains(msg, leak) {
			t.Fatalf("the viewer message leaks %q: %s", leak, msg)
		}
	}

	note := noteRefs(waitingNote, ref)
	if !strings.HasPrefix(note, waitingNote) || !strings.Contains(note, ref) {
		t.Fatalf("the stored note lost the waiting note or the reference: %s", note)
	}
}

// A stored error is bounded and is fixed module text, never raw error text.
func TestF04_truncateErrBoundsStoredMessage(t *testing.T) {
	if got := truncateErr("short"); got != "short" {
		t.Fatalf("truncateErr cut a short message: %q", got)
	}
	long := strings.Repeat("x", errMsgLimit*2)
	if got := truncateErr(long); len(got) != errMsgLimit {
		t.Fatalf("truncateErr kept %d bytes, want %d", len(got), errMsgLimit)
	}
}

// A wiki with no facts says why: inference that could not run is not an empty matter.
func TestF04_emptyWikiNoteDistinguishesUnavailableInference(t *testing.T) {
	empty := emptyWikiNote(wikiData{})
	if empty != "No facts yet." {
		t.Fatalf("a genuinely empty matter says %q", empty)
	}
	unavailable := emptyWikiNote(wikiData{InferenceUnavailable: true})
	if unavailable == empty {
		t.Fatal("unavailable inference shows the empty-matter message")
	}
	if !strings.Contains(unavailable, "rebuild") {
		t.Fatalf("the unavailable message is not actionable: %q", unavailable)
	}
}

// The wiki API says the same in JSON: inference_unavailable is false for a matter
// with nothing to say and true when a build failed or waits.
func TestF04_wikiDataReportsInferenceUnavailable(t *testing.T) {
	for _, tc := range []struct {
		data wikiData
		want string
	}{
		{wikiData{}, `"inference_unavailable":false`},
		{wikiData{InferenceUnavailable: true}, `"inference_unavailable":true`},
	} {
		b, err := json.Marshal(tc.data)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), tc.want) {
			t.Fatalf("wiki JSON lacks %s: %s", tc.want, b)
		}
	}
}

func mustJSON[T any](t *testing.T, s string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// planFacts keeps every row that can show its source and counts the rest; the build
// writes nothing until all four passes have answered.
func TestF04_planFactsLeavesUnsourceableRowsOut(t *testing.T) {
	s := New(Config{})
	as := mustJSON[assertionsOut](t, `{"assertions":[
		{"page":1,"declarant":"Avery Sample","text":"I was at the intersection.","kind":"assertion"},
		{"page":9,"declarant":"Avery Sample","text":"A page the document lacks.","kind":"assertion"},
		{"page":1,"declarant":"  ","text":"Nobody said this.","kind":"assertion"}]}`)
	rp := mustJSON[reportedOut](t, `{"pairs":[
		{"page":1,"declarant":"Avery Sample","report_text":"Riley Placeholder said the light was red.","reported_text":"the light was red","reported_declarant":"Riley Placeholder"}]}`)

	facts, derivs, dropped := s.planFacts(as, rp, map[int]bool{1: true})
	if dropped != 2 {
		t.Fatalf("dropped %d, want 2 (a page the document lacks, a blank declarant)", dropped)
	}
	if len(facts) != 3 {
		t.Fatalf("kept %d facts, want 3 (one assertion plus the reported-speech pair)", len(facts))
	}
	if len(derivs) != 1 || derivs[0].from != facts[1].id || derivs[0].to != facts[2].id {
		t.Fatalf("derivation does not link the report to the reported fact: %+v", derivs)
	}
	seen := map[string]bool{}
	for _, f := range facts {
		if seen[f.id] {
			t.Fatalf("planFacts reused an id: %s", f.id)
		}
		seen[f.id] = true
	}
	if facts[0].kind != "assertion" || facts[1].kind != "report" || facts[2].kind != "reported" {
		t.Fatalf("fact kinds: %s %s %s", facts[0].kind, facts[1].kind, facts[2].kind)
	}
}

// matchOverlays keeps the scores that name a planned fact and drops the rest, so a
// stale or invented fact_id cannot file an overlay.
func TestF04_matchOverlaysKeepsKnownFactIDs(t *testing.T) {
	facts := []factPlan{{id: "f-1"}, {id: "f-2"}}
	rel := mustJSON[relevanceOut](t, `{"scores":[
		{"fact_id":"f-2","score":80,"note":"signal"},
		{"fact_id":"f-gone","score":90,"note":"stale"},
		{"fact_id":"f-1","score":90,"note":"location"}]}`)
	got := matchOverlays(rel, facts)
	if len(got) != 2 || got[0].factID != "f-2" || got[1].factID != "f-1" {
		t.Fatalf("overlays: %+v", got)
	}
}

// The static handler serves the module's own stylesheet from the embedded pages.
func TestF04_staticServesModuleStylesheet(t *testing.T) {
	s := New(Config{})
	h := s.Handler()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/static/style.css", nil))
	if w.Code != http.StatusOK || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/css") {
		t.Fatalf("static style.css: %d %q", w.Code, w.Header().Get("Content-Type"))
	}
	if !strings.Contains(w.Body.String(), ".fact") {
		t.Fatal("static style.css is not the module stylesheet")
	}
}
