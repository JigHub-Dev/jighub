package notify_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/notify"
	"jighub/internal/store"
)

var claveBaja = []byte("clave de prueba")

type correo struct{ to, subject, body, unsubscribe string }

// buzon es un Mailer que guarda lo que sale. Sin ventana, salvo que la prueba la ponga.
func buzon(q store.Querier, out *[]correo) *notify.Mailer {
	return &notify.Mailer{Q: q, Cfg: notify.MailConfig{Addr: "x:25", From: "jighub <j@ejemplo.test>", BaseURL: "https://hub.test", UnsubKey: claveBaja},
		Subject: func(_ context.Context, kind, key string) (string, string) {
			return "el " + kind + " #" + key, "/" + kind + "s/" + key
		},
		Transport: func(to, subject, body, unsubscribe, _ string) error {
			*out = append(*out, correo{to, subject, body, unsubscribe})
			return nil
		}}
}

func conCorreo(t *testing.T, ctx context.Context, q store.Querier, u store.User) string {
	t.Helper()
	email := u.Handle + "@ejemplo.test"
	if err := q.SetUserEmail(ctx, store.SetUserEmailParams{ID: u.ID, Email: &email}); err != nil {
		t.Fatal(err)
	}
	return email
}

// aviso deja un aviso de la conversación, como lo escriben internal/conv y internal/review.
func aviso(t *testing.T, ctx context.Context, q store.Querier, p store.Project, u store.User, kind, key, excerpt string) {
	t.Helper()
	if err := q.InsertNotice(ctx, store.InsertNoticeParams{RecipientUserID: &u.ID, ProjectID: p.ID, Kind: kind,
		SubjectKind: "issue", SubjectKey: key, FromName: "Bea", Excerpt: excerpt}); err != nil {
		t.Fatal(err)
	}
}

func enviar(t *testing.T, ctx context.Context, m *notify.Mailer, want int) {
	t.Helper()
	if n, err := m.Flush(ctx); err != nil || n != want {
		t.Fatalf("correos: %d (%v), quería %d", n, err, want)
	}
}

// Sin tocar ningún ajuste llega lo dirigido a la persona (mención, respuesta, revisión, unión) y nada de lo demás.
func TestSoloLlegaLoDirigidoALaPersona(t *testing.T) {
	ctx, q, _, p, users := setup(t)
	ana := users[1]
	email := conCorreo(t, ctx, q, ana)
	aviso(t, ctx, q, p, ana, "mention", "1", "mira esto @ana")
	aviso(t, ctx, q, p, ana, "reply", "2", "de acuerdo")
	aviso(t, ctx, q, p, ana, "review", "3", "falta una prueba")
	aviso(t, ctx, q, p, ana, "closed", "4", "cerrado ajeno")
	aviso(t, ctx, q, p, ana, "assigned", "5", "asignado")
	hub := notify.New(q, nil, nil)
	for _, ev := range []notify.Event{
		{Project: p, Kind: notify.KindProposal, Targets: []uuid.UUID{ana.ID}, Actor: "bea", Subject: "propuesta #1", Title: "bea unió: #1 arregla el login", Key: "u:1", Mail: notify.CatMerge},
		{Project: p, Kind: notify.KindIncident, Subject: "incidente 1", Title: "Incidente de operación", Key: "i:1"},
		{Project: p, Kind: notify.KindLand, Tx: 9, Actor: "bot", Task: "ajeno", Title: "land ajeno", Key: "l:9"},
	} {
		if _, err := hub.Publish(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	var out []correo
	enviar(t, ctx, buzon(q, &out), 1)
	m := out[0]
	for _, want := range []string{"Bea te mencionó en el issue #1", "Bea te respondió en el issue #2", "Bea dejó un reparo en el issue #3",
		"bea unió: #1 arregla el login", "https://hub.test/equipo/jig/issues/1?de_aviso=1"} {
		if !strings.Contains(m.body, want) {
			t.Errorf("falta %q:\n%s", want, m.body)
		}
	}
	for _, no := range []string{"cerrado ajeno", "asignado", "Incidente de operación", "land ajeno"} {
		if strings.Contains(m.body, no) {
			t.Errorf("sobra %q:\n%s", no, m.body)
		}
	}
	// Asunto y cada entrada nombran organización/proyecto, una sola vez.
	if m.to != email || m.subject != "equipo/jig: 4 avisos para ti" || strings.Count(m.body, "equipo/jig · ") != 4 {
		t.Errorf("a %s, asunto %q:\n%s", m.to, m.subject, m.body)
	}
}

// Los avisos seguidos van en un correo, y entre dos correos a la misma persona pasa al menos la ventana.
func TestLosAvisosSeAgrupan(t *testing.T) {
	ctx, q, _, p, users := setup(t)
	ana := users[1]
	conCorreo(t, ctx, q, ana)
	var out []correo
	m := buzon(q, &out)
	m.Cfg.Window = 10 * time.Minute
	now := time.Now()
	m.Now = func() time.Time { return now }
	aviso(t, ctx, q, p, ana, "mention", "1", "uno")
	aviso(t, ctx, q, p, ana, "reply", "1", "dos")
	enviar(t, ctx, m, 0) // todavía puede llegar más
	now = now.Add(11 * time.Minute)
	enviar(t, ctx, m, 1)
	aviso(t, ctx, q, p, ana, "mention", "2", "tres")
	now = now.Add(time.Minute)
	enviar(t, ctx, m, 0) // acaba de recibir uno
	now = now.Add(10 * time.Minute)
	enviar(t, ctx, m, 1)
	if len(out) != 2 || !strings.Contains(out[0].body, "uno") || !strings.Contains(out[0].body, "dos") || strings.Contains(out[1].body, "uno") {
		t.Fatalf("correos: %+v", out)
	}
}

func TestElTokenDeBajaSoloValeParaLoSuyo(t *testing.T) {
	user := uuid.New()
	token := notify.UnsubscribeToken(claveBaja, user, notify.CatReply)
	if u, c, ok := notify.ParseUnsubscribeToken(claveBaja, token); !ok || u != user || c != notify.CatReply {
		t.Fatalf("ida y vuelta: %v %q %v", u, c, ok)
	}
	other := notify.UnsubscribeToken(claveBaja, uuid.New(), notify.CatReply)
	head, _, _ := strings.Cut(other, ".")
	_, mac, _ := strings.Cut(token, ".")
	for name, bad := range map[string]string{"otra persona con la firma de esta": head + "." + mac, "cortado": token[:len(token)-3], "vacío": "",
		"categoría que no existe": notify.UnsubscribeToken(claveBaja, user, "seguridad")} {
		if _, _, ok := notify.ParseUnsubscribeToken(claveBaja, bad); ok {
			t.Errorf("%s: no debería valer", name)
		}
	}
	if _, _, ok := notify.ParseUnsubscribeToken([]byte("otra clave"), token); ok {
		t.Error("con otra clave no vale")
	}
}

// La baja apaga esa categoría y nada más; el correo lleva el enlace de cada una y la cabecera.
func TestBajaDesdeElCorreo(t *testing.T) {
	ctx, q, _, p, users := setup(t)
	ana := users[1]
	conCorreo(t, ctx, q, ana)
	if err := q.UpsertPrefs(ctx, store.UpsertPrefsParams{UserID: ana.ID, Email: "avisos@ejemplo.test", EmailImmediate: true, Digest: "dia"}); err != nil {
		t.Fatal(err)
	}
	aviso(t, ctx, q, p, ana, "reply", "1", "uno")
	var out []correo
	m := buzon(q, &out)
	enviar(t, ctx, m, 1)
	want := "https://hub.test" + notify.UnsubscribePath + "?t=" + notify.UnsubscribeToken(claveBaja, ana.ID, notify.CatReply)
	if out[0].unsubscribe != want || !strings.Contains(out[0].body, want) {
		t.Fatalf("baja %q:\n%s", out[0].unsubscribe, out[0].body)
	}
	if err := notify.Unsubscribe(ctx, q, ana.ID, notify.CatReply); err != nil {
		t.Fatal(err)
	}
	pr, err := q.GetPrefs(ctx, ana.ID)
	if err != nil || pr.Email != "avisos@ejemplo.test" || !pr.EmailImmediate || pr.Digest != "dia" || len(pr.EmailOffKinds) != 1 {
		t.Fatalf("preferencias: %+v (%v)", pr, err)
	}
	aviso(t, ctx, q, p, ana, "reply", "1", "otra respuesta")
	enviar(t, ctx, m, 0)
	aviso(t, ctx, q, p, ana, "mention", "1", "mención")
	enviar(t, ctx, m, 1)
	if err := notify.Unsubscribe(ctx, q, ana.ID, notify.CatAll); err != nil {
		t.Fatal(err)
	}
	pr, _ = q.GetPrefs(ctx, ana.ID)
	off := append(slices.Clone(notify.PersonalCategories), notify.CatToday) // Hoy se enciende aparte, pero «todo» lo apaga
	if pr.EmailImmediate || pr.Digest != "nunca" || pr.DailySummary || !slices.Equal(slices.Sorted(slices.Values(pr.EmailOffKinds)), slices.Sorted(slices.Values(off))) {
		t.Fatalf("todo apagado: %+v", pr)
	}
}

// Los avisos no gastan lo reservado para altas y recuperación, aunque envíen muchos a la vez.
func TestLosAvisosNoGastanLaReserva(t *testing.T) {
	ctx, q, _, _, _ := setup(t)
	var ok atomic.Int32
	m := &notify.Mailer{Q: q, Cfg: notify.MailConfig{Addr: "x:25", From: "j@ejemplo.test", DailyLimit: 10, Reserve: 4},
		Transport: func(string, string, string, string, string) error { return nil }}
	var wg sync.WaitGroup
	for range 30 {
		wg.Go(func() {
			switch err := m.Deliver(ctx, notify.ClassActivity, "x@ejemplo.test", "a", "b"); {
			case err == nil:
				ok.Add(1)
			case !errors.Is(err, notify.ErrDailyLimit):
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if ok.Load() != 6 {
		t.Fatalf("salieron %d avisos de 6 que caben", ok.Load())
	}
	for i := range 4 {
		if err := m.Deliver(ctx, notify.ClassCodeFirst, "x@ejemplo.test", "a", "b"); err != nil {
			t.Fatalf("la recuperación %d no sale: %v", i, err)
		}
	}
}

// El permiso se mira al enviar: lo encolado antes de perder el acceso no sale, ni al recuperarlo.
func TestElPermisoSeMiraAlEnviar(t *testing.T) {
	ctx, q, org, p, users := setup(t)
	ana := users[1]
	conCorreo(t, ctx, q, ana)
	aviso(t, ctx, q, p, ana, "mention", "1", "secreto")
	if _, err := q.RemoveOrgMember(ctx, store.RemoveOrgMemberParams{OrgID: org.ID, UserID: ana.ID}); err != nil {
		t.Fatal(err)
	}
	var out []correo
	m := buzon(q, &out)
	enviar(t, ctx, m, 0)
	if err := q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: ana.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	enviar(t, ctx, m, 0)
}

// Un título que ya nombra el proyecto no lo repite.
func TestElAsuntoNombraElProyectoUnaVez(t *testing.T) {
	ctx, q, _, p, users := setup(t)
	ana := users[1]
	conCorreo(t, ctx, q, ana)
	hub := notify.New(q, nil, nil)
	if _, err := hub.Publish(ctx, notify.Event{Project: p, Kind: notify.KindProposal, Targets: []uuid.UUID{ana.ID}, Subject: "x",
		Title: "Propuesta unida en equipo/jig", Key: "u:2", Mail: notify.CatMerge}); err != nil {
		t.Fatal(err)
	}
	var out []correo
	enviar(t, ctx, buzon(q, &out), 1)
	if out[0].subject != "Propuesta unida en equipo/jig" || strings.Contains(out[0].body, "equipo/jig · ") {
		t.Fatalf("asunto %q:\n%s", out[0].subject, out[0].body)
	}
}

// El resumen de una tarea sigue abierto después de enviarse: el correo siguiente cuenta solo lo nuevo.
func TestElSegundoCorreoDeUnResumenCuentaSoloLoNuevo(t *testing.T) {
	ctx, q, _, p, users := setup(t)
	ana := users[1]
	conCorreo(t, ctx, q, ana)
	if err := q.UpsertPrefs(ctx, store.UpsertPrefsParams{UserID: ana.ID, Digest: "hora"}); err != nil {
		t.Fatal(err)
	}
	if err := q.SetSubscription(ctx, store.SetSubscriptionParams{UserID: ana.ID, ProjectID: p.ID, Level: "todo"}); err != nil {
		t.Fatal(err)
	}
	hub := notify.New(q, nil, nil)
	var out []correo
	m := buzon(q, &out)
	m.Now = func() time.Time { return time.Now().Add(2 * time.Hour) }
	for i, key := range []string{"l:1", "l:2"} {
		if _, err := hub.Publish(ctx, notify.Event{Project: p, Kind: notify.KindLand, Tx: uint64(i + 1), Actor: "bot", Task: "login", Title: "land", Key: key}); err != nil {
			t.Fatal(err)
		}
		enviar(t, ctx, m, 1)
	}
	if !strings.Contains(out[1].body, "1 land de la tarea «login»") || strings.Contains(out[1].body+out[1].subject, "2 lands") {
		t.Fatalf("el segundo correo repite lo anterior: %q\n%s", out[1].subject, out[1].body)
	}
}

// Lo que un resumen suma mientras sale su correo no se da por enviado: va en el siguiente, sin repetir lo ya contado.
func TestLoSumadoMientrasSaleElCorreoSeEnviaDespues(t *testing.T) {
	ctx, q, _, p, users := setup(t)
	ana := users[1]
	conCorreo(t, ctx, q, ana)
	if err := q.UpsertPrefs(ctx, store.UpsertPrefsParams{UserID: ana.ID, Digest: "dia"}); err != nil {
		t.Fatal(err)
	}
	if err := q.SetSubscription(ctx, store.SetSubscriptionParams{UserID: ana.ID, ProjectID: p.ID, Level: "todo"}); err != nil {
		t.Fatal(err)
	}
	hub := notify.New(q, nil, nil)
	land := func(key string, tx uint64) {
		t.Helper()
		if _, err := hub.Publish(ctx, notify.Event{Project: p, Kind: notify.KindLand, Tx: tx, Actor: "bot", Task: "login", Title: "land", Key: key}); err != nil {
			t.Fatal(err)
		}
	}
	land("l:1", 1)
	var out []correo
	m := buzon(q, &out)
	now := time.Now().Add(25 * time.Hour)
	m.Now = func() time.Time { return now }
	send := m.Transport
	m.Transport = func(to, subject, body, unsubscribe, hilo string) error {
		if len(out) == 0 {
			land("l:2", 2) // entra mientras sale el primer correo
		}
		return send(to, subject, body, unsubscribe, hilo)
	}
	enviar(t, ctx, m, 1)
	now = now.Add(25 * time.Hour)
	enviar(t, ctx, m, 1)
	enviar(t, ctx, m, 0)
	if !strings.Contains(out[1].body, "1 land de la tarea «login»") {
		t.Fatalf("el segundo correo cuenta solo lo nuevo:\n%s", out[1].body)
	}
}
