package matterwiki

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, int64(maxEventBytes)))
	if err != nil {
		http.Error(w, "unreadable", http.StatusBadRequest)
		return
	}
	if err := verifyWebhook(s.c.WebhookSecret, r.Header, body, s.now()); err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"code": "bad_signature", "message": "the event signature does not verify"})
		return
	}
	var ev EventPayload
	if err := json.Unmarshal(body, &ev); err != nil || ev.ID == "" {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"code": "validation_failed", "message": "the event is not readable"})
		return
	}
	handled, err := s.handleEvent(r.Context(), ev)
	if err != nil {
		s.c.Log.Printf("matter-wiki: event %s: %v", ev.ID, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"code": "internal", "message": "the event could not be recorded"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"handled": handled})
}

func (s *Server) handleEvent(ctx context.Context, ev EventPayload) (bool, error) {
	var exists int
	if err := s.c.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM received_events WHERE event_id = $1`, ev.ID).Scan(&exists); err != nil {
		return false, err
	}
	if exists > zero {
		return false, nil
	}

	tok := "" // service principal; CORE-30 rendition reads as service
	switch {
	case ev.Action == "doc_tender.category_updated" && ev.RecordType != "file":
		// The core sends this for a change to a Doc Tender category definition, not to a
		// file; it names no document to build. Record it so the core stops retrying.
		if err := s.recordEvent(ctx, ev); err != nil {
			return true, err
		}
	case ev.Action == "file.created", ev.Action == "file.version_created",
		ev.Action == "doc_tender.published", ev.Action == "doc_tender.category_updated":
		// doc_tender.published is the moment Doc Tender's Markdown copy of the file
		// exists; file.created and file.version_created usually arrive before it.
		if err := s.queueFile(ctx, tok, ev.RecordID, ev.MatterID); err != nil {
			// Walled matters and files with no matter are not_found / refused for the
			// service principal; acknowledge so the core does not retry forever.
			if isStatus(err, http.StatusNotFound) || errors.Is(err, errNoMatter) || errors.Is(err, errOwnExport) {
				if err := s.recordEvent(ctx, ev); err != nil {
					return true, err
				}
				return true, nil
			}
			return true, err
		}
		// Record only after the queue step succeeds so the core can retry on failure.
		if err := s.recordEvent(ctx, ev); err != nil {
			return true, err
		}
		s.queueBuild(tok, ev.MatterID, ev.RecordID, ev.Action)
	case ev.Action == "file.trashed":
		if err := s.markTrashed(ctx, ev.RecordID); err != nil {
			return true, err
		}
		if err := s.recordEvent(ctx, ev); err != nil {
			return true, err
		}
	default:
		if err := s.recordEvent(ctx, ev); err != nil {
			return true, err
		}
	}
	return true, nil
}

func (s *Server) recordEvent(ctx context.Context, ev EventPayload) error {
	_, err := s.c.DB.ExecContext(ctx, `INSERT INTO received_events (event_id, action, record_id, received_at) VALUES ($1,$2,$3,$4) ON CONFLICT (event_id) DO NOTHING`,
		ev.ID, ev.Action, ev.RecordID, s.now())
	return err
}
