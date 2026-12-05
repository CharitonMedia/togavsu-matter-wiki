package matterwiki

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
)

// ContextHeader carries a frame's context token on a module's calls back to the core.
// Documented in MODULE-KIT.md / coretest; the public kit does not re-export the modules
// constant for marketplace modules (see Contributor gaps).
const ContextHeader = "X-Togavsu-Context-Token"

// SignatureHeader carries the webhook signature: sha256= plus lowercase hex HMAC-SHA256
// of the raw body (CORE-36 / OpenAPI contract).
const SignatureHeader = "X-Togavsu-Signature"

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

// verifyWebhook applies the kit's sha256= HMAC rule. The public kit does not export
// modules.VerifyWebhook; this matches that contract (no module-side skew window).
func verifyWebhook(secret, header string, body []byte) error {
	if secret == "" {
		return errors.New("webhook secret is empty")
	}
	if !strings.HasPrefix(header, "sha256=") || len(header) != len("sha256=")+64 {
		return errors.New("malformed webhook signature")
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	want := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(want), []byte(header)) {
		return errors.New("webhook signature doesn't match")
	}
	return nil
}
