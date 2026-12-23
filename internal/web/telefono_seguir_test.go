package web_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/store"
)

// Lo de algo que se sigue llega al teléfono con el interruptor de revisión, y no si ya se silenció.
func TestTelefonoAvisaDeLoQueSeSigue(t *testing.T) {
	e, f := phoneEnv(t)
	ctx := context.Background()
	_, body := phoneBody(t, map[string][2]string{}, "a", false)
	e.register(t, body, http.StatusNoContent)
	ana := mustUser(t, e, "ana")
	p := phoneProject(t, e)
	sigue := func(key, state string) {
		t.Helper()
		if err := e.q.SetSubjectSubscription(ctx, store.SetSubjectSubscriptionParams{ProjectID: p.ID, SubjectKind: "proposal", SubjectKey: key, UserID: ana.ID, State: state}); err != nil {
			t.Fatal(err)
		}
	}
	avisa := func(key string) {
		t.Helper()
		if err := e.q.InsertNotice(ctx, store.InsertNoticeParams{RecipientUserID: &ana.ID, ProjectID: p.ID, Kind: "follow_version",
			SubjectKind: "proposal", SubjectKey: key, FromName: "beto", Excerpt: "SECRETO"}); err != nil {
			t.Fatal(err)
		}
	}
	sigue("1", "subscribed")
	avisa("1")
	if e.flush(t) != 1 || len(f.sent) != 1 || !strings.Contains(f.sent[0], "Novedades en lo que sigues") || strings.Contains(f.sent[0], "SECRETO") {
		t.Fatalf("aviso de lo que sigue: %v", f.sent)
	}
	sigue("2", "subscribed")
	avisa("2")
	sigue("2", "muted")
	if e.flush(t) != 0 || len(f.sent) != 1 {
		t.Fatalf("silenciada antes de enviar: %v", f.sent)
	}
	if _, err := e.pl.Exec(ctx, `UPDATE push_devices SET review = false`); err != nil {
		t.Fatal(err)
	}
	sigue("3", "subscribed")
	avisa("3")
	if e.flush(t) != 0 || len(f.sent) != 1 {
		t.Fatalf("con la revisión apagada: %v", f.sent)
	}
}
