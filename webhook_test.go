package matterwiki

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"testing"
)

func TestVerifyWebhook_emptySecretRefused(t *testing.T) {
	if err := verifyWebhook("", "sha256="+hex.EncodeToString(make([]byte, 32)), []byte(`{}`)); err == nil {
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
	if err := verifyWebhook("secret", hdr, body); err != nil {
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
