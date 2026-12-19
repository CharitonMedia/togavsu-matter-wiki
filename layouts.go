package matterwiki

import (
	"html"
	"html/template"
	"net/http"
	"strings"
	"sync"

	"github.com/CharitonMedia/togavsu/pkg/modulekit"
)

// Screen layouts (PRD 8.6). Each screen is split into panels that every firm user
// (staff, paralegal, attorney or admin) can move, hide and save as named setups. The
// manifest's layout_pages list the panels in the order the screen drew them before; the
// core keeps each person's arrangement, and this file draws the screen in that order
// with the kit's setup bar and Customize buttons. A layout changes only where panels
// sit, never what data the viewer can read.

// layoutAction is the frame address of the layout form handler.
const layoutAction = Prefix + "/layout"

// layoutClient calls the core's module layout API with the module's token.
func (s *Server) layoutClient() modulekit.LayoutClient {
	return modulekit.LayoutClient{Core: s.c.Core, Token: s.c.Token, Module: ID, HTTP: s.c.HTTP}
}

// layoutForms takes the setup bar's and Customize buttons' posts for a signed-in
// viewer; the core then changes that viewer's layout only.
func (s *Server) layoutForms() http.HandlerFunc {
	h := modulekit.LayoutFormHandler(s.layoutClient())
	return s.guard(false, func(w http.ResponseWriter, r *http.Request, _ viewer) { h.ServeHTTP(w, r) })
}

// screenLayout is one screen's layout: the viewer's arrangement when the core answers
// (live), else the manifest's order with no setup bar, so the screen always draws.
type screenLayout struct {
	modulekit.LayoutView
	live bool
}

// layout reads the viewer's arrangement of page, or the manifest's order when the core
// can't answer.
func (s *Server) layout(r *http.Request, page string) screenLayout {
	if r.URL.Query().Get(modulekit.ContextParam) == "" {
		// A request that carries the context token in a header or form field: the
		// kit reads it, and the forms' way back, from the address.
		if tok := contextToken(r); tok != "" {
			u := *r.URL
			q := u.Query()
			q.Set(modulekit.ContextParam, tok)
			u.RawQuery = q.Encode()
			r = r.Clone(r.Context())
			r.URL = &u
		}
	}
	v, err := modulekit.LayoutViewFor(r, s.layoutClient(), page, layoutAction)
	if err == nil {
		return screenLayout{LayoutView: v, live: true}
	}
	s.c.Log.Printf("matter-wiki: layout of %s: %v", page, err)
	return screenLayout{LayoutView: modulekit.LayoutView{Page: page, Arrangement: declaredLayout(page)}}
}

var (
	declaredOnce  sync.Once
	declaredPages map[string]modulekit.LayoutPage
)

// declaredPage is page as the manifest declares it, and whether it declares one.
func declaredPage(page string) (modulekit.LayoutPage, bool) {
	declaredOnce.Do(func() {
		declaredPages = map[string]modulekit.LayoutPage{}
		raw, err := packageFS.ReadFile("package/" + modulekit.ManifestFile)
		if err != nil {
			return
		}
		m, err := modulekit.ParseManifest(raw)
		if err != nil {
			return
		}
		for _, p := range m.LayoutPages {
			declaredPages[p.ID] = p
		}
	})
	p, ok := declaredPages[page]
	return p, ok
}

// declaredLayout is page as the manifest declares it: the standard layout.
func declaredLayout(page string) modulekit.LayoutArrangement {
	p, _ := declaredPage(page)
	a := modulekit.LayoutArrangement{Page: modulekit.LayoutPageID(ID, page), Title: p.Title}
	for _, side := range []bool{false, true} {
		order := zero
		for _, pn := range p.Panels {
			if pn.Side != side {
				continue
			}
			col := "main"
			if side {
				col = "side"
			}
			a.Panels = append(a.Panels, modulekit.LayoutPanel{ID: pn.ID, Title: pn.Title, Tab: pn.Tab, Column: col, Side: side, Hidden: pn.Hidden, Order: order})
			order++
		}
	}
	return a
}

// draw writes the screen's panels in the viewer's order: the setup bar, the main and
// side columns, and in Customize the hidden panels. body draws one panel's inside; it
// is called only for shown panels.
func (l screenLayout) draw(b *strings.Builder, body func(panel string) string) {
	if l.live {
		b.WriteString(string(l.Bar()))
	}
	b.WriteString(`<div class="matter-grid">`)
	for _, side := range []bool{false, true} {
		col := l.Column("", side)
		if side && len(col) == zero {
			continue
		}
		if side {
			b.WriteString(`<div class="matter-side">`)
		} else {
			b.WriteString(`<div class="matter-main">`)
		}
		for _, p := range col {
			var buttons template.HTML
			if l.live {
				buttons = l.Buttons(p.ID)
			}
			b.WriteString(`<section class="card panel" id="panel-` + html.EscapeString(p.ID) + `"><div class="panel-head"><h2>` +
				html.EscapeString(p.Title) + `</h2>` + string(buttons) + `</div>` + body(p.ID) + `</section>`)
		}
		b.WriteString(`</div>`)
	}
	b.WriteString(`</div>`)
	if l.live {
		b.WriteString(string(l.HiddenPanels("")))
	}
}
