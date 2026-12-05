package matterwiki

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

// Build pipeline: four narrow passes on one document. Layer 1 text is sliced from the
// Markdown rendition using the structure pass's page ranges so it stays byte-identical.

type structureOut struct {
	Pages []struct {
		Page  int `json:"page"`
		Start int `json:"start"`
		End   int `json:"end"`
	} `json:"pages"`
	Sections []struct {
		Title string `json:"title"`
		Slug  string `json:"slug"`
		Page  int    `json:"page"`
	} `json:"sections"`
}

type assertionsOut struct {
	Assertions []struct {
		Page      int    `json:"page"`
		Declarant string `json:"declarant"`
		Text      string `json:"text"`
		Kind      string `json:"kind"`
	} `json:"assertions"`
}

type reportedOut struct {
	Pairs []struct {
		Page         int    `json:"page"`
		Declarant    string `json:"declarant"`
		ReportText   string `json:"report_text"`
		ReportedText string `json:"reported_text"`
		ReportedBy   string `json:"reported_declarant"`
	} `json:"pairs"`
}

type relevanceOut struct {
	Scores []struct {
		FactID string `json:"fact_id"`
		Score  int    `json:"score"`
		Note   string `json:"note"`
	} `json:"scores"`
}

// errMatterMismatch means the file belongs to a different matter than the caller named.
var errMatterMismatch = fmt.Errorf("matter mismatch")

// errNoMatter means the file is not on a matter (for example a library file).
var errNoMatter = fmt.Errorf("file has no matter")

// queueFile marks a file queued for build when it has a markdown rendition for the
// file's current version. matterID from the URL must match the file's own matter.
func (s *Server) queueFile(ctx context.Context, tok, fileID, matterID string) error {
	f, err := s.getFile(ctx, tok, fileID)
	if err != nil {
		if isStatus(err, http.StatusNotFound) {
			return err
		}
		return err
	}
	if matterID != "" && f.MatterID != "" && f.MatterID != matterID {
		return errMatterMismatch
	}
	if matterID == "" {
		matterID = f.MatterID
	}
	if matterID == "" || f.MatterID == "" {
		return errNoMatter
	}
	if f.TrashedAt != nil && fmt.Sprint(f.TrashedAt) != "" && fmt.Sprint(f.TrashedAt) != "<nil>" {
		return s.markTrashed(ctx, fileID)
	}
	rends, err := s.listRenditions(ctx, tok, fileID)
	if err != nil {
		return err
	}
	var md *rendition
	for i := range rends {
		if rends[i].Kind != "markdown" {
			continue
		}
		if f.CurrentVersionID != "" && rends[i].FileVersionID != f.CurrentVersionID {
			continue
		}
		md = &rends[i]
		break
	}
	if md == nil {
		// Fall back only when the file has no current version id from the core.
		for i := range rends {
			if rends[i].Kind == "markdown" {
				md = &rends[i]
				break
			}
		}
	}
	if md == nil {
		return nil
	}
	// Never demote an in-flight build back to queued: that lets a second claim overlap
	// fact replacement with the first build's relevance overlays (FK 23503). A rebuild
	// while building keeps state and sets durable requeue so buildOne rebuilds once done.
	// Prefer the per-file advisory lock (same lock buildOne holds). If the builder holds
	// it, try_lock fails and the atomic UPDATE still sets requeue without waiting.
	conn, err := s.c.DB.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	var locked bool
	if err := conn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock(hashtextextended($1::text, 0))`, fileID).Scan(&locked); err != nil {
		return err
	}
	if locked {
		defer func() {
			_, _ = conn.ExecContext(context.Background(), `SELECT pg_advisory_unlock(hashtextextended($1::text, 0))`, fileID)
		}()
	}
	// Set requeue in the same UPDATE that observes state so a finish between read and flag
	// cannot drop the new version. When we hold the lock, no builder is active — queue
	// even a stale 'building' row. When the builder holds the lock, keep building and
	// set requeue for buildOne's loop under that same lock.
	q := `INSERT INTO documents_built (file_id, matter_id, rendition_id, rendition_sha256, file_version_id, state, error, requeue, built_at, updated_at)
VALUES ($1,$2,$3,$4,$5,'queued','',false,NULL,$6)
ON CONFLICT (file_id) DO UPDATE SET matter_id = EXCLUDED.matter_id, rendition_id = EXCLUDED.rendition_id,
rendition_sha256 = EXCLUDED.rendition_sha256, file_version_id = EXCLUDED.file_version_id, `
	if locked {
		q += `requeue = false, state = 'queued', error = '', updated_at = EXCLUDED.updated_at`
		_, err = conn.ExecContext(ctx, q, fileID, matterID, md.ID, md.SHA256, md.FileVersionID, s.now())
	} else {
		q += `requeue = CASE WHEN documents_built.state = 'building' THEN true ELSE false END,
state = CASE WHEN documents_built.state = 'building' THEN documents_built.state ELSE 'queued' END,
error = CASE WHEN documents_built.state = 'building' THEN documents_built.error ELSE '' END,
updated_at = EXCLUDED.updated_at`
		_, err = s.c.DB.ExecContext(ctx, q, fileID, matterID, md.ID, md.SHA256, md.FileVersionID, s.now())
	}
	return err
}

func (s *Server) markTrashed(ctx context.Context, fileID string) error {
	tx, err := s.c.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := clearDocumentFacts(ctx, tx, fileID); err != nil {
		return err
	}
	// Only update an existing row. A never-built file has no documents_built row;
	// inserting one with an empty matter_id would violate the matter reference.
	if _, err := tx.ExecContext(ctx, `UPDATE documents_built SET state = 'failed', error = 'file trashed', updated_at = $2 WHERE file_id = $1`, fileID, s.now()); err != nil {
		return err
	}
	return tx.Commit()
}

// buildQueued runs every queued document for a matter (or one file when fileID is set).
// Each file is claimed atomically so concurrent builders cannot double-insert facts.
func (s *Server) buildQueued(ctx context.Context, tok, matterID, fileID, trigger string) error {
	q := `SELECT file_id FROM documents_built WHERE state = 'queued'`
	args := []any{}
	if fileID != "" {
		q += ` AND file_id = $1`
		args = append(args, fileID)
	} else if matterID != "" {
		q += ` AND matter_id = $1`
		args = append(args, matterID)
	}
	rows, err := s.c.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	var files []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return err
		}
		files = append(files, id)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	var first error
	for _, fid := range files {
		if err := s.buildOne(ctx, tok, fid, trigger); err != nil {
			s.c.Log.Printf("matter-wiki: build %s: %v", fid, err)
			if first == nil {
				first = err
			}
		}
	}
	return first
}

func truncateErr(err error) string {
	msg := err.Error()
	if len(msg) > errMsgLimit {
		return msg[:errMsgLimit]
	}
	return msg
}

func (s *Server) buildOne(ctx context.Context, tok, fileID, trigger string) error {
	for {
		var again bool
		err := s.buildOneAttempt(ctx, tok, fileID, trigger, &again)
		if again {
			continue
		}
		return err
	}
}

// takeRequeueLocked clears documents_built.requeue under the caller's advisory lock
// and moves the row back to queued when a newer version arrived mid-build.
func (s *Server) takeRequeueLocked(ctx context.Context, conn *sql.Conn, fileID string) bool {
	var ok bool
	err := conn.QueryRowContext(ctx, `UPDATE documents_built SET requeue = false, state = 'queued', error = '', updated_at = $2
WHERE file_id = $1 AND requeue
RETURNING true`, fileID, s.now()).Scan(&ok)
	return err == nil && ok
}

func (s *Server) buildOneAttempt(ctx context.Context, tok, fileID, trigger string, again *bool) error {
	// Hold a per-file advisory lock on a dedicated connection for the whole build
	// (claim through relevance overlays) so two rebuilds cannot overlap fact replace
	// with overlay inserts for deleted fact ids. Requeue is checked under this lock.
	conn, err := s.c.DB.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `SELECT pg_advisory_lock(hashtextextended($1::text, 0))`, fileID); err != nil {
		return err
	}
	defer func() {
		_, _ = conn.ExecContext(context.Background(), `SELECT pg_advisory_unlock(hashtextextended($1::text, 0))`, fileID)
	}()
	// Clear/check durable requeue before unlock (LIFO: runs before advisory unlock).
	defer func() {
		if again != nil && s.takeRequeueLocked(context.Background(), conn, fileID) {
			*again = true
		}
	}()

	// Claim atomically: only one builder moves queued -> building.
	var matterID, renditionID string
	err = conn.QueryRowContext(ctx, `UPDATE documents_built SET state = 'building', error = '', updated_at = $2
WHERE file_id = $1 AND state = 'queued'
RETURNING matter_id, rendition_id`, fileID, s.now()).Scan(&matterID, &renditionID)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	runID := s.id()
	_, err = conn.ExecContext(ctx, `INSERT INTO runs (id, matter_id, file_id, trigger, state, started_at, finished_at, error)
VALUES ($1,$2,$3,$4,'running',$5,NULL,'')`, runID, matterID, fileID, trigger, s.now())
	if err != nil {
		return err
	}
	doc, err := s.downloadRendition(ctx, tok, fileID, renditionID)
	if err != nil {
		return s.failRun(ctx, runID, fileID, err)
	}
	docText := string(doc)

	structRaw, err := s.createAICall(ctx, tok, TaskStructure, matterID,
		docText+"\n\n---\nReturn JSON with pages[{page,start,end}] covering the whole document without changing its bytes, and sections[{title,slug,page}].",
		"TASK: "+TaskStructure+"\nYou structure one legal document. The prompt starts with the document byte-identical.")
	if err != nil {
		return s.failRun(ctx, runID, fileID, err)
	}
	var st structureOut
	if err := json.Unmarshal([]byte(extractJSON(structRaw)), &st); err != nil {
		return s.failRun(ctx, runID, fileID, fmt.Errorf("structure JSON: %w", err))
	}
	if err := validateStructure(docText, st); err != nil {
		return s.failRun(ctx, runID, fileID, err)
	}

	assertRaw, err := s.createAICall(ctx, tok, TaskAssertions, matterID,
		docText+"\n\n---\nReturn JSON with assertions[{page,declarant,text,kind}] where kind is assertion.",
		"TASK: "+TaskAssertions+"\nExtract assertions with declarant and page. The prompt starts with the document byte-identical.")
	if err != nil {
		return s.failRun(ctx, runID, fileID, err)
	}
	var as assertionsOut
	if err := json.Unmarshal([]byte(extractJSON(assertRaw)), &as); err != nil {
		return s.failRun(ctx, runID, fileID, fmt.Errorf("assertions JSON: %w", err))
	}

	repRaw, err := s.createAICall(ctx, tok, TaskReportedSpeech, matterID,
		docText+"\n\n---\nReturn JSON with pairs[{page,declarant,report_text,reported_text,reported_declarant}].",
		"TASK: "+TaskReportedSpeech+"\nSplit reported speech into report and reported. The prompt starts with the document byte-identical.")
	if err != nil {
		return s.failRun(ctx, runID, fileID, err)
	}
	var rp reportedOut
	if err := json.Unmarshal([]byte(extractJSON(repRaw)), &rp); err != nil {
		return s.failRun(ctx, runID, fileID, fmt.Errorf("reported_speech JSON: %w", err))
	}

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return s.failRun(ctx, runID, fileID, err)
	}
	defer tx.Rollback()

	if err := clearDocumentFacts(ctx, tx, fileID); err != nil {
		return s.failRun(ctx, runID, fileID, err)
	}

	for _, p := range st.Pages {
		id := s.id()
		text := docText[p.Start:p.End]
		if _, err := tx.ExecContext(ctx, `INSERT INTO layer1_text (id, file_id, page, text) VALUES ($1,$2,$3,$4)`,
			id, fileID, p.Page, text); err != nil {
			return s.failRun(ctx, runID, fileID, err)
		}
	}
	for _, sec := range st.Sections {
		slug := sec.Slug
		if slug == "" {
			slug = slugify(sec.Title)
		}
		pageID := s.id()
		if _, err2 := tx.ExecContext(ctx, `INSERT INTO pages (id, matter_id, slug, title) VALUES ($1,$2,$3,$4)
ON CONFLICT (matter_id, slug) DO UPDATE SET title = EXCLUDED.title`, pageID, matterID, slug, sec.Title); err2 != nil {
			return s.failRun(ctx, runID, fileID, err2)
		}
	}

	type factRef struct {
		ID   string
		Text string
	}
	var stored []factRef
	privSet, _ := s.privilegeForFile(ctx, tok, fileID)

	for _, a := range as.Assertions {
		kind := a.Kind
		if kind == "" {
			kind = "assertion"
		}
		id := s.id()
		priv := privSet
		if _, err := tx.ExecContext(ctx, `INSERT INTO facts (id, file_id, matter_id, page, declarant, text, kind, privileged, created_at)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`, id, fileID, matterID, a.Page, a.Declarant, a.Text, kind, priv, s.now()); err != nil {
			return s.failRun(ctx, runID, fileID, err)
		}
		stored = append(stored, factRef{ID: id, Text: a.Text})
		_ = s.linkFactToSection(ctx, tx, matterID, a.Page, id, st)
	}

	for _, pair := range rp.Pairs {
		reportID := s.id()
		reportedID := s.id()
		priv := privSet
		reportedBy := pair.ReportedBy
		if reportedBy == "" {
			reportedBy = pair.Declarant
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO facts (id, file_id, matter_id, page, declarant, text, kind, privileged, created_at)
VALUES ($1,$2,$3,$4,$5,$6,'report',$7,$8)`, reportID, fileID, matterID, pair.Page, pair.Declarant, pair.ReportText, priv, s.now()); err != nil {
			return s.failRun(ctx, runID, fileID, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO facts (id, file_id, matter_id, page, declarant, text, kind, privileged, created_at)
VALUES ($1,$2,$3,$4,$5,$6,'reported',$7,$8)`, reportedID, fileID, matterID, pair.Page, reportedBy, pair.ReportedText, priv, s.now()); err != nil {
			return s.failRun(ctx, runID, fileID, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO derivations (id, from_fact_id, to_fact_id, kind) VALUES ($1,$2,$3,'reported_speech')`,
			s.id(), reportID, reportedID); err != nil {
			return s.failRun(ctx, runID, fileID, err)
		}
		stored = append(stored, factRef{ID: reportID, Text: pair.ReportText}, factRef{ID: reportedID, Text: pair.ReportedText})
	}

	if err := tx.Commit(); err != nil {
		return s.failRun(ctx, runID, fileID, err)
	}

	// Relevance overlay: send fact ids, match by id. Build and relevance are one outcome.
	// Still under the advisory lock so a concurrent rebuild cannot delete these facts yet.
	var factLines strings.Builder
	for _, f := range stored {
		factLines.WriteString(fmt.Sprintf("- id=%s text=%s\n", f.ID, f.Text))
	}
	relRaw, err := s.createAICall(ctx, tok, TaskRelevance, matterID,
		docText+"\n\n---\nFacts:\n"+factLines.String()+"\nReturn JSON with scores[{fact_id,score,note}] for relevance 0-100. Match fact_id exactly.",
		"TASK: "+TaskRelevance+"\nScore relevance of extracted facts by fact_id. The prompt starts with the document byte-identical.")
	if err != nil {
		_ = s.rollbackFacts(ctx, fileID)
		return s.failRun(ctx, runID, fileID, err)
	}
	var rel relevanceOut
	if err := json.Unmarshal([]byte(extractJSON(relRaw)), &rel); err != nil {
		_ = s.rollbackFacts(ctx, fileID)
		return s.failRun(ctx, runID, fileID, fmt.Errorf("relevance JSON: %w", err))
	}
	byID := map[string]factRef{}
	for _, f := range stored {
		byID[f.ID] = f
	}
	for _, sc := range rel.Scores {
		if _, ok := byID[sc.FactID]; !ok {
			continue
		}
		if _, err := conn.ExecContext(ctx, `INSERT INTO overlays (id, fact_id, kind, score, note) VALUES ($1,$2,'relevance',$3,$4)
ON CONFLICT (fact_id, kind) DO UPDATE SET score = EXCLUDED.score, note = EXCLUDED.note`,
			s.id(), sc.FactID, sc.Score, sc.Note); err != nil {
			_ = s.rollbackFacts(ctx, fileID)
			return s.failRun(ctx, runID, fileID, err)
		}
	}

	_, err = conn.ExecContext(ctx, `UPDATE documents_built SET state = 'built', error = '', built_at = $2, updated_at = $2 WHERE file_id = $1`, fileID, s.now())
	if err != nil {
		return err
	}
	_, err = conn.ExecContext(ctx, `UPDATE runs SET state = 'built', finished_at = $2 WHERE id = $1`, runID, s.now())
	if err != nil {
		return err
	}
	_ = s.createEvent(ctx, tok, "wiki.document_built", matterID, "Wiki built for a document")
	return nil
}

func (s *Server) rollbackFacts(ctx context.Context, fileID string) error {
	tx, err := s.c.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := clearDocumentFacts(ctx, tx, fileID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Server) failRun(ctx context.Context, runID, fileID string, buildErr error) error {
	msg := truncateErr(buildErr)
	_, _ = s.c.DB.ExecContext(ctx, `UPDATE runs SET state = 'failed', finished_at = $2, error = $3 WHERE id = $1`, runID, s.now(), msg)
	_, _ = s.c.DB.ExecContext(ctx, `UPDATE documents_built SET state = 'failed', error = $2, updated_at = $3 WHERE file_id = $1`, fileID, msg, s.now())
	return buildErr
}

func clearDocumentFacts(ctx context.Context, tx *sql.Tx, fileID string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM overlays WHERE fact_id IN (SELECT id FROM facts WHERE file_id = $1)`, fileID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM derivations WHERE from_fact_id IN (SELECT id FROM facts WHERE file_id = $1)
OR to_fact_id IN (SELECT id FROM facts WHERE file_id = $1)`, fileID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM page_facts WHERE fact_id IN (SELECT id FROM facts WHERE file_id = $1)`, fileID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM facts WHERE file_id = $1`, fileID); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM layer1_text WHERE file_id = $1`, fileID)
	return err
}

func validateStructure(doc string, st structureOut) error {
	if len(st.Pages) == zero {
		return fmt.Errorf("structure returned no pages")
	}
	var b strings.Builder
	last := zero
	for _, p := range st.Pages {
		if p.Page < one || p.Start < zero || p.End < p.Start || p.End > len(doc) {
			return fmt.Errorf("bad page range page=%d start=%d end=%d len=%d", p.Page, p.Start, p.End, len(doc))
		}
		if p.Start != last {
			return fmt.Errorf("page ranges must be contiguous from 0; gap at %d", p.Start)
		}
		b.WriteString(doc[p.Start:p.End])
		last = p.End
	}
	if b.String() != doc {
		return fmt.Errorf("layer1 ranges do not reproduce the document byte for byte")
	}
	return nil
}

func extractJSON(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.Index(s, "{"); i >= zero {
		if j := strings.LastIndex(s, "}"); j > i {
			return s[i : j+one]
		}
	}
	return s
}

func slugify(title string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(title) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else if r == ' ' || r == '-' || r == '_' {
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "page"
	}
	return out
}

func (s *Server) linkFactToSection(ctx context.Context, tx *sql.Tx, matterID string, page int, factID string, st structureOut) error {
	title := "Facts"
	slug := "facts"
	for _, sec := range st.Sections {
		if sec.Page == page {
			title = sec.Title
			slug = sec.Slug
			if slug == "" {
				slug = slugify(title)
			}
			break
		}
	}
	pageID := s.id()
	if _, err := tx.ExecContext(ctx, `INSERT INTO pages (id, matter_id, slug, title) VALUES ($1,$2,$3,$4)
ON CONFLICT (matter_id, slug) DO UPDATE SET title = EXCLUDED.title`, pageID, matterID, slug, title); err != nil {
		return err
	}
	var id string
	if err := tx.QueryRowContext(ctx, `SELECT id FROM pages WHERE matter_id = $1 AND slug = $2`, matterID, slug).Scan(&id); err != nil {
		return err
	}
	var pos int
	_ = tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(position), -1) + 1 FROM page_facts WHERE page_id = $1`, id).Scan(&pos)
	_, err := tx.ExecContext(ctx, `INSERT INTO page_facts (page_id, fact_id, position) VALUES ($1,$2,$3) ON CONFLICT DO NOTHING`, id, factID, pos)
	return err
}

func (s *Server) privilegeForFile(ctx context.Context, tok, fileID string) (bool, error) {
	f, err := s.getFile(ctx, tok, fileID)
	if err != nil {
		return false, err
	}
	if f.AttorneyOnly {
		return true, nil
	}
	rows, err := s.readView(ctx, tok, "discovery", "privilege_log", fileID)
	if err != nil || len(rows) == zero {
		return false, err
	}
	for _, r := range rows {
		if v, ok := r["privileged"].(bool); ok && v {
			return true, nil
		}
		if fmt.Sprint(r["privileged"]) == "true" || fmt.Sprint(r["privileged"]) == "1" {
			return true, nil
		}
	}
	return false, nil
}

func (s *Server) exhibitNumber(ctx context.Context, tok, fileID string) string {
	rows, err := s.readView(ctx, tok, "discovery", "exhibits", fileID)
	if err != nil || len(rows) == zero {
		return ""
	}
	for _, key := range []string{"exhibit_number", "number"} {
		if v, ok := rows[0][key]; ok && fmt.Sprint(v) != "" {
			return fmt.Sprint(v)
		}
	}
	return ""
}
