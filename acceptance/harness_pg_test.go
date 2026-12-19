package acceptance

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"

	matterwiki "github.com/CharitonMedia/togavsu-matter-wiki"
	"github.com/CharitonMedia/togavsu/pkg/modulekit"
	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

type kit struct {
	*coretest.Core
	t       *testing.T
	logs    *syncBuffer
	signed  []byte
	priv    ed25519.PrivateKey
	ai      *aiFake
	aiCalls []aiRequest
	aiMu    sync.Mutex
	srv     *matterwiki.Server
	aiHold  <-chan struct{} // when set, each AI reply waits until the channel is closed
	// hideFileGet, when set, makes the module's core client answer 404 for GET /api/v1/files/{id}.
	hideFileGet string
	hideMu      sync.Mutex
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

type aiRequest struct {
	Path    string
	Prompt  string
	System  string
	RawBody string
}

type aiFake struct {
	srv   *httptest.Server
	kit   *kit
	depo  string
	extra map[string]string // optional overrides by task
}

func newKit(t *testing.T) *kit {
	t.Helper()
	c := coretest.New(t)
	k := &kit{Core: c, t: t, logs: &syncBuffer{}}
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("module log:\n%s", k.logs.String())
		}
	})
	k.ai = startAIFake(t, k)
	c.Serve(matterwiki.ID, func(m coretest.Module) http.Handler {
		k.srv = matterwiki.New(matterwiki.Config{
			Core: m.CoreURL, Token: m.Token, WebhookSecret: m.WebhookSecret, DB: m.DB,
			HTTP: k.moduleHTTP(),
			Log:  log.New(k.logs, "", 0),
		})
		handler := k.srv.Handler()
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet && r.URL.Path == "/api/openapi.json" {
				w.Header().Set(modulekit.FrameSessionCSRFHeader, r.Header.Get(modulekit.FrameSessionCSRFHeader))
			}
			handler.ServeHTTP(w, r)
		})
	})
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	k.priv = priv
	files, err := matterwiki.Files()
	if err != nil {
		t.Fatal(err)
	}
	k.signed, _, err = modulekit.BuildInstallable(priv, files)
	if err != nil {
		t.Fatal(err)
	}
	c.TrustKey("Matter wiki test key", pub)
	return k
}

func installed(t *testing.T) *kit {
	t.Helper()
	k := newKit(t)
	k.Install(k.signed)
	k.ApproveAll(matterwiki.ID)
	k.configureAI()
	return k
}

func (k *kit) configureAI() {
	k.t.Helper()
	a := k.Admin
	var keyBytes [16]byte
	if _, err := rand.Read(keyBytes[:]); err != nil {
		k.t.Fatal(err)
	}
	apiKey := "synthetic-" + hex.EncodeToString(keyBytes[:])
	a.Must(http.StatusOK, "PUT", "/api/v1/ai/providers/openai_compatible/key", map[string]any{
		"api_key": apiKey, "base_url": k.ai.srv.URL + "/",
	})
	for key, val := range map[string]any{
		"ai.primary_provider":     "compatible",
		"ai.compatible_base_url":  k.ai.srv.URL,
		"ai.primary_strong_model": "wiki-strong",
		"ai.primary_fast_model":   "wiki-fast",
	} {
		a.Must(http.StatusOK, "PATCH", "/api/v1/settings/"+key, map[string]any{"value": val})
	}
}

func startAIFake(t *testing.T, k *kit) *aiFake {
	t.Helper()
	f := &aiFake{kit: k, extra: map[string]string{}}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body struct {
			Messages []struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			} `json:"messages"`
		}
		_ = json.Unmarshal(raw, &body)
		system, prompt := "", ""
		for _, m := range body.Messages {
			text := messageText(m.Content)
			switch m.Role {
			case "system":
				system = text
			case "user":
				prompt = text
			}
		}
		k.aiMu.Lock()
		k.aiCalls = append(k.aiCalls, aiRequest{Path: r.URL.Path, Prompt: prompt, System: system, RawBody: string(raw)})
		k.aiMu.Unlock()
		content := f.reply(system, prompt)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]string{"content": content}}},
			"usage":   map[string]int{"prompt_tokens": 11, "completion_tokens": 7},
		})
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func messageText(raw json.RawMessage) string {
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &parts); err == nil {
		var b strings.Builder
		for _, p := range parts {
			b.WriteString(p.Text)
		}
		return b.String()
	}
	return string(raw)
}

var factIDLine = regexp.MustCompile(`(?m)^- id=([^\s]+) text=`)

func (f *aiFake) reply(system, prompt string) string {
	if f.kit.aiHold != nil {
		<-f.kit.aiHold
	}
	task := ""
	for _, name := range []string{
		matterwiki.TaskStructure, matterwiki.TaskAssertions,
		matterwiki.TaskReportedSpeech, matterwiki.TaskRelevance,
	} {
		if strings.Contains(system, "TASK: "+name) {
			task = name
			break
		}
	}
	f.kit.aiMu.Lock()
	override, ok := f.extra[task]
	f.kit.aiMu.Unlock()
	if ok {
		return override
	}
	doc := prompt
	if i := strings.Index(prompt, "\n\n---\n"); i >= 0 {
		doc = prompt[:i]
	}
	switch task {
	case matterwiki.TaskStructure:
		return fmt.Sprintf(`{"pages":[{"page":1,"start":0,"end":%d}],"sections":[{"title":"Deposition","slug":"deposition","page":1}]}`, len(doc))
	case matterwiki.TaskAssertions:
		return `{"assertions":[{"page":1,"declarant":"Avery Sample","text":"I was at the intersection of Main and Oak.","kind":"assertion"},{"page":1,"declarant":"Avery Sample","text":"The light was green when I entered.","kind":"assertion"}]}`
	case matterwiki.TaskReportedSpeech:
		return `{"pairs":[{"page":1,"declarant":"Avery Sample","report_text":"Riley Placeholder said the light was red.","reported_text":"the light was red","reported_declarant":"Riley Placeholder"}]}`
	case matterwiki.TaskRelevance:
		// Answer by fact_id so a text-only matcher would fail this fake.
		ids := factIDLine.FindAllStringSubmatch(prompt, -1)
		var scores []string
		notes := []string{"location", "signal", "report", "reported"}
		for i, m := range ids {
			note := "fact"
			if i < len(notes) {
				note = notes[i]
			}
			score := 90 - i*10
			if score < 10 {
				score = 10
			}
			scores = append(scores, fmt.Sprintf(`{"fact_id":%q,"score":%d,"note":%q}`, m[1], score, note))
		}
		return `{"scores":[` + strings.Join(scores, ",") + `]}`
	default:
		return `{"ok":true}`
	}
}

func (k *kit) ctx(who, matter string) string {
	k.t.Helper()
	body := map[string]any{}
	if matter != "" {
		body["matter_id"] = matter
	}
	r := k.As(who).Do("POST", "/api/v1/modules/"+matterwiki.ID+"/context-tokens", body)
	if r.Code != http.StatusCreated {
		return ""
	}
	tok, _ := r.JSON["token"].(string)
	return tok
}

// coreShows asks the core whether who can read the file. Who sees an attorney-only file
// is the core's call (firm only: attorneys, staff and admins), so the module must show
// exactly what the core shows.
func (k *kit) coreShows(who, fileID string) bool {
	k.t.Helper()
	return k.As(who).Do("GET", "/api/v1/files/"+fileID, nil).Code == http.StatusOK
}

// coreLetsWriteAttorneyOnly asks the core whether who may put an attorney-only file on
// the matter, the way export saves its file. A core that lets the whole firm work with
// attorney-only files says yes for staff and admins too.
func (k *kit) coreLetsWriteAttorneyOnly(who, matter string) bool {
	k.t.Helper()
	u := k.As(who)
	data := []byte("probe")
	up := u.Do("POST", "/api/v1/file-uploads", map[string]any{
		"file_name": "probe.md", "matter_id": matter, "size_bytes": len(data), "media_type": "text/markdown",
	})
	if up.Code != http.StatusCreated {
		return false
	}
	upID, _ := up.JSON["id"].(string)
	if r := u.Raw("PUT", "/api/v1/file-uploads/"+upID, data, "Content-Type", "application/octet-stream",
		"Content-Range", fmt.Sprintf("bytes 0-%d/%d", len(data)-1, len(data))); r.Code != http.StatusOK {
		return false
	}
	if r := u.Do("POST", "/api/v1/file-uploads/"+upID+"/complete", map[string]any{}); r.Code != http.StatusOK {
		return false
	}
	return u.Do("POST", "/api/v1/files", map[string]any{"upload_id": upID, "attorney_only": true}).Code == http.StatusCreated
}

func at(path, tok string) string {
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	return "/m/" + matterwiki.ID + path + sep + "context=" + url.QueryEscape(tok)
}

func (k *kit) moduleHTTP() *http.Client {
	return &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		k.hideMu.Lock()
		hide := k.hideFileGet
		k.hideMu.Unlock()
		if hide != "" && req.Method == http.MethodGet && req.URL.Path == "/api/v1/files/"+hide {
			return &http.Response{
				StatusCode: http.StatusNotFound,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"code":"not_found","detail":"file not found"}`)),
				Request:    req,
			}, nil
		}
		return http.DefaultTransport.RoundTrip(req)
	})}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func (k *kit) setHideFileGet(fileID string) {
	k.hideMu.Lock()
	k.hideFileGet = fileID
	k.hideMu.Unlock()
}

func (k *kit) do(who, method, path, matter string, body any) coretest.Resp {
	k.t.Helper()
	tok := k.ctx(who, matter)
	// Context token goes in the header (and POST form), never as the sole auth on the URL.
	u := k.As(who)
	if method != http.MethodGet && method != http.MethodHead && method != http.MethodOptions {
		return u.Do(method, "/m/"+matterwiki.ID+path, body, coretest.ContextHeader, tok, "X-CSRF-Token", k.frameCSRF(u))
	}
	return u.Do(method, "/m/"+matterwiki.ID+path, body, coretest.ContextHeader, tok)
}

func (k *kit) doHeader(who, method, path, matter string, body any) coretest.Resp {
	k.t.Helper()
	tok := k.ctx(who, matter)
	u := k.As(who)
	if method != http.MethodGet && method != http.MethodHead && method != http.MethodOptions {
		return u.Do(method, "/m/"+matterwiki.ID+path, body, coretest.ContextHeader, tok, "X-CSRF-Token", k.frameCSRF(u))
	}
	return u.Do(method, "/m/"+matterwiki.ID+path, body, coretest.ContextHeader, tok)
}

func (k *kit) uploadFile(who, matter, name string, data []byte) (fileID, versionID string) {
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
	file := u.Must(http.StatusCreated, "POST", "/api/v1/files", map[string]any{"upload_id": upID})
	fileID, _ = file.JSON["id"].(string)
	versionID, _ = file.JSON["current_version_id"].(string)
	return fileID, versionID
}

func (k *kit) aiLog() []aiRequest {
	k.aiMu.Lock()
	defer k.aiMu.Unlock()
	out := make([]aiRequest, len(k.aiCalls))
	copy(out, k.aiCalls)
	return out
}

// setReply makes the fake AI answer task with body from now on.
func (k *kit) setReply(task, body string) {
	k.aiMu.Lock()
	k.ai.extra[task] = body
	k.aiMu.Unlock()
}

func (k *kit) clearAILog() {
	k.aiMu.Lock()
	k.aiCalls = nil
	k.aiMu.Unlock()
}

const depositionMD = `DEPOSITION OF AVERY SAMPLE

Q. Where were you on the evening of the collision?
A. I was at the intersection of Main and Oak.

Q. What colour was the light?
A. The light was green when I entered.

Q. Did anyone say otherwise?
A. Riley Placeholder said the light was red.
`

// frameCSRF reads the module-bound token delivered by the real core on a frame GET.
// The test adapter above exposes that header on the OpenAPI response so even users
// denied module pages can pass CSRF and reach the module's authorization checks.
func (k *kit) frameCSRF(u *coretest.User) string {
	k.t.Helper()
	req, err := http.NewRequest(http.MethodGet, k.URL+"/m/"+matterwiki.ID+"/api/openapi.json", nil)
	if err != nil {
		k.t.Fatal(err)
	}
	res, err := u.HTTP.Do(req)
	if err != nil {
		k.t.Fatal(err)
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, res.Body)
	token := res.Header.Get(modulekit.FrameSessionCSRFHeader)
	if res.StatusCode != http.StatusOK || token == "" {
		k.t.Fatalf("frame GET: status %d, missing module CSRF token: %t", res.StatusCode, token == "")
	}
	return token
}
