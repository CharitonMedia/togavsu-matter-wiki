package acceptance

import (
	"fmt"
	"net/http"
	"sync/atomic"
	"time"
)

type world struct {
	Matter, Number, County string
	Avery, Riley           string
}

var worldSeq atomic.Uint64

func (k *kit) world() world {
	k.t.Helper()
	a := k.Admin
	for key, v := range map[string]string{
		"firm.name": "Example Law LLC", "firm.address": "100 Main St, Testville, MO 65000",
		"firm.phone": "+15550100", "firm.email": "office@example.test",
		"firm.website": "https://example.test", "firm.time_zone": "America/Chicago",
	} {
		a.Must(http.StatusOK, "PATCH", "/api/v1/settings/"+key, map[string]any{"value": v})
	}
	w := world{}
	n := worldSeq.Add(1)
	countyName := "Testcounty"
	if n > 1 {
		countyName = fmt.Sprintf("Testcounty-%d", n)
	}
	county := a.Must(http.StatusCreated, "POST", "/api/v1/counties", map[string]any{"name": countyName, "state": "MO"})
	w.County, _ = county.JSON["id"].(string)
	matter := a.Must(http.StatusCreated, "POST", "/api/v1/matters", map[string]any{
		"name": "Sample v. Placeholder", "practice_area_id": k.PracticeArea,
		"billing_type": "hourly", "opened_on": time.Now().UTC().Format(time.DateOnly),
		"case_number": "CV-26-001", "court": "Circuit Court", "county_id": w.County,
		"client_position": "Petitioner", "responsible_attorney_user_id": k.Attorney.ID,
	})
	w.Matter, _ = matter.JSON["id"].(string)
	got := a.Must(http.StatusOK, "GET", "/api/v1/matters/"+w.Matter, nil)
	w.Number, _ = got.JSON["number"].(string)
	avery := a.Must(http.StatusCreated, "POST", "/api/v1/contacts", map[string]any{
		"kind": "person", "given_name": "Avery", "family_name": "Sample",
	})
	w.Avery, _ = avery.JSON["id"].(string)
	a.Must(http.StatusCreated, "POST", "/api/v1/matter-parties", map[string]any{
		"matter_id": w.Matter, "contact_id": w.Avery, "role": "client", "primary": true,
	})
	riley := a.Must(http.StatusCreated, "POST", "/api/v1/contacts", map[string]any{
		"kind": "person", "given_name": "Riley", "family_name": "Placeholder",
	})
	w.Riley, _ = riley.JSON["id"].(string)
	a.Must(http.StatusCreated, "POST", "/api/v1/matter-parties", map[string]any{
		"matter_id": w.Matter, "contact_id": w.Riley, "role": "opposing party", "primary": true,
	})
	return w
}
