package matterwiki

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"testing"
	"time"

	"github.com/CharitonMedia/togavsu/pkg/modulekit"
)

func TestVerifyWebhook_emptySecretRefused(t *testing.T) {
	if err := verifyWebhook("", http.Header{SignatureHeader: {"sha256=" + hex.EncodeToString(make([]byte, 32))}}, []byte(`{}`), time.Now()); err == nil {
		t.Fatal("empty secret must refuse verification")
	}
}

func TestConfigValidate_emptySecret(t *testing.T) {
	if err := (Config{}).Validate(); err == nil {
		t.Fatal("Validate must refuse empty webhook secret")
	}
	if err := (Config{WebhookSecret: "s"}).Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestVerifyWebhook_ok(t *testing.T) {
	body := []byte(`{"id":"e1"}`)
	mac := hmac.New(sha256.New, []byte("secret"))
	mac.Write(body)
	hdr := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if err := verifyWebhook("secret", http.Header{SignatureHeader: {hdr}}, body, time.Now()); err != nil {
		t.Fatal(err)
	}
}

func TestShutdown_waitsForWorkers(t *testing.T) {
	s := New(Config{WebhookSecret: "secret"})
	started := make(chan struct{})
	release := make(chan struct{})
	s.workers.Add(one)
	go func() {
		defer s.workers.Done()
		close(started)
		<-release
	}()
	<-started
	done := make(chan error, one)
	go func() { done <- s.Shutdown(context.Background()) }()
	select {
	case err := <-done:
		t.Fatalf("Shutdown returned before worker finished: %v", err)
	default:
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestVerifyWebhook_timestampedDelivery(t *testing.T) {
	var key [32]byte
	if _, err := rand.Read(key[:]); err != nil {
		t.Fatal(err)
	}
	secret := hex.EncodeToString(key[:])
	now := time.Now()
	body := []byte(`{"id":"e1"}`)
	headers := modulekit.SignCoreWebhookHeaders(secret, now, body)
	if err := verifyWebhook(secret, headers, body, now); err != nil {
		t.Fatal(err)
	}
	if err := verifyWebhook(secret, headers, []byte(`{"id":"e2"}`), now); err == nil {
		t.Fatal("changed body accepted")
	}
	if err := verifyWebhook(secret+"changed", headers, body, now); err == nil {
		t.Fatal("wrong secret accepted")
	}
	headers.Set(modulekit.TimestampHeader, "invalid")
	if err := verifyWebhook(secret, headers, body, now); err == nil {
		t.Fatal("invalid timestamp accepted")
	}
}
