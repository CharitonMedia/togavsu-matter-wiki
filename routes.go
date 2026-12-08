package matterwiki

import (
	"net/http"
)

type route struct {
	Method  string
	Path    string
	Summary string
	Admin   bool
	Page    bool
	h       func(http.ResponseWriter, *http.Request, viewer)
	handler http.HandlerFunc
}

func (s *Server) routes() []route {
	rs := []route{
		{Method: "GET", Path: "/matter", Summary: "Matter wiki tab", Page: true, h: s.matterPage},
		{Method: "GET", Path: "/matter/rebuild", Summary: "Rebuild from documents action", Page: true, h: s.rebuildAllPage},
		{Method: "GET", Path: "/matter/rebuild-one", Summary: "Rebuild one document action", Page: true, h: s.rebuildOnePage},
		{Method: "GET", Path: "/matter/export", Summary: "Export wiki action", Page: true, h: s.exportPage},
		{Method: "GET", Path: "/source", Summary: "A fact's source page, verbatim", Page: true, h: s.sourcePageHTML},

		{Method: "GET", Path: "/api/matters/{matter_id}/wiki", Summary: "List wiki pages, facts and document build status", h: s.wikiAPI},
		{Method: "POST", Path: "/api/matters/{matter_id}/rebuild", Summary: "Queue and rebuild every document with a Markdown rendition", h: s.rebuildAllAPI},
		{Method: "POST", Path: "/api/matters/{matter_id}/files/{file_id}/rebuild", Summary: "Rebuild one document; leave others untouched", h: s.rebuildOneAPI},
		{Method: "POST", Path: "/api/matters/{matter_id}/export", Summary: "Export attorney-only work-product Markdown with privileged facts flagged", h: s.exportAPI},
		{Method: "GET", Path: "/api/matters/{matter_id}/files/{file_id}/pages/{page}", Summary: "The verbatim layer 1 text of one page of a document, a fact's source", h: s.sourceAPI},
		{Method: "GET", Path: "/api/matters/{matter_id}/runs", Summary: "Build run history for the matter", h: s.runsAPI},
	}
	for i := range rs {
		rs[i].handler = s.guard(rs[i].Admin, rs[i].h)
	}
	rs = append(rs,
		route{Method: "GET", Path: "/api/openapi.json", Summary: "This document", handler: s.openapi},
		route{Method: "GET", Path: "/api/{$}", Summary: "API index", handler: s.openapi},
	)
	return rs
}
