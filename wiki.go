// Package matterwiki is the Matter wiki module for Togavsu: a per-matter wiki built from
// Doc Tender's Markdown copies of the matter's files, with every fact tied to its source
// page, declarant and (when discovery is installed) exhibit number.
//
// The module runs in its own container. It reaches core records only through the core
// API with its scoped token and the viewer's context token, so walls, roles and
// attorney-only rules come from the core. It keeps its own rows in schema mod_matter_wiki.
package matterwiki

import (
	"context"
	"database/sql"
	"embed"
	"io"
	"io/fs"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"
)

// ID is the module id from the manifest.
const ID = "matter-wiki"

// Version is the module version from the manifest.
const Version = "1.0.2"

// Prefix is where the core serves the module's pages.
const Prefix = "/m/" + ID

// AI task ids declared in the manifest. SPEC §14.4 names wiki.structure etc.; the kit
// rejects dotted AI task slugs, so these underscore forms ship until a CORE change
// allows the SPEC ids (Contributor gaps / Proposed change).
const (
	TaskStructure      = "wiki_structure"
	TaskAssertions     = "wiki_assertions"
	TaskReportedSpeech = "wiki_reported_speech"
	TaskRelevance      = "wiki_relevance"
)

//go:embed package
var packageFS embed.FS

//go:embed pages
var pagesFS embed.FS

// Files returns the package files (manifest and migrations) by package path.
func Files() (map[string][]byte, error) {
	out := map[string][]byte{}
	err := fs.WalkDir(packageFS, "package", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := packageFS.ReadFile(p)
		if err != nil {
			return err
		}
		out[strings.TrimPrefix(p, "package/")] = b
		return nil
	})
	return out, err
}

// Config is what the container gets: the core's address, its secrets and its own DB.
type Config struct {
	Core          string
	Token         string
	WebhookSecret string
	DB            *sql.DB
	HTTP          *http.Client
	Now           func() time.Time
	Log           *log.Logger
}

// ErrEmptyWebhookSecret is returned when Config.WebhookSecret is empty at startup.
var ErrEmptyWebhookSecret = errString("togavsu_webhook_secret is empty")

type errString string

func (e errString) Error() string { return string(e) }

// Server is the module's HTTP server.
type Server struct {
	c       Config
	buildMu sync.Mutex
	workers sync.WaitGroup
}

// New returns the server. WebhookSecret may be empty only for tests that never
// verify events; Serve and Validate refuse an empty secret.
func New(c Config) *Server {
	if c.HTTP == nil {
		c.HTTP = http.DefaultClient
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.Log == nil {
		c.Log = log.New(io.Discard, "", discardLogFlags)
	}
	return &Server{c: c}
}

// Validate checks configuration required to serve (non-empty webhook secret).
func (c Config) Validate() error {
	if strings.TrimSpace(c.WebhookSecret) == "" {
		return ErrEmptyWebhookSecret
	}
	return nil
}

// Wait blocks until every background build started by queueBuild has finished.
func (s *Server) Wait() { s.workers.Wait() }

// Shutdown waits for background builds to finish or for ctx to cancel.
func (s *Server) Shutdown(ctx context.Context) error {
	done := make(chan struct{})
	go func() {
		s.workers.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Handler serves every page, JSON endpoint and the event webhook.
func (s *Server) Handler() http.Handler {
	m := http.NewServeMux()
	for _, rt := range s.routes() {
		m.HandleFunc(rt.Method+" "+rt.Path, rt.handler)
	}
	m.HandleFunc("POST /layout/{action}", s.layoutForms())
	m.HandleFunc("POST /events", s.events)
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") })
	m.HandleFunc("GET /static/{name}", s.static)
	return m
}

func (s *Server) now() time.Time { return s.c.Now().UTC() }

// queueBuild schedules a background build and returns immediately. The webhook/request
// context must not run the AI passes.
func (s *Server) queueBuild(tok, matterID, fileID, trigger string) {
	s.workers.Add(one)
	go func() {
		defer s.workers.Done()
		ctx := context.Background()
		if err := s.buildQueued(ctx, tok, matterID, fileID, trigger); err != nil {
			s.c.Log.Printf("matter-wiki: background build: %v", err)
		}
	}()
}
