package notify_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/notify"
	"jighub/internal/store"
)

// sigue deja a u con ese estado en el issue key.
func sigue(t *testing.T, ctx context.Context, q store.Querier, p store.Project, u store.User, key, state string) {
	t.Helper()
	if err := q.SetSubjectSubscription(ctx, store.SetSubjectSubscriptionParams{ProjectID: p.ID, SubjectKind: "issue", SubjectKey: key, UserID: u.ID, State: state}); err != nil {
		t.Fatal(err)
	}
}

// Lo de algo que la persona sigue sale por correo, salvo que ya no lo siga al enviar.
func TestLoQueSigueSaleSiLoSigueTodavia(t *testing.T) {
	ctx, q, _, p, users := setup(t)
	ana := users[1]
	conCorreo(t, ctx, q, ana)
	for _, key := range []string{"1", "2", "3", "4"} {
		sigue(t, ctx, q, p, ana, key, "subscribed")
	}
	aviso(t, ctx, q, p, ana, "follow_comment", "1", "de acuerdo")
	aviso(t, ctx, q, p, ana, "follow_merged", "2", "Cambia el README")
	aviso(t, ctx, q, p, ana, "follow_version", "3", "Silenciada después")
	aviso(t, ctx, q, p, ana, "follow_closed", "4", "Dejada de seguir")
	sigue(t, ctx, q, p, ana, "3", "muted")
	if _, err := q.ClearSubjectSubscription(ctx, store.ClearSubjectSubscriptionParams{ProjectID: p.ID, SubjectKind: "issue", SubjectKey: "4", UserID: ana.ID}); err != nil {
		t.Fatal(err)
	}
	var out []correo
	enviar(t, ctx, buzon(q, &out), 1)
	for _, want := range []string{"Bea comentó en el issue #1", "Bea unió el issue #2"} {
		if !strings.Contains(out[0].body, want) {
			t.Errorf("falta %q:\n%s", want, out[0].body)
		}
	}
	for _, no := range []string{"Silenciada después", "Dejada de seguir"} {
		if strings.Contains(out[0].body, no) {
			t.Errorf("sobra %q:\n%s", no, out[0].body)
		}
	}
}

// Con su interruptor apagado no sale ninguno.
func TestLoQueSigueRespetaLoApagado(t *testing.T) {
	ctx, q, _, p, users := setup(t)
	ana := users[1]
	email := conCorreo(t, ctx, q, ana)
	if err := q.UpsertPrefs(ctx, store.UpsertPrefsParams{UserID: ana.ID, Email: email, Digest: "nunca", EmailOffKinds: []string{notify.CatFollow}}); err != nil {
		t.Fatal(err)
	}
	for i, kind := range []string{"follow_comment", "follow_version", "follow_merged", "follow_closed", "follow_approved", "follow_changes"} {
		key := string(rune('1' + i))
		sigue(t, ctx, q, p, ana, key, "subscribed")
		aviso(t, ctx, q, p, ana, kind, key, "no debe salir")
	}
	var out []correo
	enviar(t, ctx, buzon(q, &out), 0)
}

// Darse de baja desde un correo de seguimiento apaga eso y deja las respuestas.
func TestBajaDeSeguimientoNoApagaLasRespuestas(t *testing.T) {
	ctx, q, _, p, users := setup(t)
	ana := users[1]
	conCorreo(t, ctx, q, ana)
	sigue(t, ctx, q, p, ana, "1", "subscribed")
	aviso(t, ctx, q, p, ana, "follow_comment", "1", "primero")
	var out []correo
	enviar(t, ctx, buzon(q, &out), 1)
	link := "https://hub.test" + notify.UnsubscribePath + "?t=" + notify.UnsubscribeToken(claveBaja, ana.ID, notify.CatFollow)
	if out[0].unsubscribe != link || !strings.Contains(out[0].body, "Te llega porque hubo novedades en algo que sigues.") {
		t.Fatalf("correo de seguimiento: %q\n%s", out[0].unsubscribe, out[0].body)
	}
	if err := notify.Unsubscribe(ctx, q, ana.ID, notify.CatFollow); err != nil {
		t.Fatal(err)
	}
	sigue(t, ctx, q, p, ana, "2", "subscribed")
	aviso(t, ctx, q, p, ana, "follow_merged", "2", "Ya no sale")
	aviso(t, ctx, q, p, ana, "reply", "3", "Esta sí")
	out = nil
	enviar(t, ctx, buzon(q, &out), 1)
	if !strings.Contains(out[0].body, "Esta sí") || strings.Contains(out[0].body, "Ya no sale") {
		t.Fatalf("tras la baja:\n%s", out[0].body)
	}
}

// «Todos» apaga también el seguimiento.
func TestBajaDeTodoApagaElSeguimiento(t *testing.T) {
	ctx, q, _, p, users := setup(t)
	ana := users[1]
	conCorreo(t, ctx, q, ana)
	if err := notify.Unsubscribe(ctx, q, ana.ID, notify.CatAll); err != nil {
		t.Fatal(err)
	}
	sigue(t, ctx, q, p, ana, "1", "subscribed")
	aviso(t, ctx, q, p, ana, "follow_comment", "1", "no sale")
	var out []correo
	enviar(t, ctx, buzon(q, &out), 0)
}
