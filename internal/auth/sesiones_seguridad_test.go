package auth_test

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"jighub/internal/auth"
	"jighub/internal/store"
)

func (a *acct) alive(t *testing.T, token string) bool {
	t.Helper()
	_, err := a.s.UserFor(context.Background(), token)
	return err == nil
}

func (a *acct) sql(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, err := a.pool.Exec(context.Background(), query, args...); err != nil {
		t.Fatal(err)
	}
}

func TestConfirmarCambiaElToken(t *testing.T) {
	a := newAcct(t)
	ctx := context.Background()
	ana := a.person(t, "ana")
	old := a.session(t, ana, uaFirefoxWin, "203.0.113.5")
	next, err := a.s.Confirm(ctx, ana, old, auth.ProofTOTP, "203.0.113.5")
	if err != nil || next == "" || next == old {
		t.Fatalf("token nuevo: %v", err)
	}
	if a.alive(t, old) || !a.alive(t, next) {
		t.Fatal("tras confirmar solo vale el token nuevo")
	}
	list, err := a.s.ListSessions(ctx, ana.ID, next)
	if err != nil || len(list) != 1 || !list[0].Current {
		t.Fatalf("es la misma sesión: %v %+v", err, list)
	}
	if _, err := a.s.Confirm(ctx, ana, old, auth.ProofTOTP, "203.0.113.5"); err == nil {
		t.Fatal("el token viejo no confirma nada")
	}
}

func TestRecuperarCierraLasDemasSesiones(t *testing.T) {
	a := newAcct(t)
	ctx := context.Background()
	ana := a.person(t, "ana")
	one := a.session(t, ana, uaFirefoxWin, "203.0.113.5")
	two := a.session(t, ana, uaSafariIOS, "198.51.100.7")
	if !a.alive(t, one) || !a.alive(t, two) {
		t.Fatal("entrar normal no cierra nada")
	}
	link, err := a.s.RecoveryLink(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	_, recovered, _, err := a.s.UseRecovery(ctx, strings.TrimPrefix(link, base+"/recuperar?t="), auth.Client{UserAgent: uaChromeMac, IP: "192.0.2.1"})
	if err != nil {
		t.Fatal(err)
	}
	if a.alive(t, one) || a.alive(t, two) || !a.alive(t, recovered) {
		t.Fatal("recuperar deja solo la sesión nueva")
	}
}

func TestSesionSinUsoCaduca(t *testing.T) {
	a := newAcct(t)
	ctx := context.Background()
	ana := a.person(t, "ana")
	used := a.session(t, ana, uaFirefoxWin, "203.0.113.5")
	idle := a.session(t, ana, uaSafariIOS, "198.51.100.7")
	a.sql(t, `UPDATE sessions SET last_seen_at = now() - interval '13 days'`)
	a.s.Touch(ctx, used, "203.0.113.5")
	if !a.alive(t, idle) {
		t.Fatal("13 días sin uso todavía vale")
	}
	a.sql(t, `UPDATE sessions SET last_seen_at = last_seen_at - interval '2 days'`)
	if !a.alive(t, used) || a.alive(t, idle) {
		t.Fatal("solo vive la que se usó")
	}
	list, err := a.s.ListSessions(ctx, ana.ID, used)
	if err != nil || len(list) != 1 || !list[0].Current {
		t.Fatalf("las muertas no salen como abiertas: %v %+v", err, list)
	}
	if _, err := a.s.Confirm(ctx, ana, idle, auth.ProofTOTP, "ip"); err == nil {
		t.Fatal("una sesión caducada no se confirma")
	}
	a.s.Purge(ctx)
	var n int
	if err := a.pool.QueryRow(ctx, `SELECT count(*) FROM sessions`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("la limpieza se lleva las muertas: %d %v", n, err)
	}
}

func TestUnaCuentaDesactivadaNoAbreSesion(t *testing.T) {
	a := newAcct(t)
	ctx := context.Background()
	ana := a.person(t, "ana")
	if err := a.q.SetUserDisabled(ctx, store.SetUserDisabledParams{ID: ana.ID, DisabledAt: nowTS()}); err != nil {
		t.Fatal(err)
	}
	tok, err := a.s.NewSession(ctx, ana.ID, auth.Client{UserAgent: uaFirefoxWin, IP: "203.0.113.5", Proof: auth.ProofPasskey})
	if !errors.Is(err, auth.ErrAccountDisabled) || tok != "" {
		t.Fatalf("desactivada: %v", err)
	}
	var n int
	if err := a.pool.QueryRow(ctx, `SELECT count(*) FROM sessions`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("no queda sesión guardada: %d %v", n, err)
	}
}

func TestPedirOtroCodigoNoAnulaElVivo(t *testing.T) {
	a := newAcct(t)
	ctx := context.Background()
	ana := a.person(t, "ana")
	const email = "ana@example.com"
	if err := a.q.AddAccountEmail(ctx, store.AddAccountEmailParams{Email: email, UserID: ana.ID}); err != nil {
		t.Fatal(err)
	}
	ask := func(ip string) (id [16]byte, code string) {
		t.Helper()
		got, mail, err := a.s.StartEmailCode(ctx, auth.EmailRequest{Purpose: auth.CodeRecover, Email: email, IP: ip, BaseURL: base})
		if err != nil || mail == nil {
			t.Fatalf("código: %v", err)
		}
		return got, regexp.MustCompile(`\b\d{6}\b`).FindString(mail.Body)
	}
	mine, code := ask("203.0.113.5")
	other, _ := ask("198.51.100.7") // otra persona pide otro para la misma dirección
	if err := a.s.CheckEmailCode(ctx, mine, auth.CodeRecover, code, "203.0.113.5"); err != nil {
		t.Fatalf("el primero sigue vivo: %v", err)
	}
	ask("192.0.2.1")
	if _, verified, err := a.s.PendingEmail(ctx, mine, auth.CodeRecover); err != nil || !verified {
		t.Fatalf("el ya escrito también: %v %v", verified, err)
	}
	if _, err := a.s.SpendRecoveryCode(ctx, mine, ana.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := a.s.PendingEmail(ctx, other, auth.CodeRecover); err == nil {
		t.Fatal("usado uno, los demás mueren")
	}
	var n int
	if err := a.pool.QueryRow(ctx, `SELECT count(*) FROM email_codes`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("no quedan códigos: %d %v", n, err)
	}
}

func TestConfirmarConPasskeyCambiaElToken(t *testing.T) {
	a := newAcct(t)
	ctx := context.Background()
	ana := a.person(t, "ana")
	dev := newAuthenticator(t)
	cer, creation, err := a.s.BeginAddPasskey(ctx, ana.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.s.FinishAddPasskey(ctx, cer, ana.ID, "llave", "ip", dev.create(t, creation.Response.Challenge.String())); err != nil {
		t.Fatal(err)
	}
	old := a.session(t, ana, uaFirefoxWin, "203.0.113.5")
	cer, assertion, err := a.s.BeginConfirmPasskey(ctx, ana.ID, old)
	if err != nil {
		t.Fatal(err)
	}
	next, err := a.s.FinishConfirmPasskey(ctx, cer, ana, old, "ip", dev.get(t, assertion.Response.Challenge.String(), ana.ID[:], false))
	if err != nil || a.alive(t, old) || !a.alive(t, next) {
		t.Fatalf("la passkey confirma y cambia el token: %v", err)
	}
	if ok, err := a.s.Confirmed(ctx, ana.ID, next); err != nil || !ok {
		t.Fatalf("confirmada: %v %v", ok, err)
	}
}

// Quien sabe el correo gasta el tope de la dirección, pero en el buzón queda un enlace que entra desde cualquier red.
func TestGastarLosCodigosNoDejaFueraALaCuenta(t *testing.T) {
	a := newAcct(t)
	ctx := context.Background()
	ana := a.person(t, "ana")
	const email = "ana@example.com"
	if err := a.q.AddAccountEmail(ctx, store.AddAccountEmailParams{Email: email, UserID: ana.ID}); err != nil {
		t.Fatal(err)
	}
	ask := func(ip string) (*auth.Mail, error) {
		_, mail, err := a.s.StartEmailCode(ctx, auth.EmailRequest{Purpose: auth.CodeRecover, Email: email, IP: ip, BaseURL: base})
		return mail, err
	}
	var link string
	for range 3 {
		mail, err := ask("198.51.100.1")
		if err != nil || mail == nil {
			t.Fatalf("código: %v", err)
		}
		link = regexp.MustCompile(`/recuperar\?t=(\S+)`).FindStringSubmatch(mail.Body)[1]
	}
	if _, err := ask("192.0.2.200"); !errors.Is(err, auth.ErrThrottled) {
		t.Fatalf("el tope de la dirección es el mismo desde cualquier red: %v", err)
	}
	id, err := a.s.UseMailLink(ctx, link, "192.0.2.200")
	if err != nil {
		t.Fatalf("el enlace entra: %v", err)
	}
	if _, err := a.s.UseMailLink(ctx, link, "192.0.2.200"); !errors.Is(err, auth.ErrCodeExpired) {
		t.Fatalf("una sola vez: %v", err)
	}
	if _, err := a.s.SpendRecoveryCode(ctx, id, ana.ID); err != nil {
		t.Fatal(err)
	}
}

// Con cuenta o sin ella, pedir recuperar devuelve algo que gasta el mismo cupo y deja las mismas filas.
func TestRecuperarSinCuentaGastaIgual(t *testing.T) {
	a := newAcct(t)
	ctx := context.Background()
	_, mail, err := a.s.StartEmailCode(ctx, auth.EmailRequest{Purpose: auth.CodeRecover, Email: "nadie@example.com", IP: "192.0.2.9", BaseURL: base})
	if err != nil || mail == nil || !mail.Silent || !mail.First || mail.To != "" || mail.Body != "" {
		t.Fatalf("%+v %v", mail, err)
	}
	var n int
	if err := a.pool.QueryRow(ctx, `SELECT count(*) FROM email_codes`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("código y enlace: %d %v", n, err)
	}
}

// Pedir para variantes sin cuenta (ana+1@) no gasta los envíos de la dirección que sí la tiene.
func TestVariantesNoGastanLosCodigosDeLaCuenta(t *testing.T) {
	a := newAcct(t)
	ctx := context.Background()
	ana := a.person(t, "ana")
	if err := a.q.AddAccountEmail(ctx, store.AddAccountEmailParams{Email: "ana@example.com", UserID: ana.ID}); err != nil {
		t.Fatal(err)
	}
	ask := func(email, ip string) (*auth.Mail, error) {
		_, mail, err := a.s.StartEmailCode(ctx, auth.EmailRequest{Purpose: auth.CodeRecover, Email: email, IP: ip, BaseURL: base})
		return mail, err
	}
	for i := range 8 {
		if _, err := ask(fmt.Sprintf("ana+%d@example.com", i), fmt.Sprintf("198.51.%d.1", i)); err != nil {
			t.Fatal(err)
		}
	}
	if mail, err := ask("ana@example.com", "203.0.113.5"); err != nil || mail == nil || mail.Silent || !mail.First {
		t.Fatalf("a Ana le llega: %+v %v", mail, err)
	}
}

// El secreto del enlace es largo y la base solo guarda su huella.
func TestElEnlaceNoSeSacaDeLaBase(t *testing.T) {
	a := newAcct(t)
	ctx := context.Background()
	ana := a.person(t, "ana")
	if err := a.q.AddAccountEmail(ctx, store.AddAccountEmailParams{Email: "ana@example.com", UserID: ana.ID}); err != nil {
		t.Fatal(err)
	}
	_, mail, err := a.s.StartEmailCode(ctx, auth.EmailRequest{Purpose: auth.CodeRecover, Email: "ana@example.com", IP: "203.0.113.5", BaseURL: base})
	if err != nil || mail == nil {
		t.Fatalf("código: %v", err)
	}
	m := regexp.MustCompile(`t=(correo\.[0-9a-f-]{36}\.(\d{39}))$`).FindStringSubmatch(mail.Body)
	if m == nil {
		t.Fatalf("enlace sin secreto largo: %s", mail.Body)
	}
	var n int
	if err := a.pool.QueryRow(ctx, `SELECT count(*) FROM email_codes WHERE position(convert_to($1, 'UTF8') IN code_hash) > 0`, m[2]).Scan(&n); err != nil || n != 0 {
		t.Fatalf("el secreto está en claro: %d %v", n, err)
	}
	if got, err := a.s.MailLinkAccounts(ctx, m[1]); err != nil || len(got) != 1 || got[0] != "@ana" {
		t.Fatalf("de quién es: %v %v", got, err)
	}
	if got, _ := a.s.MailLinkAccounts(ctx, m[1][:len(m[1])-39]+"123456"); len(got) != 0 {
		t.Fatalf("sin el secreto no dice nada: %v", got)
	}
}
