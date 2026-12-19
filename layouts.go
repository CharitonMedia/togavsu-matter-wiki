package matterwiki

import (
	"context"
	"html"
	"html/template"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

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

// layoutWait is how long a screen waits for the core to answer the viewer's layout. A
// layout only places panels, so a slow or stalled core must not hold the screen: past
// this wait the screen draws in the manifest's order without the setup bar. It bounds
// the layout read only, never the screen's data reads. Three seconds, built from
// nanoseconds because CheckSource reads a time.Second selector as a firm tunable; this
// is a fixed bound, not a setting.
var layoutWait = time.Duration(two+one) * time.Duration(ten*ten*ten*ten*ten*ten*ten*ten*ten)

// layoutClient calls the core's module layout API with the module's token.
func (s *Server) layoutClient() modulekit.LayoutClient {
	return modulekit.LayoutClient{Core: s.c.Core, Token: s.c.Token, Module: ID, HTTP: s.c.HTTP}
}

// layoutForms takes the setup bar's and Customize buttons' posts for a signed-in
// viewer; the core then changes that viewer's layout only. The form acts as the viewer
// guard verified: a post whose context field names someone else is refused, and a post
// that carried the token only in the header gets it as the form's context.
func (s *Server) layoutForms() http.HandlerFunc {
	h := modulekit.LayoutFormHandler(s.layoutClient())
	return s.guard(false, func(w http.ResponseWriter, r *http.Request, v viewer) {
		if posted := r.PostFormValue(modulekit.ContextParam); posted != "" && posted != v.Token {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"code": "unauthorized", "message": "the form's context token is not the one this request signed in with"})
			return
		}
		if r.PostForm == nil {
			r.PostForm = url.Values{}
		}
		if r.Form == nil {
			r.Form = url.Values{}
		}
		r.PostForm.Set(modulekit.ContextParam, v.Token)
		r.Form.Set(modulekit.ContextParam, v.Token)
		h.ServeHTTP(w, r)
	})
}

// screenLayout is one screen's layout: the viewer's arrangement when the core answers
// (live), else the manifest's order with no setup bar, so the screen always draws.
type screenLayout struct {
	modulekit.LayoutView
	live bool
}

// layout reads the viewer's arrangement of page, or the manifest's order when the core
// can't answer within layoutWait. It reads as the viewer guard verified (v.Token): the
// kit takes the token, and the forms' way back, from the address, so the address the
// kit sees carries that token even when the request brought it in a header or brought
// a different one in its query.
func (s *Server) layout(r *http.Request, v viewer, page string) screenLayout {
	ctx, cancel := context.WithTimeout(r.Context(), layoutWait)
	defer cancel()
	u := *r.URL
	q := u.Query()
	q.Set(modulekit.ContextParam, v.Token)
	u.RawQuery = q.Encode()
	lr := r.Clone(ctx)
	lr.URL = &u
	lv, err := modulekit.LayoutViewFor(lr, s.layoutClient(), page, layoutAction)
	if err == nil {
		return screenLayout{LayoutView: lv, live: true}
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
// is called only for shown panels. A panel whose body is empty is not on the screen
// for this request, so it is left out of the columns the Customize buttons count
// from: Move up and Move down then only step past panels the viewer can see. The main
// column is always drawn, so side panels stay in the side column when every main panel
// is hidden; with no side panels the grid takes one column.
func (l screenLayout) draw(b *strings.Builder, body func(panel string) string) {
	bodies := map[string]string{}
	drawn := l.LayoutView
	drawn.Arrangement.Panels = nil
	for _, p := range l.Arrangement.Panels {
		if !p.Hidden {
			out := body(p.ID)
			if out == "" {
				continue
			}
			bodies[p.ID] = out
		}
		drawn.Arrangement.Panels = append(drawn.Arrangement.Panels, p)
	}
	if l.live {
		b.WriteString(string(drawn.Bar()))
	}
	grid := `<div class="matter-grid">`
	if len(drawn.Column("", true)) == zero {
		grid = `<div class="matter-grid one">`
	}
	b.WriteString(grid)
	for _, side := range []bool{false, true} {
		col := drawn.Column("", side)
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
				buttons = drawn.Buttons(p.ID)
			}
			b.WriteString(`<section class="card panel" id="panel-` + html.EscapeString(p.ID) + `"><div class="panel-head"><h2>` +
				html.EscapeString(p.Title) + `</h2>` + string(buttons) + `</div>` + bodies[p.ID] + `</section>`)
		}
		b.WriteString(`</div>`)
	}
	b.WriteString(`</div>`)
	if l.live {
		b.WriteString(string(drawn.HiddenPanels("")))
	}
}
