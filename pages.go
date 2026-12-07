package matterwiki

import (
	"context"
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
		if raw, err := s.moduleSetting(r.Context(), v.Token, "relevance_min_score"); err == nil {
			minScore, _ = strconv.Atoi(raw)
		}
	}
	data, err := s.loadWiki(r.Context(), v.Token, matterID, decl, fileFilter, minScore)
	if err != nil {
		s.render(w, "Wiki", template.HTML(`<p class="err">Could not load the wiki.</p>`))
		return
	}
	csrf := `<input type="hidden" name="csrf" value="` + html.EscapeString(r.Header.Get(modulekit.FrameSessionCSRFHeader)) + `">`
	var b strings.Builder
	b.WriteString(`<h1>Wiki</h1>`)
	b.WriteString(`<p class="muted">Every fact shows its source and declarant. Filter by declarant, document or relevance.</p>`)
	b.WriteString(`<div class="actions">`)
	b.WriteString(`<form method="post" action="` + Prefix + `/api/matters/` + url.PathEscape(matterID) + `/rebuild">`)
	b.WriteString(csrf)
	b.WriteString(`<input type="hidden" name="context" value="` + html.EscapeString(v.Token) + `">`)
	b.WriteString(`<button type="submit">Rebuild from documents</button></form>`)
	b.WriteString(`<form method="post" action="` + Prefix + `/api/matters/` + url.PathEscape(matterID) + `/export">`)
	b.WriteString(csrf)
	b.WriteString(`<input type="hidden" name="context" value="` + html.EscapeString(v.Token) + `">`)
	b.WriteString(`<button type="submit">Export</button></form>`)
	b.WriteString(`</div>`)
	b.WriteString(`<form class="filters" method="get"><input type="hidden" name="matter_id" value="` + html.EscapeString(matterID) + `">`)
	b.WriteString(`<label>Declarant <input name="declarant" value="` + html.EscapeString(decl) + `"></label>`)
	b.WriteString(`<label>Document <input name="file_id" value="` + html.EscapeString(fileFilter) + `"></label>`)
	b.WriteString(`<label>Min relevance <input name="min_score" value="` + strconv.Itoa(minScore) + `"></label>`)
	b.WriteString(`<button type="submit">Filter</button></form>`)

	b.WriteString(`<h2>Build status</h2><ul class="status-list">`)
	for _, d := range data.Documents {
		b.WriteString(`<li><strong>` + html.EscapeString(d.Name) + `</strong> — ` + html.EscapeString(d.State))
		b.WriteString(` <form style="display:inline" method="post" action="` + Prefix + `/api/matters/` + url.PathEscape(matterID) + `/files/` + url.PathEscape(d.FileID) + `/rebuild">`)
		b.WriteString(csrf)
		b.WriteString(`<input type="hidden" name="context" value="` + html.EscapeString(v.Token) + `">`)
		b.WriteString(`<button type="submit">Rebuild</button></form>`)
		b.WriteString(`</li>`)
	}
	b.WriteString(`</ul>`)

	b.WriteString(`<h2>Facts</h2>`)
	for _, f := range data.Facts {
		cls := "fact"
		if f.Privileged {
			cls += " privileged"
		}
		cite := fmt.Sprintf("%s, p. %d", f.FileName, f.Page)
		if f.Exhibit != "" {
			cite = fmt.Sprintf("Ex. %s, p. %d", f.Exhibit, f.Page)
		}
		b.WriteString(`<div class="` + cls + `"><div class="text">` + html.EscapeString(f.Text) + `</div>`)
		b.WriteString(`<div class="meta">` + html.EscapeString(f.Declarant) + ` · ` + html.EscapeString(cite))
		if f.Relevance != nil {
			b.WriteString(fmt.Sprintf(` · relevance %d`, *f.Relevance))
		}
		b.WriteString(`</div></div>`)
	}
	s.render(w, "Wiki", template.HTML(b.String()))
}

func (s *Server) rebuildAllPage(w http.ResponseWriter, r *http.Request, v viewer) {
	matterID := s.matterID(r, v)
	s.render(w, "Rebuild", template.HTML(`<h1>Rebuild from documents</h1><p class="muted">Use the Rebuild button on the Wiki tab, or POST `+Prefix+`/api/matters/`+html.EscapeString(matterID)+`/rebuild.</p>`))
}

func (s *Server) rebuildOnePage(w http.ResponseWriter, r *http.Request, v viewer) {
	s.render(w, "Rebuild document", template.HTML(`<h1>Rebuild document</h1><p class="muted">Pick Rebuild beside a document on the Wiki tab.</p>`))
}

func (s *Server) exportPage(w http.ResponseWriter, r *http.Request, v viewer) {
	s.render(w, "Export wiki", template.HTML(`<h1>Export wiki</h1><p class="muted">Attorney-only work product. Use Export on the Wiki tab.</p>`))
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
	FileID string `json:"file_id"`
	Name   string `json:"name"`
	State  string `json:"state"`
	Error  string `json:"error,omitempty"`
}

type wikiData struct {
	MatterID  string     `json:"matter_id"`
	Documents []wikiDoc  `json:"documents"`
	Facts     []wikiFact `json:"facts"`
}

func (s *Server) loadWiki(ctx context.Context, tok, matterID, declarant, fileID string, minScore int) (wikiData, error) {
	out := wikiData{MatterID: matterID}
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
			out.Documents = append(out.Documents, d)
		}
		// Drop documents whose file the viewer cannot read (core decides).
	}
	if err := rows.Err(); err != nil {
		return out, err
	}

	q := `SELECT f.id, f.file_id, f.page, f.declarant, f.text, f.kind, f.privileged, o.score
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
	names := map[string]string{}
	exhibits := map[string]string{}
	readable := map[string]bool{}
	for frows.Next() {
		var f wikiFact
		var score sqlNullInt
		if err := frows.Scan(&f.ID, &f.FileID, &f.Page, &f.Declarant, &f.Text, &f.Kind, &f.Privileged, &score); err != nil {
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
				exhibits[f.FileID] = s.exhibitNumber(ctx, tok, f.FileID)
				ok = true
			} else {
				readable[f.FileID] = false
				ok = false
			}
		}
		if !ok {
			continue
		}
		f.FileName = names[f.FileID]
		f.Exhibit = exhibits[f.FileID]
		out.Facts = append(out.Facts, f)
	}
	return out, frows.Err()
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
		writeJSON(w, http.StatusBadGateway, map[string]string{"code": "unavailable", "message": "could not list files"})
		return
	}
	for _, f := range files {
		if err := s.queueFile(r.Context(), v.Token, f.ID, matterID); err != nil {
			if errors.Is(err, errMatterMismatch) || errors.Is(err, errNoMatter) || isStatus(err, http.StatusNotFound) {
				_ = s.recordSkippedRun(r.Context(), matterID, f.ID, "rebuild_all", err)
				continue
			}
			writeJSON(w, http.StatusBadGateway, map[string]string{"code": "unavailable", "message": err.Error()})
			return
		}
	}
	if err := s.buildQueued(r.Context(), v.Token, matterID, "", "rebuild_all"); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"code": "internal", "message": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// recordSkippedRun logs a rebuild-all file that answered not_found so the run
// history shows the skip and the rest of the matter can still build.
func (s *Server) recordSkippedRun(ctx context.Context, matterID, fileID, trigger string, skipErr error) error {
	msg := truncateErr(skipErr)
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
		if errors.Is(err, errMatterMismatch) || errors.Is(err, errNoMatter) || isStatus(err, http.StatusNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"code": "not_found", "message": "file not found for this matter"})
			return
		}
		writeJSON(w, http.StatusBadGateway, map[string]string{"code": "unavailable", "message": err.Error()})
		return
	}
	var afterQueue string
	_ = s.c.DB.QueryRowContext(r.Context(), `SELECT state FROM documents_built WHERE file_id = $1`, fileID).Scan(&afterQueue)
	if before == "building" && afterQueue == "building" {
		// Another build owns this file; do not overlap facts with its overlays.
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "status": "already building"})
		return
	}
	if err := s.buildQueued(r.Context(), v.Token, matterID, fileID, "rebuild_one"); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"code": "internal", "message": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) exportAPI(w http.ResponseWriter, r *http.Request, v viewer) {
	matterID := r.PathValue("matter_id")
	if !s.requireMatter(w, r, v, matterID) {
		return
	}
	// Attorney-only export (SPEC §14.3); admins are not included.
	if !hasRole(v.Roles, "attorney") {
		writeJSON(w, http.StatusForbidden, map[string]string{"code": "not_allowed", "message": "export is attorney-only"})
		return
	}
	data, err := s.loadWiki(r.Context(), v.Token, matterID, "", "", zero)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"code": "internal", "message": "could not load wiki"})
		return
	}
	suffix, _ := s.moduleSetting(r.Context(), v.Token, "export_filename_suffix")
	if suffix == "" {
		suffix = "-wiki-work-product"
	}
	var b strings.Builder
	b.WriteString("# Matter wiki export\n\n")
	b.WriteString("**Work product.** Attorney-only. Privileged facts are flagged.\n\n")
	for _, f := range data.Facts {
		if f.Privileged {
			b.WriteString("[privileged] ")
		}
		cite := fmt.Sprintf("%s, p. %d", f.FileName, f.Page)
		if f.Exhibit != "" {
			cite = fmt.Sprintf("Ex. %s, p. %d", f.Exhibit, f.Page)
		}
		b.WriteString(fmt.Sprintf("- (%s) %s — %s\n", f.Declarant, f.Text, cite))
	}
	name := "matter" + suffix + ".md"
	fileID, err := s.publishMarkdown(r.Context(), v.Token, matterID, name, []byte(b.String()))
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"code": "unavailable", "message": err.Error()})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"file_id": fileID, "name": name, "work_product": true, "attorney_only": true})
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
	var items []map[string]any
	for rows.Next() {
		var id, fileID, trigger, state, errMsg string
		var started, finished any
		if err := rows.Scan(&id, &fileID, &trigger, &state, &started, &finished, &errMsg); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"code": "internal", "message": "could not list runs"})
			return
		}
		items = append(items, map[string]any{"id": id, "file_id": fileID, "trigger": trigger, "state": state, "started_at": started, "finished_at": finished, "error": errMsg})
	}
	if err := rows.Err(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"code": "internal", "message": "could not list runs"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}
