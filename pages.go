package matterwiki

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"html"
	"html/template"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/CharitonMedia/togavsu/pkg/modulekit"
)

func (s *Server) matterID(r *http.Request, v viewer) string {
	if id := r.PathValue("matter_id"); id != "" {
		return id
	}
	if id := r.URL.Query().Get("matter_id"); id != "" {
		return id
	}
	return v.MatterID
}

func (s *Server) requireMatter(w http.ResponseWriter, r *http.Request, v viewer, matterID string) bool {
	if matterID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"code": "invalid_input", "message": "matter_id is required"})
		return false
	}
	if err := s.getMatter(r.Context(), v.Token, matterID); err != nil {
		if isStatus(err, http.StatusNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"code": "not_found", "message": "matter not found"})
			return false
		}
		writeJSON(w, http.StatusBadGateway, map[string]string{"code": "unavailable", "message": "could not read the matter"})
		return false
	}
	return true
}

func (s *Server) matterPage(w http.ResponseWriter, r *http.Request, v viewer) {
	matterID := s.matterID(r, v)
	if !s.requireMatter(w, r, v, matterID) {
		return
	}
	decl := r.URL.Query().Get("declarant")
	fileFilter := r.URL.Query().Get("file_id")
	minScore, _ := strconv.Atoi(r.URL.Query().Get("min_score"))
	if r.URL.Query().Get("min_score") == "" {
		minScore, _ = strconv.Atoi(s.moduleSetting(r.Context(), "relevance_min_score"))
	}
	data, err := s.loadWiki(r.Context(), v.Token, matterID, decl, fileFilter, minScore)
	if err != nil {
		s.render(w, "Wiki", template.HTML(`<p class="err">Could not load the wiki.</p>`))
		return
	}
	hidden := postFields(r, v)
	back := wikiFilter(r.URL.Query())
	var b strings.Builder
	b.WriteString(`<h1>Wiki</h1>`)
	b.WriteString(`<p class="muted">Every fact shows its source and declarant. Filter by declarant, document or relevance.</p>`)
	if notice := r.URL.Query().Get("notice"); notices[notice] != "" {
		b.WriteString(`<p class="notice">` + html.EscapeString(notices[notice]) + `</p>`)
	}
	if data.NotLoaded > zero {
		b.WriteString(`<p class="err" role="alert">Some documents couldn't be loaded, so their facts are missing here. Reload the page to try again.</p>`)
	}
	s.layout(r, v, "wiki").draw(&b, func(panel string) string {
		var p strings.Builder
		switch panel {
		case "actions":
			p.WriteString(`<div class="actions">`)
			p.WriteString(`<form method="post" action="` + Prefix + `/api/matters/` + url.PathEscape(matterID) + `/rebuild">`)
			p.WriteString(hidden)
			p.WriteString(`<button type="submit">Rebuild from documents</button></form>`)
			if firmMember(v.Roles) {
				p.WriteString(`<form method="post" action="` + Prefix + `/api/matters/` + url.PathEscape(matterID) + `/export">`)
				p.WriteString(hidden)
				p.WriteString(`<button type="submit">Export</button></form>`)
			}
			p.WriteString(`</div>`)
		case "filters":
			// The core opens this frame with the context token in its address; the filter
			// form carries it on so a filtered view still opens.
			p.WriteString(`<form class="filters" method="get"><input type="hidden" name="matter_id" value="` + html.EscapeString(matterID) + `">`)
			p.WriteString(`<input type="hidden" name="context" value="` + html.EscapeString(v.Token) + `">`)
			p.WriteString(`<label>Declarant <input name="declarant" value="` + html.EscapeString(decl) + `"></label>`)
			p.WriteString(`<label>Document <select name="file_id"><option value="">All documents</option>`)
			for _, d := range data.Documents {
				sel := ""
				if d.FileID == fileFilter {
					sel = " selected"
				}
				p.WriteString(`<option value="` + html.EscapeString(d.FileID) + `"` + sel + `>` + html.EscapeString(docLabel(d.Name, d.Exhibit)) + `</option>`)
			}
			p.WriteString(`</select></label>`)
			p.WriteString(`<label>Min relevance <input name="min_score" value="` + strconv.Itoa(minScore) + `"></label>`)
			p.WriteString(`<button type="submit">Filter</button></form>`)
		case "status":
			p.WriteString(`<ul class="status-list">`)
			for _, d := range data.Documents {
				p.WriteString(`<li><strong>` + html.EscapeString(docLabel(d.Name, d.Exhibit)) + `</strong>: ` + html.EscapeString(d.State))
				if d.Error != "" {
					p.WriteString(` <span class="muted">(` + html.EscapeString(d.Error) + `)</span>`)
				}
				p.WriteString(` <form style="display:inline" method="post" action="` + Prefix + `/api/matters/` + url.PathEscape(matterID) + `/files/` + url.PathEscape(d.FileID) + `/rebuild">`)
				p.WriteString(hidden)
				p.WriteString(`<button type="submit">Rebuild</button></form>`)
				p.WriteString(`</li>`)
			}
			p.WriteString(`</ul>`)
		case "pages":
			s.writePages(&p, matterID, v.Token, back, data)
		}
		return p.String()
	})
	s.renderScreen(w, "Wiki", template.HTML(b.String()))
}

// writePages writes the wiki's pages, each with its facts in order; a fact on no page
// (built before pages were filed) is listed under Other facts.
func (s *Server) writePages(b *strings.Builder, matterID, tok string, back url.Values, data wikiData) {
	byID := map[string]wikiFact{}
	for _, f := range data.Facts {
		byID[f.ID] = f
	}
	shown := map[string]bool{}
	for _, pg := range data.Pages {
		b.WriteString(`<section class="wiki-page" id="` + html.EscapeString(pg.Slug) + `"><h2>` + html.EscapeString(pg.Title) + `</h2>`)
		for _, id := range pg.FactIDs {
			if f, ok := byID[id]; ok && !shown[id] {
				shown[id] = true
				s.writeFact(b, matterID, tok, back, f)
			}
		}
		b.WriteString(`</section>`)
	}
	var rest []wikiFact
	for _, f := range data.Facts {
		if !shown[f.ID] {
			rest = append(rest, f)
		}
	}
	if len(rest) > zero {
		b.WriteString(`<section class="wiki-page"><h2>Other facts</h2>`)
		for _, f := range rest {
			s.writeFact(b, matterID, tok, back, f)
		}
		b.WriteString(`</section>`)
	}
	if len(data.Pages) == zero && len(rest) == zero {
		b.WriteString(`<p class="muted">` + html.EscapeString(emptyWikiNote(data)) + `</p>`)
	}
}

// emptyWikiNote is what the pages panel says when the wiki lists no facts. A wiki with
// no facts because a build failed or is waiting for a rebuild is not the same as a
// matter with nothing to say, so each gets its own message.
func emptyWikiNote(data wikiData) string {
	if data.InferenceUnavailable {
		return "No facts are shown because a document's wiki build failed or is waiting for a rebuild. Rebuild the document, then reload this page."
	}
	return "No facts yet."
}

// writeFact writes one fact with its declarant and its citation, which links to the
// verbatim text of the page it came from (verification at the point of use). The link
// carries the Wiki tab's filter so the source page's way back restores it.
func (s *Server) writeFact(b *strings.Builder, matterID, tok string, back url.Values, f wikiFact) {
	cls := "fact"
	if f.Privileged {
		cls += " privileged"
	}
	q := url.Values{"matter_id": {matterID}, "file_id": {f.FileID}, "page": {strconv.Itoa(f.Page)}, "context": {tok}}
	for key, vals := range back {
		q[backPrefix+key] = vals
	}
	src := Prefix + "/source?" + q.Encode()
	b.WriteString(`<div class="` + cls + `"><div class="text">` + html.EscapeString(f.Text) + `</div>`)
	b.WriteString(`<div class="meta">` + html.EscapeString(f.Declarant) + ` · <a href="` + html.EscapeString(src) + `">` + html.EscapeString(citation(f)) + `</a>`)
	if f.Relevance != nil {
		b.WriteString(fmt.Sprintf(` · relevance %d`, *f.Relevance))
	}
	b.WriteString(`</div></div>`)
}

// docLabel names a document the same way everywhere on the module's pages: the exhibit
// number with the file name when discovery numbered the document, otherwise the file name.
func docLabel(fileName, exhibit string) string {
	if exhibit != "" {
		return fmt.Sprintf("Ex. %s (%s)", exhibit, fileName)
	}
	return fileName
}

// citation is a fact's source: the document's label and the page.
func citation(f wikiFact) string {
	return fmt.Sprintf("%s, p. %d", docLabel(f.FileName, f.Exhibit), f.Page)
}

// filterKeys are the Wiki tab's filter fields. backPrefix marks them on a source page's
// address, where file_id already names the source document.
var filterKeys = []string{"declarant", "file_id", "min_score"}

const backPrefix = "from_"

// wikiFilter keeps the Wiki tab filter fields that are set in q.
func wikiFilter(q url.Values) url.Values {
	out := url.Values{}
	for _, key := range filterKeys {
		if v := q.Get(key); v != "" {
			out.Set(key, v)
		}
	}
	return out
}

// backFilter reads the Wiki tab filter a source page's address carries.
func backFilter(q url.Values) url.Values {
	out := url.Values{}
	for _, key := range filterKeys {
		if v := q.Get(backPrefix + key); v != "" {
			out.Set(key, v)
		}
	}
	return out
}

// sourcePage is the verbatim layer 1 text of one page of a document, as the fact's
// source link opens it.
type sourcePage struct {
	MatterID string `json:"matter_id"`
	FileID   string `json:"file_id"`
	FileName string `json:"file_name"`
	Exhibit  string `json:"exhibit_number,omitempty"`
	Page     int    `json:"page"`
	Text     string `json:"text"`
}

// loadSource reads one page of layer 1 for a viewer. The file must be readable by the
// viewer (the core decides) and belong to the matter; otherwise it is not found.
func (s *Server) loadSource(ctx context.Context, tok, matterID, fileID string, page int) (sourcePage, error) {
	f, err := s.getFile(ctx, tok, fileID)
	if err != nil {
		return sourcePage{}, err
	}
	if f.MatterID != matterID {
		return sourcePage{}, errMatterMismatch
	}
	out := sourcePage{MatterID: matterID, FileID: fileID, FileName: f.Name, Page: page}
	if err := s.c.DB.QueryRowContext(ctx, `SELECT l.text FROM layer1_text l JOIN documents_built d ON d.file_id = l.file_id
WHERE l.file_id = $1 AND l.page = $2 AND d.matter_id = $3`, fileID, page, matterID).Scan(&out.Text); err != nil {
		return sourcePage{}, err
	}
	// Doc Tender's "## Page N" line is the page's marker when the page splitting read the
	// document's headings as pages; the heading above the text names the page instead.
	// Layer 1 keeps the line, so the pages still join back into the document.
	var doc string
	if err := s.c.DB.QueryRowContext(ctx, `SELECT string_agg(text, '' ORDER BY page) FROM layer1_text WHERE file_id = $1`, fileID).Scan(&doc); err != nil {
		return sourcePage{}, err
	}
	if len(pageHeadings(doc)) > zero {
		out.Text = dropPageMarker(out.Text, page)
	}
	out.Exhibit = s.exhibitNumber(ctx, tok, fileID)
	return out, nil
}

// dropPageMarker takes the "## Page N" line for page out of a page's text, with the blank
// lines right after it. Text without that line comes back unchanged.
func dropPageMarker(text string, page int) string {
	for off := zero; off < len(text); {
		line, next := text[off:], len(text)
		if end := strings.IndexByte(text[off:], '\n'); end >= zero {
			line, next = text[off:off+end], off+end+one
		}
		if rest, ok := strings.CutPrefix(strings.TrimRight(line, "\r"), "## Page "); ok {
			if n, err := strconv.Atoi(rest); err == nil && n == page {
				return text[:off] + strings.TrimLeft(text[next:], "\r\n")
			}
		}
		off = next
	}
	return text
}

func (s *Server) sourceFor(w http.ResponseWriter, r *http.Request, v viewer, matterID, fileID, pageRaw string, asPage bool) {
	if !s.requireMatter(w, r, v, matterID) {
		return
	}
	page, err := strconv.Atoi(pageRaw)
	if err != nil || page < one {
		writeJSON(w, http.StatusBadRequest, map[string]string{"code": "invalid_input", "message": "page is a page number"})
		return
	}
	src, err := s.loadSource(r.Context(), v.Token, matterID, fileID, page)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) || errors.Is(err, errMatterMismatch) || isStatus(err, http.StatusNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"code": "not_found", "message": "that page is not in the wiki"})
			return
		}
		writeJSON(w, http.StatusBadGateway, map[string]string{"code": "unavailable", "message": "could not read the page"})
		return
	}
	if !asPage {
		writeJSON(w, http.StatusOK, src)
		return
	}
	cite := citation(wikiFact{FileName: src.FileName, Exhibit: src.Exhibit, Page: src.Page})
	var b strings.Builder
	b.WriteString(`<h1>` + html.EscapeString(cite) + `</h1>`)
	s.layout(r, v, "source").draw(&b, func(panel string) string {
		if panel == "back" {
			return `<p><a href="` + html.EscapeString(filteredTabURL(matterID, v.Token, backFilter(r.URL.Query()))) + `">Back to the wiki</a></p>`
		}
		return `<p class="muted">The page exactly as Doc Tender's Markdown copy has it.</p>` +
			`<pre class="source">` + html.EscapeString(src.Text) + `</pre>`
	})
	s.renderScreen(w, "Source", template.HTML(b.String()))
}

func (s *Server) sourcePageHTML(w http.ResponseWriter, r *http.Request, v viewer) {
	q := r.URL.Query()
	s.sourceFor(w, r, v, s.matterID(r, v), q.Get("file_id"), q.Get("page"), true)
}

func (s *Server) sourceAPI(w http.ResponseWriter, r *http.Request, v viewer) {
	s.sourceFor(w, r, v, r.PathValue("matter_id"), r.PathValue("file_id"), r.PathValue("page"), false)
}

// postFields are the hidden fields every form on a module page posts: the frame's CSRF
// token, the viewer's context token, and _return so the endpoint answers a person's
// form by going back to the Wiki tab instead of with JSON.
func postFields(r *http.Request, v viewer) string {
	return `<input type="hidden" name="csrf" value="` + html.EscapeString(r.Header.Get(modulekit.FrameSessionCSRFHeader)) + `">` +
		`<input type="hidden" name="context" value="` + html.EscapeString(v.Token) + `">` +
		`<input type="hidden" name="_return" value="wiki">`
}

// notices are the plain-words results a form shows back on the Wiki tab.
var notices = map[string]string{
	"rebuilt":  "The wiki was rebuilt from the documents.",
	"building": "That document is already building; it rebuilds again from its newest copy when the build ends.",
	"exported": "The export was saved on the matter as a work-product file. It isn't shared with the client unless someone turns on Share with Client.",
}

// formReturn says whether a request is a person's form post that should go back to the
// Wiki tab. Agents post JSON or no _return field and get JSON.
func formReturn(r *http.Request) bool {
	if r.Method != http.MethodPost {
		return false
	}
	ct := r.Header.Get("Content-Type")
	if !strings.HasPrefix(ct, "application/x-www-form-urlencoded") && !strings.HasPrefix(ct, "multipart/form-data") {
		return false
	}
	_ = r.ParseForm()
	return r.PostFormValue("_return") == "wiki"
}

// tabURL is the Wiki tab for the matter, with the viewer's context token in its address
// the way the core opens the frame.
func tabURL(matterID, tok, notice string) string {
	q := url.Values{"matter_id": {matterID}, "context": {tok}}
	if notice != "" {
		q.Set("notice", notice)
	}
	return Prefix + "/matter?" + q.Encode()
}

// filteredTabURL is the Wiki tab with a filter set, as a source page's way back opens it.
func filteredTabURL(matterID, tok string, filter url.Values) string {
	q := url.Values{"matter_id": {matterID}, "context": {tok}}
	for key, vals := range filter {
		q[key] = vals
	}
	return Prefix + "/matter?" + q.Encode()
}

// answer ends a write: a person's form goes back to the Wiki tab with a notice; an agent
// gets the JSON body.
func (s *Server) answer(w http.ResponseWriter, r *http.Request, v viewer, matterID string, status int, notice string, body any) {
	if formReturn(r) {
		http.Redirect(w, r, tabURL(matterID, v.Token, notice), http.StatusSeeOther)
		return
	}
	writeJSON(w, status, body)
}

// refuse ends a write that failed: a person's form gets a page saying what went wrong
// with a way back to the Wiki tab; an agent gets the JSON problem.
func (s *Server) refuse(w http.ResponseWriter, r *http.Request, v viewer, matterID string, status int, code, message string) {
	if formReturn(r) && matterID != "" {
		w.WriteHeader(status)
		s.render(w, "Wiki", template.HTML(`<h1>Wiki</h1><p class="err">`+html.EscapeString(message)+`</p>`+
			`<p><a href="`+html.EscapeString(tabURL(matterID, v.Token, ""))+`">Back to the wiki</a></p>`))
		return
	}
	writeJSON(w, status, map[string]string{"code": code, "message": message})
}

func (s *Server) rebuildAllPage(w http.ResponseWriter, r *http.Request, v viewer) {
	matterID := s.matterID(r, v)
	if !s.requireMatter(w, r, v, matterID) {
		return
	}
	var b strings.Builder
	b.WriteString(`<h1>Rebuild from documents</h1>`)
	s.layout(r, v, "rebuild").draw(&b, func(panel string) string {
		if panel == "about" {
			return `<p class="muted">Builds the wiki again from the newest Markdown copy of every document on the matter. Each document runs four AI passes.</p>`
		}
		return `<form method="post" action="` + Prefix + `/api/matters/` + url.PathEscape(matterID) + `/rebuild">` + postFields(r, v) +
			`<button type="submit">Rebuild from documents</button></form>`
	})
	s.renderScreen(w, "Rebuild from documents", template.HTML(b.String()))
}

func (s *Server) rebuildOnePage(w http.ResponseWriter, r *http.Request, v viewer) {
	matterID := s.matterID(r, v)
	if !s.requireMatter(w, r, v, matterID) {
		return
	}
	files, err := s.listMatterFiles(r.Context(), v.Token, matterID)
	if err != nil {
		s.render(w, "Rebuild document", template.HTML(`<p class="err">Could not list the matter's documents.</p>`))
		return
	}
	var b strings.Builder
	b.WriteString(`<h1>Rebuild document</h1>`)
	s.layout(r, v, "rebuild-one").draw(&b, func(panel string) string {
		if panel == "about" {
			return `<p class="muted">Rebuilding one document replaces only that document's facts and keeps the run history.</p>`
		}
		var p strings.Builder
		if len(files) == zero {
			p.WriteString(`<p>No documents on this matter.</p>`)
		}
		p.WriteString(`<ul class="status-list">`)
		for _, f := range files {
			p.WriteString(`<li><strong>` + html.EscapeString(f.Name) + `</strong> <form style="display:inline" method="post" action="` +
				Prefix + `/api/matters/` + url.PathEscape(matterID) + `/files/` + url.PathEscape(f.ID) + `/rebuild">` + postFields(r, v) +
				`<button type="submit">Rebuild</button></form></li>`)
		}
		p.WriteString(`</ul>`)
		return p.String()
	})
	s.renderScreen(w, "Rebuild document", template.HTML(b.String()))
}

func (s *Server) exportPage(w http.ResponseWriter, r *http.Request, v viewer) {
	matterID := s.matterID(r, v)
	if !s.requireMatter(w, r, v, matterID) {
		return
	}
	var b strings.Builder
	b.WriteString(`<h1>Export wiki</h1>`)
	s.layout(r, v, "export").draw(&b, func(panel string) string {
		if panel == "about" {
			return `<p class="muted">Saves the wiki as a Markdown file on the matter, marked work product, with privileged facts flagged. The file isn't shared with the client unless someone turns on Share with Client. Accountants can't see it.</p>`
		}
		if !firmMember(v.Roles) {
			return `<p class="muted">Export is for the firm's attorneys, staff and admins: it is the firm's work product.</p>`
		}
		return `<form method="post" action="` + Prefix + `/api/matters/` + url.PathEscape(matterID) + `/export">` + postFields(r, v) +
			`<button type="submit">Export</button></form>`
	})
	s.renderScreen(w, "Export wiki", template.HTML(b.String()))
}

type wikiFact struct {
	ID         string `json:"id"`
	FileID     string `json:"file_id"`
	FileName   string `json:"file_name"`
	Page       int    `json:"page"`
	Declarant  string `json:"declarant"`
	Text       string `json:"text"`
	Kind       string `json:"kind"`
	Privileged bool   `json:"privileged"`
	Exhibit    string `json:"exhibit_number,omitempty"`
	Relevance  *int   `json:"relevance,omitempty"`
}

type wikiDoc struct {
	FileID  string `json:"file_id"`
	Name    string `json:"name"`
	Exhibit string `json:"-"`
	State   string `json:"state"`
	Error   string `json:"error,omitempty"`
}

// wikiPage is one page of the wiki: a section the structure pass found, with the facts
// filed under it in order. Only facts the viewer can read are listed.
type wikiPage struct {
	Slug    string   `json:"slug"`
	Title   string   `json:"title"`
	FactIDs []string `json:"fact_ids"`
}

type wikiData struct {
	MatterID  string     `json:"matter_id"`
	Documents []wikiDoc  `json:"documents"`
	Pages     []wikiPage `json:"pages"`
	Facts     []wikiFact `json:"facts"`

	// NotLoaded counts the documents left out because reading them failed, not because the
	// viewer can't read them.
	NotLoaded int `json:"documents_not_loaded"`

	// InferenceUnavailable says a visible document's build failed or is still waiting
	// for a rebuild, so missing facts may be inference the module could not run rather
	// than a matter with nothing to say.
	InferenceUnavailable bool `json:"inference_unavailable"`

	// privilegeLogRead is false when discovery's privilege log was not available, so only
	// facts from firm-only files are flagged.
	privilegeLogRead bool
}

// loadWiki reads the matter's wiki for a viewer. A fact is privileged when its file is
// attorney-only or on discovery's privilege log now, so a change to either shows at once.
func (s *Server) loadWiki(ctx context.Context, tok, matterID, declarant, fileID string, minScore int) (wikiData, error) {
	out := wikiData{MatterID: matterID}
	privileged, logRead, err := s.privilegedFiles(ctx, tok, matterID)
	if err != nil {
		return out, err
	}
	out.privilegeLogRead = logRead
	names := map[string]string{}
	exhibits := map[string]string{}
	attorneyOnly := map[string]bool{}
	readable := map[string]bool{}
	rows, err := s.c.DB.QueryContext(ctx, `SELECT file_id, state, error FROM documents_built WHERE matter_id = $1 ORDER BY updated_at DESC`, matterID)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var d wikiDoc
		if err := rows.Scan(&d.FileID, &d.State, &d.Error); err != nil {
			return out, err
		}
		if f, err := s.getFile(ctx, tok, d.FileID); err == nil {
			d.Name = f.Name
			d.Exhibit = s.exhibitNumber(ctx, tok, d.FileID)
			names[d.FileID], exhibits[d.FileID], readable[d.FileID] = d.Name, d.Exhibit, true
			attorneyOnly[d.FileID] = f.AttorneyOnly
			out.Documents = append(out.Documents, d)
			// A failed or waiting build means the wiki's silence about this document
			// may be inference the module could not run, not an empty matter.
			if d.State == "failed" || d.State == "queued" {
				out.InferenceUnavailable = true
			}
		} else {
			// Drop documents whose file the viewer cannot read (core decides).
			readable[d.FileID] = false
			s.noteNotLoaded(&out, d.FileID, err)
		}
	}
	if err := rows.Err(); err != nil {
		return out, err
	}

	q := `SELECT f.id, f.file_id, f.page, f.declarant, f.text, f.kind, o.score
FROM facts f LEFT JOIN overlays o ON o.fact_id = f.id AND o.kind = 'relevance'
WHERE f.matter_id = $1`
	args := []any{matterID}
	n := two
	if declarant != "" {
		q += fmt.Sprintf(` AND f.declarant = $%d`, n)
		args = append(args, declarant)
		n++
	}
	if fileID != "" {
		q += fmt.Sprintf(` AND f.file_id = $%d`, n)
		args = append(args, fileID)
		n++
	}
	q += ` ORDER BY f.page, f.created_at`
	frows, err := s.c.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return out, err
	}
	defer frows.Close()
	for frows.Next() {
		var f wikiFact
		var score sqlNullInt
		if err := frows.Scan(&f.ID, &f.FileID, &f.Page, &f.Declarant, &f.Text, &f.Kind, &score); err != nil {
			return out, err
		}
		if score.Valid {
			v := int(score.Int64)
			if v < minScore {
				continue
			}
			f.Relevance = &v
		} else if minScore > zero {
			continue
		}
		ok, seen := readable[f.FileID]
		if !seen {
			if cf, err := s.getFile(ctx, tok, f.FileID); err == nil {
				readable[f.FileID] = true
				names[f.FileID] = cf.Name
				attorneyOnly[f.FileID] = cf.AttorneyOnly
				exhibits[f.FileID] = s.exhibitNumber(ctx, tok, f.FileID)
				ok = true
			} else {
				readable[f.FileID] = false
				ok = false
				s.noteNotLoaded(&out, f.FileID, err)
			}
		}
		if !ok {
			continue
		}
		f.FileName = names[f.FileID]
		f.Exhibit = exhibits[f.FileID]
		f.Privileged = attorneyOnly[f.FileID] || privileged[f.FileID]
		out.Facts = append(out.Facts, f)
	}
	if err := frows.Err(); err != nil {
		return out, err
	}
	frows.Close()
	return out, s.loadPages(ctx, &out)
}

// noteNotLoaded counts a document whose read failed. The core answers 403 or 404 for a
// file the viewer can't read; anything else is a failure that the wiki must not hide.
func (s *Server) noteNotLoaded(out *wikiData, fileID string, err error) {
	if isStatus(err, http.StatusForbidden) || isStatus(err, http.StatusNotFound) {
		return
	}
	out.NotLoaded++
	s.c.Log.Printf("matter-wiki: document %s could not be loaded: %v", fileID, err)
}

// loadPages files the listed facts under their wiki pages. A page with none of the
// listed facts (all hidden from the viewer, filtered out or rebuilt away) is left out.
func (s *Server) loadPages(ctx context.Context, out *wikiData) error {
	listed := map[string]bool{}
	for _, f := range out.Facts {
		listed[f.ID] = true
	}
	out.Pages = []wikiPage{}
	rows, err := s.c.DB.QueryContext(ctx, `SELECT p.slug, p.title, pf.fact_id FROM pages p JOIN page_facts pf ON pf.page_id = p.id
WHERE p.matter_id = $1 ORDER BY p.title, p.slug, pf.position`, out.MatterID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var slug, title, factID string
		if err := rows.Scan(&slug, &title, &factID); err != nil {
			return err
		}
		if !listed[factID] {
			continue
		}
		if n := len(out.Pages); n == zero || out.Pages[n-one].Slug != slug {
			out.Pages = append(out.Pages, wikiPage{Slug: slug, Title: title})
		}
		last := &out.Pages[len(out.Pages)-one]
		last.FactIDs = append(last.FactIDs, factID)
	}
	return rows.Err()
}

type sqlNullInt struct {
	Int64 int64
	Valid bool
}

func (n *sqlNullInt) Scan(v any) error {
	if v == nil {
		n.Valid = false
		return nil
	}
	switch t := v.(type) {
	case int64:
		n.Int64, n.Valid = t, true
	case int32:
		n.Int64, n.Valid = int64(t), true
	case int:
		n.Int64, n.Valid = int64(t), true
	default:
		n.Valid = false
	}
	return nil
}

func (s *Server) wikiAPI(w http.ResponseWriter, r *http.Request, v viewer) {
	matterID := r.PathValue("matter_id")
	if !s.requireMatter(w, r, v, matterID) {
		return
	}
	minScore, _ := strconv.Atoi(r.URL.Query().Get("min_score"))
	data, err := s.loadWiki(r.Context(), v.Token, matterID, r.URL.Query().Get("declarant"), r.URL.Query().Get("file_id"), minScore)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"code": "internal", "message": "could not load wiki"})
		return
	}
	writeJSON(w, http.StatusOK, data)
}

func (s *Server) rebuildAllAPI(w http.ResponseWriter, r *http.Request, v viewer) {
	matterID := r.PathValue("matter_id")
	if !s.requireMatter(w, r, v, matterID) {
		return
	}
	files, err := s.listMatterFiles(r.Context(), v.Token, matterID)
	if err != nil {
		s.refuse(w, r, v, matterID, http.StatusBadGateway, "unavailable", "Could not list the matter's documents.")
		return
	}
	for _, f := range files {
		if err := s.queueFile(r.Context(), v.Token, f.ID, matterID); err != nil {
			if errors.Is(err, errOwnExport) {
				continue
			}
			if errors.Is(err, errMatterMismatch) || errors.Is(err, errNoMatter) || isStatus(err, http.StatusNotFound) {
				_ = s.recordSkippedRun(r.Context(), matterID, f.ID, "rebuild_all", err)
				continue
			}
			ref := s.logRef("queue document", err)
			s.refuse(w, r, v, matterID, http.StatusBadGateway, "unavailable", refMessage("A document could not be queued for the build.", ref))
			return
		}
	}
	if err := s.buildQueued(r.Context(), v.Token, matterID, "", "rebuild_all"); err != nil {
		ref := s.logRef("rebuild all", err)
		s.refuse(w, r, v, matterID, http.StatusInternalServerError, "internal", refMessage("A document did not build.", ref))
		return
	}
	s.answer(w, r, v, matterID, http.StatusOK, "rebuilt", map[string]any{"ok": true})
}

// recordSkippedRun logs a rebuild-all file that answered not_found so the run
// history shows the skip and the rest of the matter can still build.
func (s *Server) recordSkippedRun(ctx context.Context, matterID, fileID, trigger string, skipErr error) error {
	ref := s.logRef("skipped build", skipErr)
	msg := truncateErr(noteRefs("the file could not be queued for the build", ref))
	_, err := s.c.DB.ExecContext(ctx, `INSERT INTO runs (id, matter_id, file_id, trigger, state, started_at, finished_at, error)
VALUES ($1,$2,$3,$4,'failed',$5,$5,$6)`, s.id(), matterID, fileID, trigger, s.now(), msg)
	return err
}

func (s *Server) rebuildOneAPI(w http.ResponseWriter, r *http.Request, v viewer) {
	matterID := r.PathValue("matter_id")
	fileID := r.PathValue("file_id")
	if !s.requireMatter(w, r, v, matterID) {
		return
	}
	var before string
	_ = s.c.DB.QueryRowContext(r.Context(), `SELECT state FROM documents_built WHERE file_id = $1`, fileID).Scan(&before)
	if err := s.queueFile(r.Context(), v.Token, fileID, matterID); err != nil {
		if errors.Is(err, errOwnExport) {
			s.refuse(w, r, v, matterID, http.StatusUnprocessableEntity, "validation_failed", "that file is a wiki export; the wiki is never built from its own export")
			return
		}
		if errors.Is(err, errMatterMismatch) || errors.Is(err, errNoMatter) || isStatus(err, http.StatusNotFound) {
			s.refuse(w, r, v, matterID, http.StatusNotFound, "not_found", "file not found for this matter")
			return
		}
		ref := s.logRef("queue document", err)
		s.refuse(w, r, v, matterID, http.StatusBadGateway, "unavailable", refMessage("The document could not be queued for the build.", ref))
		return
	}
	var afterQueue string
	_ = s.c.DB.QueryRowContext(r.Context(), `SELECT state FROM documents_built WHERE file_id = $1`, fileID).Scan(&afterQueue)
	if before == "building" && afterQueue == "building" {
		// Another build owns this file; do not overlap facts with its overlays.
		s.answer(w, r, v, matterID, http.StatusOK, "building", map[string]any{"ok": true, "status": "already building"})
		return
	}
	if err := s.buildQueued(r.Context(), v.Token, matterID, fileID, "rebuild_one"); err != nil {
		ref := s.logRef("rebuild document", err)
		s.refuse(w, r, v, matterID, http.StatusInternalServerError, "internal", refMessage("The document did not build.", ref))
		return
	}
	s.answer(w, r, v, matterID, http.StatusOK, "rebuilt", map[string]any{"ok": true})
}

func (s *Server) exportAPI(w http.ResponseWriter, r *http.Request, v viewer) {
	matterID := r.PathValue("matter_id")
	if !s.requireMatter(w, r, v, matterID) {
		return
	}
	// Attorneys, staff and admins export. The file is attorney-only in the core, which
	// keeps it from accountants and from modules reading as themselves. It doesn't decide
	// what a client sees: the file's shared_with_client does, and the export leaves it off.
	if !firmMember(v.Roles) {
		s.refuse(w, r, v, matterID, http.StatusForbidden, "not_allowed", "export is for the firm's attorneys, staff and admins")
		return
	}
	data, err := s.loadWiki(r.Context(), v.Token, matterID, "", "", zero)
	if errors.Is(err, errPrivilegeLog) {
		s.c.Log.Printf("matter-wiki: export refused: %v", err)
		s.refuse(w, r, v, matterID, http.StatusBadGateway, "unavailable", "The privilege log could not be read, so nothing was exported. Try again.")
		return
	}
	if err != nil {
		s.refuse(w, r, v, matterID, http.StatusInternalServerError, "internal", "could not load wiki")
		return
	}
	if data.NotLoaded > zero {
		s.refuse(w, r, v, matterID, http.StatusBadGateway, "unavailable", "Some documents could not be loaded, so nothing was exported. Try again.")
		return
	}
	suffix := s.moduleSetting(r.Context(), "export_filename_suffix")
	if suffix == "" {
		suffix = settingDefaults["export_filename_suffix"]
	}
	flagged := "Privileged facts are flagged."
	if !data.privilegeLogRead {
		flagged = "Discovery's privilege log was not available. Only facts from firm-only files are flagged."
	}
	var b strings.Builder
	b.WriteString("# Matter wiki export\n\n")
	b.WriteString("**Work product.** Firm only. " + flagged + "\n\n")
	for _, f := range data.Facts {
		if f.Privileged {
			b.WriteString("[privileged] ")
		}
		b.WriteString(fmt.Sprintf("- (%s) %s [source: %s]\n", f.Declarant, f.Text, citation(f)))
	}
	name := "matter" + suffix + ".md"
	fileID, err := s.publishMarkdown(r.Context(), v.Token, matterID, name, []byte(b.String()))
	if err != nil {
		ref := s.logRef("export save", err)
		s.refuse(w, r, v, matterID, http.StatusBadGateway, "unavailable", refMessage("The export could not be saved.", ref))
		return
	}
	if _, err := s.c.DB.ExecContext(r.Context(), `INSERT INTO exports (file_id, matter_id, created_by, created_at) VALUES ($1,$2,$3,$4)`,
		fileID, matterID, v.UserID, s.now()); err != nil {
		s.refuse(w, r, v, matterID, http.StatusInternalServerError, "internal", "The export was saved but could not be recorded as the wiki's own.")
		return
	}
	s.answer(w, r, v, matterID, http.StatusCreated, "exported", map[string]any{"file_id": fileID, "name": name, "work_product": true, "attorney_only": true})
}

func (s *Server) runsAPI(w http.ResponseWriter, r *http.Request, v viewer) {
	matterID := r.PathValue("matter_id")
	if !s.requireMatter(w, r, v, matterID) {
		return
	}
	rows, err := s.c.DB.QueryContext(r.Context(), `SELECT id, file_id, trigger, state, started_at, finished_at, error FROM runs WHERE matter_id = $1 ORDER BY started_at DESC LIMIT $2`,
		matterID, runsListLimit)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"code": "internal", "message": "could not list runs"})
		return
	}
	defer rows.Close()
	type runRow struct {
		id, fileID, trigger, state, errMsg string
		started, finished                  any
	}
	var all []runRow
	for rows.Next() {
		var x runRow
		if err := rows.Scan(&x.id, &x.fileID, &x.trigger, &x.state, &x.started, &x.finished, &x.errMsg); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"code": "internal", "message": "could not list runs"})
			return
		}
		all = append(all, x)
	}
	if err := rows.Err(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"code": "internal", "message": "could not list runs"})
		return
	}
	rows.Close()
	// A run names its document; leave out the runs of documents this viewer can't read
	// (an attorney-only file for a client), as the core decides.
	readable := map[string]bool{}
	items := []map[string]any{}
	for _, x := range all {
		ok, seen := readable[x.fileID]
		if !seen {
			_, err := s.getFile(r.Context(), v.Token, x.fileID)
			ok = err == nil
			readable[x.fileID] = ok
		}
		if !ok {
			continue
		}
		id, fileID, trigger, state, errMsg, started, finished := x.id, x.fileID, x.trigger, x.state, x.errMsg, x.started, x.finished
		items = append(items, map[string]any{"id": id, "file_id": fileID, "trigger": trigger, "state": state, "started_at": started, "finished_at": finished, "error": errMsg})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// filesAPI is the Rebuild document screen's list as JSON: the matter's documents as the
// core lists them for the viewer, each with its build state ("" when it has never built).
func (s *Server) filesAPI(w http.ResponseWriter, r *http.Request, v viewer) {
	matterID := r.PathValue("matter_id")
	if !s.requireMatter(w, r, v, matterID) {
		return
	}
	files, err := s.listMatterFiles(r.Context(), v.Token, matterID)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"code": "unavailable", "message": "could not list the matter's documents"})
		return
	}
	states := map[string]string{}
	rows, err := s.c.DB.QueryContext(r.Context(), `SELECT file_id, state FROM documents_built WHERE matter_id = $1`, matterID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"code": "internal", "message": "could not read build states"})
		return
	}
	defer rows.Close()
	for rows.Next() {
		var id, state string
		if err := rows.Scan(&id, &state); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"code": "internal", "message": "could not read build states"})
			return
		}
		states[id] = state
	}
	if err := rows.Err(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"code": "internal", "message": "could not read build states"})
		return
	}
	items := []map[string]any{}
	for _, f := range files {
		items = append(items, map[string]any{"file_id": f.ID, "name": f.Name, "attorney_only": f.AttorneyOnly, "state": states[f.ID]})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}
