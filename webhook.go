package matterwiki

import (
	"net/http"
	"time"

	"github.com/CharitonMedia/togavsu/pkg/modulekit"
)

// ContextHeader carries a frame's context token on calls back to the core.
const ContextHeader = modulekit.ContextHeader

// SignatureHeader carries the core webhook signature, including timestamped deliveries.
const SignatureHeader = modulekit.SignatureHeader

// EventPayload is what a module receives for one event.
type EventPayload struct {
	ID         string `json:"id"`
	Action     string `json:"action"`
	RecordType string `json:"record_type"`
	RecordID   string `json:"record_id"`
	MatterID   string `json:"matter_id,omitempty"`
	OccurredAt string `json:"occurred_at"`
	Module     string `json:"module"`
}

// verifyWebhook uses the public kit's verifier for timestamped core deliveries
// and legacy raw-body signatures, with the core's existing verification policy.
func verifyWebhook(secret string, headers http.Header, body []byte, now time.Time) error {
	return modulekit.VerifyWebhookHeaders(secret, headers, body, now, time.Duration(zero))
}
