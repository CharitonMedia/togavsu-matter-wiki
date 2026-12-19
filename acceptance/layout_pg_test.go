package acceptance

import (
	"encoding/json"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"

	matterwiki "github.com/CharitonMedia/togavsu-matter-wiki"
	"github.com/CharitonMedia/togavsu/pkg/modulekit"
	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

var panelIDs = regexp.MustCompile(`<section class="card panel" id="panel-([a-z-]+)">`)

func panels(body string) []string {
	var ids []string
	for _, m := range panelIDs.FindAllStringSubmatch(body, -1) {
		ids = append(ids, m[1])
	}
	return ids
}

// A staff user arranges the Wiki tab through the frame on the real core: the core lists
// the page for agents, the move shows on the next draw for that user only, and the
// attorney's tab keeps the standard order.
func TestStaffArrangesWikiTab(t *testing.T) {
	k := installed(t)
	w := k.world()
	page := modulekit.LayoutPageID(matterwiki.ID, "wiki")
	staff := k.As(coretest.Staff)
	if list := staff.Do("GET", "/api/v1/layout-pages", nil); list.Code != http.StatusOK || !strings.Contains(list.Body, `"`+page+`"`) {
		t.Fatalf("layout-pages lacks %s: %d %s", page, list.Code, list.Body)
	}

	tok := k.ctx(coretest.Staff, w.Matter)
	tab := at("/matter?matter_id="+url.QueryEscape(w.Matter), tok)
	r := staff.Do("GET", tab+"&edit=1", nil)
	if r.Code != http.StatusOK || !slices.Equal(panels(r.Body), []string{"actions", "filters", "status", "pages"}) || !strings.Contains(r.Body, `id="customize-hint"`) {
		t.Fatalf("standard tab: %d %v", r.Code, panels(r.Body))
	}
	csrf := regexp.MustCompile(`name="csrf" value="([^"]+)"`).FindStringSubmatch(r.Body)
	if csrf == nil {
		t.Fatal("the layout forms carry no frame CSRF")
	}
	form := url.Values{"context": {tok}, "page": {"wiki"}, "back": {tab}, "csrf": {html.UnescapeString(csrf[1])},
		"panel": {"pages"}, "op": {"up"}, "past": {"status"}, "edit": {"1"}}
	if res := staff.Do("POST", "/m/"+matterwiki.ID+"/layout/panel", form, "X-CSRF-Token", ""); res.Code != http.StatusSeeOther || !strings.Contains(res.Loc, "layout_notice=") {
		t.Fatalf("move: %d %s %s", res.Code, res.Loc, res.Body)
	}
	if r = staff.Do("GET", tab, nil); !slices.Equal(panels(r.Body), []string{"actions", "filters", "pages", "status"}) {
		t.Fatalf("after the move: %v", panels(r.Body))
	}
	var me struct {
		Widgets []struct {
			ID string `json:"widget_id"`
			Y  int    `json:"y"`
		} `json:"widgets"`
	}
	raw := staff.Do("GET", "/api/v1/me/layout?page="+url.QueryEscape(page), nil)
	if err := json.Unmarshal([]byte(raw.Body), &me); err != nil {
		t.Fatalf("me/layout: %d %s", raw.Code, raw.Body)
	}
	y := map[string]int{}
	for _, wd := range me.Widgets {
		y[wd.ID] = wd.Y
	}
	if y["pages"] >= y["status"] {
		t.Fatalf("the agent read of the layout doesn't show the move: %+v", me)
	}

	atok := k.ctx(coretest.Attorney, w.Matter)
	if r = k.Attorney.Do("GET", at("/matter?matter_id="+url.QueryEscape(w.Matter), atok), nil); !slices.Equal(panels(r.Body), []string{"actions", "filters", "status", "pages"}) {
		t.Fatalf("the attorney's tab changed: %v", panels(r.Body))
	}
}

// An agent arranges the same screen through the module's JSON endpoints on the real
// core: the move shows in the next read and on the drawn tab, an undeclared page
// answers 404, and the attorney's arrangement stays standard.
func TestStaffArrangesWikiTabThroughAPI(t *testing.T) {
	k := installed(t)
	w := k.world()
	order := func(r coretest.Resp) []string {
		var a struct {
			Panels []struct {
				ID     string `json:"id"`
				Hidden bool   `json:"hidden"`
			} `json:"panels"`
		}
		if err := json.Unmarshal([]byte(r.Body), &a); err != nil {
			t.Fatalf("arrangement: %d %s", r.Code, r.Body)
		}
		var ids []string
		for _, p := range a.Panels {
			if !p.Hidden {
				ids = append(ids, p.ID)
			}
		}
		return ids
	}
	if r := k.do(coretest.Staff, http.MethodGet, "/api/layouts/wiki", w.Matter, nil); r.Code != http.StatusOK || !slices.Equal(order(r), []string{"actions", "filters", "status", "pages"}) {
		t.Fatalf("standard read: %d %s", r.Code, r.Body)
	}
	if r := k.do(coretest.Staff, http.MethodPost, "/api/layouts/wiki/panels/pages/up", w.Matter, map[string]any{"past": "status"}); r.Code != http.StatusOK || !slices.Equal(order(r), []string{"actions", "filters", "pages", "status"}) {
		t.Fatalf("move: %d %s", r.Code, r.Body)
	}
	if r := k.do(coretest.Staff, http.MethodPost, "/api/layouts/wiki/panels/filters/hide", w.Matter, nil); r.Code != http.StatusOK || !slices.Equal(order(r), []string{"actions", "pages", "status"}) {
		t.Fatalf("hide: %d %s", r.Code, r.Body)
	}
	tok := k.ctx(coretest.Staff, w.Matter)
	if r := k.As(coretest.Staff).Do("GET", at("/matter?matter_id="+url.QueryEscape(w.Matter), tok), nil); !slices.Equal(panels(r.Body), []string{"actions", "pages", "status"}) {
		t.Fatalf("drawn tab after the API changes: %v", panels(r.Body))
	}
	if r := k.do(coretest.Staff, http.MethodGet, "/api/layouts/not-a-screen", w.Matter, nil); r.Code != http.StatusNotFound {
		t.Fatalf("undeclared page: %d %s", r.Code, r.Body)
	}
	if r := k.do(coretest.Attorney, http.MethodGet, "/api/layouts/wiki", w.Matter, nil); r.Code != http.StatusOK || !slices.Equal(order(r), []string{"actions", "filters", "status", "pages"}) {
		t.Fatalf("attorney read: %d %s", r.Code, r.Body)
	}
}

// A person saves a named default setup through the module's endpoints on the real core,
// changes the screen, and Reset puts the default back; a second setup with the same
// name is a 409 conflict, and the setup list counts against the limit the core reports.
func TestStaffNamedDefaultAndResetThroughAPI(t *testing.T) {
	k := installed(t)
	w := k.world()
	var a struct {
		Panels []struct {
			ID     string `json:"id"`
			Hidden bool   `json:"hidden"`
		} `json:"panels"`
		Setups []struct {
			ID      string `json:"id"`
			Name    string `json:"name"`
			Default bool   `json:"default"`
		} `json:"setups"`
		SetupLimit int  `json:"setup_limit"`
		CanSave    bool `json:"can_save"`
	}
	read := func(r coretest.Resp) []string {
		a.Panels, a.Setups = nil, nil
		if err := json.Unmarshal([]byte(r.Body), &a); err != nil {
			t.Fatalf("arrangement: %d", r.Code)
		}
		var ids []string
		for _, p := range a.Panels {
			if !p.Hidden {
				ids = append(ids, p.ID)
			}
		}
		return ids
	}
	if r := k.do(coretest.Staff, http.MethodPost, "/api/layouts/wiki/panels/pages/up", w.Matter, map[string]any{"past": "status"}); r.Code != http.StatusOK {
		t.Fatalf("move: %d", r.Code)
	}
	r := k.do(coretest.Staff, http.MethodPost, "/api/layouts/wiki/setups", w.Matter, map[string]any{"name": "Daily", "default": true})
	if r.Code != http.StatusOK {
		t.Fatalf("save: %d %s", r.Code, r.Body)
	}
	read(r)
	if len(a.Setups) != 1 || a.Setups[0].Name != "Daily" || !a.Setups[0].Default || a.SetupLimit < 1 || !a.CanSave {
		t.Fatalf("after save: %+v limit %d can save %t", a.Setups, a.SetupLimit, a.CanSave)
	}
	if r := k.do(coretest.Staff, http.MethodPost, "/api/layouts/wiki/setups", w.Matter, map[string]any{"name": "Daily"}); r.Code != http.StatusConflict || !strings.Contains(r.Body, `"conflict"`) {
		t.Fatalf("duplicate name: %d %s", r.Code, r.Body)
	}
	if r := k.do(coretest.Staff, http.MethodPost, "/api/layouts/wiki/panels/filters/hide", w.Matter, nil); r.Code != http.StatusOK || !slices.Equal(read(r), []string{"actions", "pages", "status"}) {
		t.Fatalf("hide: %d", r.Code)
	}
	if r := k.do(coretest.Staff, http.MethodPost, "/api/layouts/wiki/reset", w.Matter, nil); r.Code != http.StatusOK || !slices.Equal(read(r), []string{"actions", "filters", "pages", "status"}) {
		t.Fatalf("reset to the default: %d %v", r.Code, read(r))
	}
	tok := k.ctx(coretest.Staff, w.Matter)
	if r := k.As(coretest.Staff).Do("GET", at("/matter?matter_id="+url.QueryEscape(w.Matter), tok), nil); !slices.Equal(panels(r.Body), []string{"actions", "filters", "pages", "status"}) {
		t.Fatalf("drawn tab after reset: %v", panels(r.Body))
	}
}
