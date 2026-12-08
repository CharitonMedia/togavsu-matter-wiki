package matterwiki

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const pagedCopy = "---\nsource: avery-deposition.pdf\npages: 2\n---\n\n## Page 1\n\nQ. Where were you?\nA. At Main and Oak.\n\n## Page 2\n\nA. Riley Placeholder said the light was red.\n\n"

// Doc Tender's "## Page N" headings are the pages, whatever byte ranges the structure
// pass claims, and the pages join back into the copy byte for byte.
func TestPageRanges_docTenderHeadings(t *testing.T) {
	var wrong structureOut
	wrong.Pages = append(wrong.Pages, struct {
		Page  int `json:"page"`
		Start int `json:"start"`
		End   int `json:"end"`
	}{Page: 1, Start: 0, End: 3})
	got := pageRanges(pagedCopy, wrong)
	if len(got) != 2 || got[0].Page != 1 || got[1].Page != 2 {
		t.Fatalf("pages: %+v", got)
	}
	var b strings.Builder
	for _, p := range got {
		b.WriteString(pagedCopy[p.Start:p.End])
	}
	if b.String() != pagedCopy {
		t.Fatal("pages do not join back into the copy")
	}
	if !strings.HasPrefix(pagedCopy[got[1].Start:], "## Page 2\n") {
		t.Fatalf("page 2 does not start at its heading: %q", pagedCopy[got[1].Start:got[1].End])
	}
	if !strings.Contains(pagedCopy[got[0].Start:got[0].End], "source: avery-deposition.pdf") {
		t.Fatal("the copy's header must stay on the first page")
	}
}

// Without headings, a structure answer whose ranges don't reproduce the document no
// longer fails the build: the document is one page.
func TestPageRanges_badStructureIsOnePage(t *testing.T) {
	doc := "Statement of Riley Placeholder.\nI saw the light.\n"
	var st structureOut
	st.Pages = append(st.Pages, struct {
		Page  int `json:"page"`
		Start int `json:"start"`
		End   int `json:"end"`
	}{Page: 1, Start: 0, End: 5})
	got := pageRanges(doc, st)
	if len(got) != 1 || got[0].Start != 0 || got[0].End != len(doc) || got[0].Page != 1 {
		t.Fatalf("pages: %+v", got)
	}
	// Valid ranges are used.
	st.Pages[0].End = 10
	st.Pages = append(st.Pages, struct {
		Page  int `json:"page"`
		Start int `json:"start"`
		End   int `json:"end"`
	}{Page: 2, Start: 10, End: len(doc)})
	if got := pageRanges(doc, st); len(got) != 2 {
		t.Fatalf("valid structure ranges not used: %+v", got)
	}
}

// Headings that do not rise are not read as pages.
func TestPageHeadings_mustRise(t *testing.T) {
	if got := pageHeadings("## Page 2\n\nx\n## Page 1\n\ny\n"); got != nil {
		t.Fatalf("falling headings read as pages: %+v", got)
	}
	if got := pageHeadings("text\n## Page 1\r\nx\n## Page 3\ny"); len(got) != 2 || got[1].Page != 3 {
		t.Fatalf("headings: %+v", got)
	}
}

// A reprocessed version carries a second Markdown copy; the newest of the current
// version is the one to build from.
func TestNewestMarkdown(t *testing.T) {
	rends := []rendition{
		{ID: "a", FileVersionID: "v1", Kind: "markdown"},
		{ID: "b", FileVersionID: "v2", Kind: "markdown"},
		{ID: "c", FileVersionID: "v2", Kind: "pdf"},
		{ID: "d", FileVersionID: "v2", Kind: "markdown"},
	}
	if got := newestMarkdown(rends, "v2"); got == nil || got.ID != "d" {
		t.Fatalf("got %+v want d", got)
	}
	if got := newestMarkdown(rends, "v1"); got == nil || got.ID != "a" {
		t.Fatalf("got %+v want a", got)
	}
	if got := newestMarkdown(rends, "v3"); got != nil {
		t.Fatalf("got %+v want none", got)
	}
	if got := newestMarkdown(rends, ""); got == nil || got.ID != "d" {
		t.Fatalf("got %+v want d", got)
	}
}

func TestContextToken_frameAddress(t *testing.T) {
	r := httptestRequest("GET", "/matter?matter_id=m&context=tok-1")
	if got := contextToken(r); got != "tok-1" {
		t.Fatalf("frame address token: %q", got)
	}
	r.Header.Set(ContextHeader, "tok-2")
	if got := contextToken(r); got != "tok-2" {
		t.Fatalf("header wins: %q", got)
	}
}

func httptestRequest(method, target string) *http.Request {
	return httptest.NewRequest(method, target, nil)
}

// The source page leaves out a page's own "## Page N" marker and the blank lines after
// it, keeps a copy header above it, and leaves any other line alone.
func TestDropPageMarker(t *testing.T) {
	got := pageRanges(pagedCopy, structureOut{})
	if len(got) != 2 {
		t.Fatalf("pages: %+v", got)
	}
	first := dropPageMarker(pagedCopy[got[0].Start:got[0].End], 1)
	if first != "---\nsource: avery-deposition.pdf\npages: 2\n---\n\nQ. Where were you?\nA. At Main and Oak.\n\n" {
		t.Fatalf("page 1: %q", first)
	}
	if second := dropPageMarker(pagedCopy[got[1].Start:got[1].End], 2); second != "A. Riley Placeholder said the light was red.\n\n" {
		t.Fatalf("page 2: %q", second)
	}
	for _, tc := range []struct {
		text string
		page int
	}{
		{"## Page 10\n\nText\n", 1},
		{"No marker here.\n", 1},
		{"## Page one\n", 1},
	} {
		if got := dropPageMarker(tc.text, tc.page); got != tc.text {
			t.Fatalf("changed %q to %q", tc.text, got)
		}
	}
}
