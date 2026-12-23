package auth_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/auth"
	"jighub/internal/store"
)

const (
	uaFirefoxWin = "Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:132.0) Gecko/20100101 Firefox/132.0"
	uaSafariIOS  = "Mozilla/5.0 (iPhone; CPU iPhone OS 17_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.5 Mobile/15E148 Safari/604.1"
	uaChromeMac  = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
)

func (a *acct) person(t *testing.T, handle string) store.User {
	t.Helper()
	u, err := a.q.CreateUser(context.Background(), store.CreateUserParams{Handle: handle, DisplayName: handle})
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func (a *acct) session(t *testing.T, u store.User, ua, ip string) string {
	t.Helper()
	tok, err := a.s.NewSession(context.Background(), u.ID, auth.Client{UserAgent: ua, IP: ip})
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func (a *acct) auditCount(t *testing.T, user uuid.UUID, action string) int {
	t.Helper()
	var n int
	if err := a.pool.QueryRow(context.Background(), `SELECT count(*) FROM audit_events WHERE actor_id = $1 AND action = $2`, user, action).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func sessionOf(t *testing.T, list []auth.SessionInfo, device string) auth.SessionInfo {
	t.Helper()
	for _, s := range list {
		if s.Device == device {
			return s
		}
	}
	t.Fatalf("no hay una sesión de %q en %+v", device, list)
	return auth.SessionInfo{}
}

func TestListarYRevocarSesiones(t *testing.T) {
	a := newAcct(t)
	ctx := context.Background()
	ana := a.person(t, "ana")
	t1 := a.session(t, ana, uaFirefoxWin, "203.0.113.5")
	t2 := a.session(t, ana, uaSafariIOS, "198.51.100.7")

	list, err := a.s.ListSessions(ctx, ana.ID, t1)
	if err != nil || len(list) != 2 {
		t.Fatalf("dos sesiones activas: %v %+v", err, list)
	}
	if !list[0].Current || list[1].Current {
		t.Fatalf("la sesión actual va primera y marcada: %+v", list)
	}
	first := sessionOf(t, list, "Firefox 132 en Windows")
	if first.IP != "203.0.113.5" || first.LastIP != "203.0.113.5" || first.Created.IsZero() {
		t.Errorf("la sesión recuerda su IP y su fecha: %+v", first)
	}
	phone := sessionOf(t, list, "Safari 17 en iOS")

	// Revocar otra sesión propia la cierra de verdad y se audita.
	wasCurrent, err := a.s.RevokeSession(ctx, ana.ID, phone.ID, t1, "203.0.113.5")
	if err != nil || wasCurrent {
		t.Fatalf("revocar la del móvil: %v %v", err, wasCurrent)
	}
	if _, err := a.s.UserFor(ctx, t2); err == nil {
		t.Fatal("la sesión revocada ya no vale")
	}
	if n := a.auditCount(t, ana.ID, "auth.session.revoked"); n != 1 {
		t.Fatalf("revocar se audita: %d", n)
	}
	if _, err := a.s.RevokeSession(ctx, ana.ID, phone.ID, t1, ""); !errors.Is(err, auth.ErrSessionNotFound) {
		t.Fatalf("revocar dos veces: %v", err)
	}

	// Cerrar la propia sesión avisa a quien llama para que borre su cookie.
	if wasCurrent, err := a.s.RevokeSession(ctx, ana.ID, first.ID, t1, ""); err != nil || !wasCurrent {
		t.Fatalf("revocar la propia: %v %v", err, wasCurrent)
	}
	if _, err := a.s.UserFor(ctx, t1); err == nil {
		t.Fatal("la propia sesión ya no vale")
	}
}

func TestNoSePuedeRevocarLaSesionDeOtraPersona(t *testing.T) {
	a := newAcct(t)
	ctx := context.Background()
	ana, beto := a.person(t, "ana"), a.person(t, "beto")
	ta := a.session(t, ana, uaFirefoxWin, "203.0.113.5")
	tb := a.session(t, beto, uaChromeMac, "198.51.100.7")
	betoSessions, _ := a.s.ListSessions(ctx, beto.ID, tb)
	if len(betoSessions) != 1 {
		t.Fatalf("sesiones de Beto: %+v", betoSessions)
	}
	if _, err := a.s.RevokeSession(ctx, ana.ID, betoSessions[0].ID, ta, ""); !errors.Is(err, auth.ErrSessionNotFound) {
		t.Fatalf("Ana no puede cerrar la sesión de Beto: %v", err)
	}
	if _, err := a.s.UserFor(ctx, tb); err != nil {
		t.Fatal("la sesión de Beto sigue viva")
	}
	if n := a.auditCount(t, ana.ID, "auth.session.revoked"); n != 0 {
		t.Fatalf("un intento fallido no es una revocación: %d", n)
	}
	// «Cerrar las demás» solo toca las de la propia cuenta.
	if out, err := a.s.SecureAccount(ctx, ana.ID, auth.Securing{Current: ta}); err != nil || out.Sessions != 0 {
		t.Fatalf("Ana no tiene otras sesiones: %d %v", out.Sessions, err)
	}
	if _, err := a.s.UserFor(ctx, tb); err != nil {
		t.Fatal("la sesión de Beto sigue viva tras «cerrar las demás» de Ana")
	}
}

func TestCerrarLasDemasSesiones(t *testing.T) {
	a := newAcct(t)
	ctx := context.Background()
	ana := a.person(t, "ana")
	t1 := a.session(t, ana, uaFirefoxWin, "203.0.113.5")
	t2 := a.session(t, ana, uaSafariIOS, "198.51.100.7")
	t3 := a.session(t, ana, uaChromeMac, "192.0.2.9")
	out, err := a.s.SecureAccount(ctx, ana.ID, auth.Securing{Current: t2, IP: "203.0.113.5"})
	if err != nil || out.Sessions != 2 {
		t.Fatalf("cierra dos: %d %v", out.Sessions, err)
	}
	for tok, want := range map[string]bool{t1: false, t2: true, t3: false} {
		if _, err := a.s.UserFor(ctx, tok); (err == nil) != want {
			t.Errorf("sesión viva = %v, se esperaba %v", err == nil, want)
		}
	}
	if c := a.auditCount(t, ana.ID, "auth.session.revoked_others"); c != 1 {
		t.Fatalf("se audita una vez: %d", c)
	}
}

func TestSesionVencidaNoSeListaNiVale(t *testing.T) {
	a := newAcct(t)
	ctx := context.Background()
	ana := a.person(t, "ana")
	t1 := a.session(t, ana, uaFirefoxWin, "203.0.113.5")
	t2 := a.session(t, ana, uaSafariIOS, "198.51.100.7")
	if _, err := a.pool.Exec(ctx, `UPDATE sessions SET expires_at = now() - interval '1 hour' WHERE user_agent = $1`, uaSafariIOS); err != nil {
		t.Fatal(err)
	}
	list, err := a.s.ListSessions(ctx, ana.ID, t1)
	if err != nil || len(list) != 1 || !list[0].Current {
		t.Fatalf("solo la vigente: %v %+v", err, list)
	}
	if _, err := a.s.UserFor(ctx, t2); err == nil {
		t.Fatal("una sesión vencida no vale")
	}
}

func TestUnaCuentaDesactivadaNoConservaSesion(t *testing.T) {
	a := newAcct(t)
	ctx := context.Background()
	ana := a.person(t, "ana")
	tok := a.session(t, ana, uaFirefoxWin, "203.0.113.5")
	if _, err := a.s.UserFor(ctx, tok); err != nil {
		t.Fatal(err)
	}
	if err := a.q.SetUserDisabled(ctx, store.SetUserDisabledParams{ID: ana.ID, DisabledAt: nowTS()}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.s.UserFor(ctx, tok); err == nil {
		t.Fatal("la sesión de una cuenta desactivada no vale")
	}
}

func TestAvisoDeAccesoNuevo(t *testing.T) {
	a := newAcct(t)
	ctx := context.Background()
	ana := a.person(t, "ana")

	// La primera sesión de una cuenta nunca avisa.
	t1 := a.session(t, ana, uaFirefoxWin, "203.0.113.5")
	if n := a.auditCount(t, ana.ID, "auth.login.new_device"); n != 0 {
		t.Fatalf("el primer acceso no avisa: %d", n)
	}
	if al, err := a.s.PendingAlerts(ctx, ana.ID, t1); err != nil || len(al) != 0 {
		t.Fatalf("sin avisos: %v %+v", err, al)
	}

	// Otra vez el mismo navegador, con otra versión y otra IP de la misma red: es el mismo dispositivo.
	a.session(t, ana, uaFirefoxWin, "203.0.113.200")
	if n := a.auditCount(t, ana.ID, "auth.login.new_device"); n != 0 {
		t.Fatalf("un dispositivo conocido no avisa: %d", n)
	}

	// Un dispositivo que la cuenta no conocía: se audita y deja un aviso para las demás sesiones.
	t3 := a.session(t, ana, uaSafariIOS, "198.51.100.7")
	if n := a.auditCount(t, ana.ID, "auth.login.new_device"); n != 1 {
		t.Fatalf("un dispositivo nuevo se audita: %d", n)
	}
	var ip, device string
	if err := a.pool.QueryRow(ctx, `SELECT ip, detail->>'dispositivo' FROM audit_events WHERE action = 'auth.login.new_device' AND actor_id = $1`, ana.ID).Scan(&ip, &device); err != nil || ip != "198.51.100.7" || device != "Safari 17 en iOS" {
		t.Fatalf("el evento lleva IP y dispositivo: %q %q %v", ip, device, err)
	}
	al, err := a.s.PendingAlerts(ctx, ana.ID, t1)
	if err != nil || len(al) != 1 || al[0].Device != "Safari 17 en iOS" || al[0].IP != "198.51.100.7" {
		t.Fatalf("la sesión anterior ve el aviso: %v %+v", err, al)
	}
	if al, _ := a.s.PendingAlerts(ctx, ana.ID, t3); len(al) != 0 {
		t.Fatalf("quien entra desde el dispositivo nuevo no se lo avisa a sí mismo: %+v", al)
	}
	list, _ := a.s.ListSessions(ctx, ana.ID, t1)
	if !sessionOf(t, list, "Safari 17 en iOS").NewDevice || sessionOf(t, list, "Firefox 132 en Windows").NewDevice {
		t.Fatalf("la lista marca el dispositivo nuevo: %+v", list)
	}

	// Mirar la pantalla de sesiones da el aviso por visto.
	if err := a.s.MarkAlertsSeen(ctx, ana.ID); err != nil {
		t.Fatal(err)
	}
	if al, _ := a.s.PendingAlerts(ctx, ana.ID, t1); len(al) != 0 {
		t.Fatalf("el aviso visto no vuelve: %+v", al)
	}

	// Volver a entrar desde ese dispositivo ya no avisa; una red distinta sí.
	a.session(t, ana, uaSafariIOS, "198.51.100.99")
	if n := a.auditCount(t, ana.ID, "auth.login.new_device"); n != 1 {
		t.Fatalf("el dispositivo ya es conocido: %d", n)
	}
	a.session(t, ana, uaSafariIOS, "192.0.2.50")
	if n := a.auditCount(t, ana.ID, "auth.login.new_device"); n != 2 {
		t.Fatalf("el mismo navegador desde otra red es un acceso nuevo: %d", n)
	}

	// Otra cuenta no hereda los dispositivos de Ana: su primera sesión tampoco avisa.
	beto := a.person(t, "beto")
	a.session(t, beto, uaSafariIOS, "198.51.100.7")
	if n := a.auditCount(t, beto.ID, "auth.login.new_device"); n != 0 {
		t.Fatalf("la primera sesión de Beto no avisa: %d", n)
	}
}

func TestTouchAnotaElUltimoUsoSinEscribirDeMas(t *testing.T) {
	a := newAcct(t)
	ctx := context.Background()
	ana := a.person(t, "ana")
	tok := a.session(t, ana, uaFirefoxWin, "203.0.113.5")
	lastIP := func() (string, bool) {
		var ip string
		var recent bool
		if err := a.pool.QueryRow(ctx, `SELECT last_ip, last_seen_at > now() - interval '1 minute' FROM sessions WHERE user_id = $1`, ana.ID).Scan(&ip, &recent); err != nil {
			t.Fatal(err)
		}
		return ip, recent
	}
	a.s.Touch(ctx, tok, "203.0.113.5") // primera vez: escribe
	if _, err := a.pool.Exec(ctx, `UPDATE sessions SET last_seen_at = now() - interval '1 day'`); err != nil {
		t.Fatal(err)
	}
	a.s.Touch(ctx, tok, "203.0.113.5") // dentro del minuto y misma IP: no escribe
	if _, recent := lastIP(); recent {
		t.Fatal("dos usos seguidos no deben escribir dos veces")
	}
	a.s.Touch(ctx, tok, "198.51.100.1") // otra IP: escribe aunque sea pronto
	if ip, recent := lastIP(); ip != "198.51.100.1" || !recent {
		t.Fatalf("un cambio de IP se anota al momento: %q %v", ip, recent)
	}
}
