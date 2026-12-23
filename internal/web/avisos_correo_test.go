package web_test

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"

	"jighub/internal/notify"
	"jighub/internal/secret"
	"jighub/internal/store"
)

type sentMail struct{ to, subject, body string }

// flushMail vacía la cola de correo con un envío falso y devuelve lo que habría salido.
func flushMail(t *testing.T, e *env) []sentMail {
	t.Helper()
	var out []sentMail
	m := &notify.Mailer{Q: e.q, Cfg: notify.MailConfig{Addr: "x:25", From: "jighub <j@ejemplo.test>", BaseURL: origin, UnsubKey: []byte("clave de prueba")}, Transport: func(to, subject, body, _, _ string) error {
		out = append(out, sentMail{to, subject, body})
		return nil
	}}
	m.Resummarize = e.srv.RebuildSummary
	if _, err := m.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	return out
}

func recipients(list []sentMail) []string {
	var to []string
	for _, m := range list {
		to = append(to, m.to)
	}
	slices.Sort(to)
	return to
}

func noticeEmailOf(t *testing.T, e *env, u store.User) string {
	t.Helper()
	pr, err := e.q.GetPrefs(context.Background(), u.ID)
	if err != nil {
		t.Fatal(err)
	}
	return pr.Email
}

var confirmLinkRe = regexp.MustCompile(`/ajustes/avisos/confirmar\?t=([0-9A-Za-z]+)`)

func TestNoticeEmailChangesOnlyAfterConfirmingAndTellsBothAddresses(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.srv.SetMail(true)
	e.login(t)
	ana, err := e.q.GetUserByHandle(ctx, "ana")
	if err != nil {
		t.Fatal(err)
	}
	account := "ana@cuenta.test"
	if err := e.q.SetUserEmail(ctx, store.SetUserEmailParams{ID: ana.ID, Email: &account}); err != nil {
		t.Fatal(err)
	}
	save := func(email string) {
		t.Helper()
		if w := e.cpost(t, "/ajustes/avisos", url.Values{"email": {email}, "inmediato": {"on"}, "resumen": {"dia"}}); w.Code != http.StatusSeeOther {
			t.Fatalf("guardar %q: %d", email, w.Code)
		}
	}
	// La verificada de la cuenta ya está probada: rige enseguida, sin correo aparte (es la de la cuenta).
	save(account)
	if got := noticeEmailOf(t, e, ana); got != account {
		t.Fatalf("dirección: %q", got)
	}
	flushMail(t, e)

	save("nueva@otra.test")
	if got := noticeEmailOf(t, e, ana); got != account {
		t.Fatalf("no cambia sin confirmar: %q", got)
	}
	mails := flushMail(t, e)
	if got := recipients(mails); !slices.Equal(got, []string{account, "nueva@otra.test"}) {
		t.Fatalf("avisados al pedir: %v", got)
	}
	var token string
	for _, m := range mails {
		if found := confirmLinkRe.FindStringSubmatch(m.body); found != nil {
			if m.to != "nueva@otra.test" {
				t.Fatalf("el enlace solo va a la dirección nueva, no a %s", m.to)
			}
			token = found[1]
		}
	}
	if token == "" {
		t.Fatalf("falta el enlace: %v", mails)
	}
	if countRows(t, e, "SELECT count(*) FROM email_confirmations WHERE token_hash = $1", secret.Hash(token)) != 1 {
		t.Fatal("en la base va el SHA-256 del enlace")
	}
	// Repetir la misma petición no manda otro enlace ni otro aviso.
	save("nueva@otra.test")
	if again := flushMail(t, e); len(again) != 0 {
		t.Fatalf("repetido: %v", again)
	}
	// Abrir el enlace no lo gasta; el botón sí, y una sola vez.
	for range 2 {
		expect(t, e.get(t, "/ajustes/avisos/confirmar?t="+token), http.StatusOK, "nueva@otra.test", "Usar esta dirección")
	}
	if w := e.cpost(t, "/ajustes/avisos/confirmar", url.Values{"t": {token}}); w.Code != http.StatusSeeOther {
		t.Fatalf("confirmar: %d", w.Code)
	}
	if got := noticeEmailOf(t, e, ana); got != "nueva@otra.test" {
		t.Fatalf("tras confirmar: %q", got)
	}
	if got := recipients(flushMail(t, e)); !slices.Equal(got, []string{account, "nueva@otra.test"}) {
		t.Fatalf("avisados al cambiar: %v", got)
	}
	if w := e.get(t, "/ajustes/avisos/confirmar?t="+token); w.Code != http.StatusSeeOther {
		t.Fatalf("el enlace es de un solo uso: %d", w.Code)
	}
}

func TestNoticeEmailLinkExpiresCancelsAndNeedsOutgoingMail(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.login(t)
	ana, err := e.q.GetUserByHandle(ctx, "ana")
	if err != nil {
		t.Fatal(err)
	}
	form := url.Values{"email": {"nueva@otra.test"}, "resumen": {"dia"}}
	e.cpost(t, "/ajustes/avisos", form) // sin correo saliente no hay cómo confirmar
	if got := noticeEmailOf(t, e, ana); got != "" {
		t.Fatalf("sin correo no cambia: %q", got)
	}
	if countRows(t, e, "SELECT count(*) FROM email_confirmations") != 0 {
		t.Fatal("sin correo no queda nada pendiente")
	}

	e.srv.SetMail(true)
	e.cpost(t, "/ajustes/avisos", form)
	expect(t, e.get(t, "/ajustes/avisos"), http.StatusOK, "Dirección sin confirmar", "nueva@otra.test")
	link := func() string {
		t.Helper()
		for _, m := range flushMail(t, e) {
			if found := confirmLinkRe.FindStringSubmatch(m.body); found != nil {
				return found[1]
			}
		}
		t.Fatal("falta el enlace")
		return ""
	}
	old := link()
	if _, err := e.pl.Exec(ctx, "UPDATE email_confirmations SET expires_at = now() - interval '1 minute'"); err != nil {
		t.Fatal(err)
	}
	e.cpost(t, "/ajustes/avisos/confirmar", url.Values{"t": {old}})
	if got := noticeEmailOf(t, e, ana); got != "" {
		t.Fatalf("un enlace vencido no vale: %q", got)
	}

	e.cpost(t, "/ajustes/avisos", form)
	fresh := link()
	e.cpost(t, "/ajustes/avisos/cancelar-correo", url.Values{})
	e.cpost(t, "/ajustes/avisos/confirmar", url.Values{"t": {fresh}})
	if got := noticeEmailOf(t, e, ana); got != "" {
		t.Fatalf("un cambio cancelado no vale: %q", got)
	}
}

func TestRecoveryLinkAndUnlinkingAreSecurityNotices(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.login(t) // entra con un enlace de recuperación
	ana, err := e.q.GetUserByHandle(ctx, "ana")
	if err != nil {
		t.Fatal(err)
	}
	var first store.Identity
	for i, provider := range []string{"github", "google"} {
		id, err := e.q.CreateIdentity(ctx, store.CreateIdentityParams{UserID: ana.ID, Provider: provider, Subject: "s-" + provider, Login: "ana"})
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = id
		}
	}
	if err := e.service.RemoveIdentity(ctx, ana.ID, first.ID, "203.0.113.7"); err != nil {
		t.Fatal(err)
	}
	if _, err := notify.New(e.q, nil, nil).PublishSecurity(ctx); err != nil {
		t.Fatal(err)
	}
	page := expect(t, e.get(t, "/para-mirar"), http.StatusOK, "Entraron a tu cuenta con un enlace de recuperación", "Se desvinculó una forma de entrar")
	if !strings.Contains(page, "GitHub") {
		t.Error("el aviso dice qué proveedor se quitó")
	}
}
