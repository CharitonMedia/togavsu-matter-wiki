package matterwiki

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// coreError is a non-success answer from the core.
type coreError struct {
	Status int
	Code   string
	Detail string
	Path   string
}

func (e *coreError) Error() string {
	return fmt.Sprintf("core %s: %d %s %s", e.Path, e.Status, e.Code, e.Detail)
}

func isStatus(err error, status int) bool {
	var ce *coreError
	return errors.As(err, &ce) && ce.Status == status
}

func isCode(err error, code string) bool {
	var ce *coreError
	return errors.As(err, &ce) && ce.Code == code
}

func readProblem(resp *http.Response, path string) error {
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, int64(maxCoreProblemBytes)))
	var p struct {
		Code   string `json:"code"`
		Detail string `json:"detail"`
	}
	_ = json.Unmarshal(raw, &p)
	return &coreError{Status: resp.StatusCode, Code: p.Code, Detail: p.Detail, Path: path}
}

func success(code int) bool { return code >= http.StatusOK && code < http.StatusMultipleChoices }

func (s *Server) request(ctx context.Context, method, path, tok string, hdr map[string]string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(s.c.Core, "/")+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+s.c.Token)
	if tok != "" {
		req.Header.Set(ContextHeader, tok)
	}
	if method != http.MethodGet {
		req.Header.Set("Idempotency-Key", s.id())
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := s.c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	if !success(resp.StatusCode) {
		defer resp.Body.Close()
		return nil, readProblem(resp, path)
	}
	return resp, nil
}

func (s *Server) call(ctx context.Context, method, path, tok string, body, out any) error {
	var rd io.Reader
	hdr := map[string]string{}
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(raw)
		hdr["Content-Type"] = "application/json"
	}
	resp, err := s.request(ctx, method, path, tok, hdr, rd)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if out == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func (s *Server) download(ctx context.Context, path, tok string) ([]byte, error) {
	resp, err := s.request(ctx, http.MethodGet, path, tok, nil, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return io.ReadAll(resp.Body)
}

type coreFile struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	MatterID         string `json:"matter_id"`
	AttorneyOnly     bool   `json:"attorney_only"`
	CurrentVersionID string `json:"current_version_id"`
	TrashedAt        any    `json:"trashed_at"`
}

func (s *Server) getFile(ctx context.Context, tok, fileID string) (coreFile, error) {
	var f coreFile
	err := s.call(ctx, http.MethodGet, "/api/v1/files/"+url.PathEscape(fileID), tok, nil, &f)
	return f, err
}

func (s *Server) getMatter(ctx context.Context, tok, matterID string) error {
	return s.call(ctx, http.MethodGet, "/api/v1/matters/"+url.PathEscape(matterID), tok, nil, &map[string]any{})
}

type rendition struct {
	ID            string `json:"id"`
	FileVersionID string `json:"file_version_id"`
	Kind          string `json:"kind"`
	SHA256        string `json:"sha256"`
	Name          string `json:"name"`
}

func (s *Server) listRenditions(ctx context.Context, tok, fileID string) ([]rendition, error) {
	var out struct {
		Data []rendition `json:"data"`
	}
	err := s.call(ctx, http.MethodGet, "/api/v1/files/"+url.PathEscape(fileID)+"/renditions", tok, nil, &out)
	return out.Data, err
}

func (s *Server) downloadRendition(ctx context.Context, tok, fileID, renditionID string) ([]byte, error) {
	return s.download(ctx, "/api/v1/files/"+url.PathEscape(fileID)+"/renditions/"+url.PathEscape(renditionID), tok)
}

func (s *Server) listMatterFiles(ctx context.Context, tok, matterID string) ([]coreFile, error) {
	var all []coreFile
	cursor := ""
	for {
		q := url.Values{"matter_id": {matterID}, "limit": {strconv.Itoa(filesPageSize)}}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		var out struct {
			Data []coreFile `json:"data"`
			Page struct {
				NextCursor *string `json:"next_cursor"`
			} `json:"page"`
		}
		if err := s.call(ctx, http.MethodGet, "/api/v1/files?"+q.Encode(), tok, nil, &out); err != nil {
			return nil, err
		}
		all = append(all, out.Data...)
		if out.Page.NextCursor == nil || *out.Page.NextCursor == "" {
			break
		}
		cursor = *out.Page.NextCursor
	}
	return all, nil
}

type aiCallOut struct {
	ID     string         `json:"id"`
	Task   string         `json:"task"`
	Output map[string]any `json:"output"`
}

func (s *Server) createAICall(ctx context.Context, tok, task, matterID, prompt, system string) (string, error) {
	body := map[string]any{
		"task":      task,
		"matter_id": matterID,
		"input":     map[string]any{"prompt": prompt, "system": system},
	}
	var out aiCallOut
	if err := s.call(ctx, http.MethodPost, "/api/v1/ai/calls", tok, body, &out); err != nil {
		return "", err
	}
	text, _ := out.Output["text"].(string)
	return text, nil
}

func (s *Server) createEvent(ctx context.Context, tok, action, matterID, summary string) error {
	return s.call(ctx, http.MethodPost, "/api/v1/events", tok, map[string]any{
		"action": action, "record_type": "matter", "record_id": matterID,
		"matter_id": matterID, "summary": summary,
	}, nil)
}

// settingDefaults are the manifest's defaults, used when the settings can't be read.
var settingDefaults = map[string]string{
	"relevance_min_score":    "0",
	"export_filename_suffix": "-wiki-work-product",
}

// moduleSetting reads one of the firm's settings for this module, as the module itself.
// The core fills in manifest defaults. When the read fails it is logged and the default
// is used.
func (s *Server) moduleSetting(ctx context.Context, key string) string {
	var rows []struct {
		Key   string `json:"key"`
		Value string `json:"value"`
	}
	if err := s.call(ctx, http.MethodGet, "/api/v1/modules/"+ID+"/settings", "", nil, &rows); err != nil {
		s.c.Log.Printf("matter-wiki: setting %s: using the default: %v", key, err)
		return settingDefaults[key]
	}
	for _, r := range rows {
		if r.Key == key {
			return r.Value
		}
	}
	return settingDefaults[key]
}

type viewRow map[string]any

func (s *Server) readView(ctx context.Context, tok, module, view, recordID string) ([]viewRow, error) {
	q := url.Values{"record_id": {recordID}}
	var out struct {
		Data []viewRow `json:"data"`
	}
	err := s.call(ctx, http.MethodGet, "/api/v1/modules/"+url.PathEscape(module)+"/views/"+url.PathEscape(view)+"?"+q.Encode(), tok, nil, &out)
	if err != nil {
		if isStatus(err, http.StatusForbidden) || isCode(err, "scope_denied") || isStatus(err, http.StatusNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return out.Data, nil
}

// errPrivilegeLog means discovery's privilege log is there but could not be read, so
// nobody can say which facts are privileged.
var errPrivilegeLog = errors.New("the privilege log could not be read")

// privilegedFiles reads discovery's privilege log for the matter as the viewer and returns
// the files it names. available is false when discovery isn't installed, is turned off, or
// its view permission wasn't approved. Any other failure is errPrivilegeLog. An entry
// about a question names no file.
func (s *Server) privilegedFiles(ctx context.Context, tok, matterID string) (files map[string]bool, available bool, err error) {
	var out struct {
		Data []struct {
			FileID string `json:"file_id"`
		} `json:"data"`
	}
	q := url.Values{"record_id": {matterID}}
	err = s.call(ctx, http.MethodGet, "/api/v1/modules/discovery/views/privilege_log?"+q.Encode(), tok, nil, &out)
	if isStatus(err, http.StatusForbidden) || isStatus(err, http.StatusNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("%w: %w", errPrivilegeLog, err)
	}
	files = map[string]bool{}
	for _, r := range out.Data {
		if r.FileID != "" {
			files[r.FileID] = true
		}
	}
	return files, true, nil
}

// publishMarkdown uploads bytes and publishes an attorney-only file on the matter.
func (s *Server) publishMarkdown(ctx context.Context, tok, matterID, name string, body []byte) (string, error) {
	var up struct {
		ID             string  `json:"id"`
		ChunkSizeBytes float64 `json:"chunk_size_bytes"`
	}
	if err := s.call(ctx, http.MethodPost, "/api/v1/file-uploads", tok, map[string]any{
		"file_name": name, "matter_id": matterID, "size_bytes": len(body), "media_type": "text/markdown",
	}, &up); err != nil {
		return "", err
	}
	chunk := int(up.ChunkSizeBytes)
	if chunk < one {
		chunk = defaultUploadChunkBytes
	}
	for off := zero; off < len(body); off += chunk {
		end := off + chunk
		if end > len(body) {
			end = len(body)
		}
		hdr := map[string]string{
			"Content-Type":  "application/octet-stream",
			"Content-Range": fmt.Sprintf("bytes %d-%d/%d", off, end-one, len(body)),
		}
		resp, err := s.request(ctx, http.MethodPut, "/api/v1/file-uploads/"+url.PathEscape(up.ID), tok, hdr, bytes.NewReader(body[off:end]))
		if err != nil {
			return "", err
		}
		resp.Body.Close()
	}
	if err := s.call(ctx, http.MethodPost, "/api/v1/file-uploads/"+url.PathEscape(up.ID)+"/complete", tok, map[string]any{}, nil); err != nil {
		return "", err
	}
	var file coreFile
	if err := s.call(ctx, http.MethodPost, "/api/v1/files", tok, map[string]any{
		"upload_id": up.ID, "attorney_only": true,
	}, &file); err != nil {
		return "", err
	}
	return file.ID, nil
}
