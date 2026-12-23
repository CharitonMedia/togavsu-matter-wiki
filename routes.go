package matterwiki

import (
	"net/http"
)

type route struct {
	Method string
	Path   string
	// OperationID names the endpoint in openapi.json; the core names the agent tool after
	// it. Every /api/ route but the document itself has one.
	OperationID string
	Summary     string
	// Query lists the query parameters an /api/ route reads.
	Query []queryParam
	// Body lists the fields of the JSON body an /api/ route reads, all optional.
	Body []bodyField
	// Created is the success status when it is not 200 OK.
	Created bool
	// Idempotent lists the Idempotency-Key header the route passes on to the core.
	Idempotent bool
	Admin      bool
	Page       bool
	h          func(http.ResponseWriter, *http.Request, viewer)
	handler    http.HandlerFunc
}

func (s *Server) routes() []route {
	rs := []route{
		{Method: "GET", Path: "/matter", Summary: "Matter wiki tab", Page: true, h: s.matterPage},
		{Method: "GET", Path: "/matter/rebuild", Summary: "Rebuild from documents action", Page: true, h: s.rebuildAllPage},
		{Method: "GET", Path: "/matter/rebuild-one", Summary: "Rebuild one document action", Page: true, h: s.rebuildOnePage},
		{Method: "GET", Path: "/matter/export", Summary: "Export wiki action", Page: true, h: s.exportPage},
		{Method: "GET", Path: "/source", Summary: "A fact's source page, verbatim", Page: true, h: s.sourcePageHTML},

		{Method: "GET", Path: "/api/matters/{matter_id}/wiki", OperationID: "getWiki", Summary: "List wiki pages, facts and document build status", Query: []queryParam{
			{"declarant", "Only facts from this declarant"},
			{"file_id", "Only facts from this document"},
			{"min_score", "Only facts whose relevance score is at least this number; when left out, every fact is listed"},
		}, h: s.wikiAPI},
		{Method: "GET", Path: "/api/matters/{matter_id}/files", OperationID: "listFiles", Summary: "List the matter's documents that can be rebuilt one at a time, with each one's build state", h: s.filesAPI},
		{Method: "POST", Path: "/api/matters/{matter_id}/rebuild", OperationID: "rebuildAll", Summary: "Queue and rebuild every document with a Markdown rendition", h: s.rebuildAllAPI},
		{Method: "POST", Path: "/api/matters/{matter_id}/files/{file_id}/rebuild", OperationID: "rebuildFile", Summary: "Rebuild one document; leave others untouched", h: s.rebuildOneAPI},
		{Method: "POST", Path: "/api/matters/{matter_id}/export", OperationID: "exportWiki", Summary: "Export firm-only work-product Markdown with privileged facts flagged (attorneys, staff and admins)", Created: true, h: s.exportAPI},
		{Method: "GET", Path: "/api/matters/{matter_id}/files/{file_id}/pages/{page}", OperationID: "getSourcePage", Summary: "The verbatim layer 1 text of one page of a document, a fact's source", h: s.sourceAPI},
		{Method: "GET", Path: "/api/matters/{matter_id}/runs", OperationID: "listRuns", Summary: "Build run history for the matter", h: s.runsAPI},
	}
	layouts := len(rs)
	rs = append(rs, s.layoutRoutes()...)
	for i := range rs {
		rs[i].handler = s.guard(rs[i].Admin, rs[i].h)
		if i >= layouts {
			rs[i].handler = s.layoutReady(rs[i].handler)
		}
	}
	rs = append(rs,
		route{Method: "GET", Path: "/api/openapi.json", Summary: "This document", handler: s.openapi},
		route{Method: "GET", Path: "/api/{$}", Summary: "API index", handler: s.openapi},
	)
	return rs
}

type queryParam struct{ Name, About string }

// bodyField is one field of a route's JSON body; Type is its JSON schema type.
type bodyField struct{ Name, Type, About string }

// docRoutes serve openapi.json itself; they are not operations in it.
func docRoute(path string) bool { return path == "/api/openapi.json" || path == "/api/{$}" }
