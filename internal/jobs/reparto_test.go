package jobs

import (
	"testing"

	"jighub/internal/notify"
)

func TestSeguridadTieneSuCola(t *testing.T) {
	if q := (FanoutArgs{notify.Fanout{Security: true}}).InsertOpts().Queue; q != QueueMail {
		t.Fatalf("seguridad en %q", q)
	}
	if q := (FanoutArgs{}).InsertOpts().Queue; q != QueueNotices {
		t.Fatalf("el resto en %q", q)
	}
	if q := (RegisterWebhookArgs{}).InsertOpts().Queue; q != QueueNotices {
		t.Fatalf("registrar webhooks en %q", q)
	}
	if q := (ProjectOrgsArgs{}).InsertOpts().Queue; q != QueueCommon {
		t.Fatalf("organizaciones de jig en %q", q)
	}
}
