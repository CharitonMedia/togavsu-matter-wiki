package acceptance

import (
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	matterwiki "github.com/CharitonMedia/togavsu-matter-wiki"
	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

// Verify the browser submits the token rendered from the core's frame GET, while
// ordinary session tokens and another person's frame token cannot authorize a write.
func TestBrowserFormFrameCSRF(t *testing.T) {
	k := installed(t)
	w := k.world()
	page := k.do(coretest.Attorney, http.MethodGet, "/matter?matter_id="+w.Matter, w.Matter, nil)
	if page.Code != http.StatusOK {
		t.Fatalf("page: %d %s", page.Code, page.Body)
	}
	forms := regexp.MustCompile(`(?s)<form\b[^>]*>.*?</form>`).FindAllString(page.Body, -1)
	var token string
	posts := 0
	for _, form := range forms {
		field := regexp.MustCompile(`<input type="hidden" name="csrf" value="([^"]*)">`).FindStringSubmatch(form)
		if !strings.Contains(form, `method="post"`) {
			if len(field) != 0 {
				t.Fatal("GET form exposes CSRF in the URL")
			}
			continue
		}
		posts++
		if len(field) != 2 || field[1] == "" {
			t.Fatalf("POST form lacks frame CSRF: %s", form)
		}
		value := html.UnescapeString(field[1])
		if token != "" && value != token {
			t.Fatal("POST forms use different tokens")
		}
		token = value
	}
	if posts == 0 || token != k.frameCSRF(k.Attorney) || token == k.Attorney.CSRF {
		t.Fatal("page does not render this session's module-bound token")
	}
	contextField := regexp.MustCompile(`<input type="hidden" name="context" value="([^"]+)">`).FindStringSubmatch(page.Body)
	if len(contextField) != 2 {
		t.Fatal("form lacks context")
	}
	fields := url.Values{"context": {html.UnescapeString(contextField[1])}}
	for _, bad := range []string{"", k.Attorney.CSRF, k.frameCSRF(k.Staff)} {
		fields.Set("csrf", bad)
		r := k.Attorney.Do(http.MethodPost, matterwiki.Prefix+"/api/matters/"+w.Matter+"/rebuild", fields, "X-CSRF-Token", "")
		if r.Code != http.StatusForbidden || !strings.Contains(r.Body, "csrf_required") {
			t.Fatalf("invalid frame CSRF: %d %s", r.Code, r.Body)
		}
	}
	fields.Set("csrf", token)
	r := k.Attorney.Do(http.MethodPost, matterwiki.Prefix+"/api/matters/"+w.Matter+"/rebuild", fields, "X-CSRF-Token", "")
	if r.Code != http.StatusOK {
		t.Fatalf("browser form: %d %s", r.Code, r.Body)
	}
}
