package twofactor_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"jighub/internal/audit"
	"jighub/internal/dbtest"
	"jighub/internal/store"
	"jighub/internal/totp"
	"jighub/internal/twofactor"
)

type env struct {
	svc  *twofactor.Service
	q    *store.Queries
	user store.User
	now  time.Time
}

func newEnv(t *testing.T) *env {
	t.Helper()
	pool := dbtest.Pool(t)
	q := store.New(pool)
	u, err := q.CreateUser(context.Background(), store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	if err != nil {
		t.Fatal(err)
	}
	e := &env{svc: twofactor.New(pool, bytes.Repeat([]byte{9}, 32)), q: q, user: u, now: time.Unix(1_800_000_000, 0)}
	e.svc.SetClock(func() time.Time { return e.now })
	return e
}

// code es el código vigente de la app para ese secreto en el instante de la prueba (más/menos `steps` pasos).
func (e *env) code(t *testing.T, enr twofactor.Enrollment, steps int64) string {
	t.Helper()
	sec, err := totp.DecodeSecret(enr.Secret)
	if err != nil {
		t.Fatal(err)
	}
	return totp.Code(sec, totp.Step(e.now)+steps)
}

// enable da de alta el TOTP y devuelve el alta y los códigos de recuperación.
func (e *env) enable(t *testing.T) (twofactor.Enrollment, []string) {
	t.Helper()
	enr, err := e.svc.Begin(context.Background(), e.user)
	if err != nil {
		t.Fatal(err)
	}
	codes, err := e.svc.Confirm(context.Background(), e.user, e.code(t, enr, 0), "203.0.113.9")
	if err != nil {
		t.Fatal(err)
	}
	e.now = e.now.Add(totp.Period * time.Second) // el siguiente paso: el del alta ya se gastó
	return enr, codes
}

func TestAlta(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if st, _ := e.svc.Status(ctx, e.user.ID); st.Enabled || st.Pending {
		t.Fatalf("estado inicial: %+v", st)
	}
	enr, err := e.svc.Begin(ctx, e.user)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(enr.URI, "otpauth://totp/jighub:ana?") || !strings.Contains(enr.URI, "secret="+enr.Secret) {
		t.Fatalf("URI inesperado: %s", enr.URI)
	}
	// Recargar la página no cambia el secreto; sin confirmar no cuenta como segundo factor.
	again, ok, err := e.svc.Pending(ctx, e.user)
	if err != nil || !ok || again != enr {
		t.Fatalf("el alta en curso se recupera igual: %v %v", ok, err)
	}
	if need, _ := e.q.HasConfirmedTOTP(ctx, e.user.ID); need {
		t.Fatal("sin confirmar no es un segundo factor")
	}
	if _, err := e.svc.Verify(ctx, e.user, e.code(t, enr, 0), "ip"); !errors.Is(err, twofactor.ErrNotEnabled) {
		t.Fatalf("verificar sin confirmar: %v", err)
	}

	// Una confirmación fallida no activa nada.
	if _, err := e.svc.Confirm(ctx, e.user, "000000", "ip"); !errors.Is(err, twofactor.ErrInvalidCode) {
		t.Fatalf("código malo: %v", err)
	}
	if st, _ := e.svc.Status(ctx, e.user.ID); st.Enabled || !st.Pending {
		t.Fatalf("tras fallar sigue pendiente: %+v", st)
	}
	// El secreto no está en claro en la base.
	row, _ := e.q.GetUserTOTP(ctx, e.user.ID)
	sec, _ := totp.DecodeSecret(enr.Secret)
	if bytes.Contains(row.SecretSealed, sec) {
		t.Fatal("el secreto TOTP debe guardarse cifrado")
	}

	codes, err := e.svc.Confirm(ctx, e.user, e.code(t, enr, 0), "203.0.113.9")
	if err != nil {
		t.Fatal(err)
	}
	if len(codes) != twofactor.RecoveryCodes {
		t.Fatalf("%d códigos de recuperación", len(codes))
	}
	seen := map[string]bool{}
	for _, c := range codes {
		if len(c) != 19 || strings.Count(c, "-") != 3 || seen[c] {
			t.Fatalf("código de recuperación inesperado o repetido: %q", c)
		}
		seen[c] = true
	}
	st, _ := e.svc.Status(ctx, e.user.ID)
	if !st.Enabled || st.RecoveryLeft != 10 {
		t.Fatalf("estado tras activar: %+v", st)
	}
	// Los códigos solo existen como hash: el valor en claro no coincide con nada de lo guardado.
	for _, c := range codes {
		if n, err := e.q.UseRecoveryCode(ctx, store.UseRecoveryCodeParams{UserID: e.user.ID, CodeHash: []byte(c)}); err != nil || n != 0 {
			t.Fatalf("un código en claro no debe coincidir con lo guardado: %d %v", n, err)
		}
	}
	// Activarlo dos veces no se puede.
	if _, err := e.svc.Begin(ctx, e.user); !errors.Is(err, twofactor.ErrAlreadyEnabled) {
		t.Fatalf("segunda alta: %v", err)
	}
	// El alta queda en la auditoría.
	rows, _ := e.q.ListAuditForActor(ctx, store.ListAuditForActorParams{ActorID: &e.user.ID, ID: 1 << 62, Limit: 50})
	var enabled bool
	for _, r := range rows {
		enabled = enabled || r.Action == audit.TOTPEnabled
	}
	if !enabled {
		t.Fatal("falta auth.totp.enabled en la auditoría")
	}
}

func TestVerificarYNoRepetir(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	enr, _ := e.enable(t)

	good := e.code(t, enr, 0)
	if m, err := e.svc.Verify(ctx, e.user, good, "ip"); err != nil || m != twofactor.MethodTOTP {
		t.Fatalf("código vigente: %v %v", m, err)
	}
	// El mismo código no vale dos veces, aunque siga dentro de la ventana.
	if _, err := e.svc.Verify(ctx, e.user, good, "ip"); !errors.Is(err, twofactor.ErrInvalidCode) {
		t.Fatalf("repetición: %v", err)
	}
	// Tampoco uno anterior al último aceptado.
	if _, err := e.svc.Verify(ctx, e.user, e.code(t, enr, -1), "ip"); !errors.Is(err, twofactor.ErrInvalidCode) {
		t.Fatalf("paso anterior: %v", err)
	}
	// El siguiente paso (reloj del teléfono adelantado, dentro de la ventana) sí.
	if _, err := e.svc.Verify(ctx, e.user, e.code(t, enr, 1), "ip"); err != nil {
		t.Fatalf("paso siguiente: %v", err)
	}
	// Fuera de la ventana no.
	e.now = e.now.Add(10 * time.Minute)
	old := e.code(t, enr, -5)
	if _, err := e.svc.Verify(ctx, e.user, old, "ip"); !errors.Is(err, twofactor.ErrInvalidCode) {
		t.Fatalf("código viejo: %v", err)
	}
	// Con espacios, como lo muestran algunas apps, sí.
	cur := e.code(t, enr, 0)
	if _, err := e.svc.Verify(ctx, e.user, cur[:3]+" "+cur[3:], "ip"); err != nil {
		t.Fatalf("código con espacio: %v", err)
	}
}

func TestCodigosDeRecuperacion(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	_, codes := e.enable(t)

	// Sirve una vez, también en mayúsculas y sin guiones; después queda gastado.
	m, err := e.svc.Verify(ctx, e.user, strings.ToUpper(strings.ReplaceAll(codes[0], "-", " ")), "ip")
	if err != nil || m != twofactor.MethodRecovery {
		t.Fatalf("código de recuperación: %v %v", m, err)
	}
	if _, err := e.svc.Verify(ctx, e.user, codes[0], "ip"); !errors.Is(err, twofactor.ErrInvalidCode) {
		t.Fatalf("un código de recuperación vale una sola vez: %v", err)
	}
	if st, _ := e.svc.Status(ctx, e.user.ID); st.RecoveryLeft != 9 {
		t.Fatalf("quedan %d", st.RecoveryLeft)
	}
	rows, _ := e.q.ListAuditForActor(ctx, store.ListAuditForActorParams{ActorID: &e.user.ID, ID: 1 << 62, Limit: 50})
	var used bool
	for _, r := range rows {
		used = used || r.Action == audit.RecoveryCodeUsed
	}
	if !used {
		t.Fatal("falta auth.recovery_code.used en la auditoría")
	}

	// Regenerar deja sin efecto los anteriores.
	fresh, err := e.svc.RegenerateRecoveryCodes(ctx, e.user, "ip")
	if err != nil || len(fresh) != 10 {
		t.Fatalf("regenerar: %v", err)
	}
	if _, err := e.svc.Verify(ctx, e.user, codes[2], "ip"); !errors.Is(err, twofactor.ErrInvalidCode) {
		t.Fatalf("los códigos anteriores ya no sirven: %v", err)
	}
	if _, err := e.svc.Verify(ctx, e.user, fresh[0], "ip"); err != nil {
		t.Fatalf("los nuevos sí: %v", err)
	}
}

func TestBloqueoPorIntentos(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	enr, codes := e.enable(t)

	for i := 1; i < twofactor.MaxAttempts; i++ {
		if _, err := e.svc.Verify(ctx, e.user, "000000", "ip"); !errors.Is(err, twofactor.ErrInvalidCode) {
			t.Fatalf("intento %d: %v", i, err)
		}
	}
	var locked *twofactor.LockedError
	if _, err := e.svc.Verify(ctx, e.user, "000000", "ip"); !errors.As(err, &locked) {
		t.Fatalf("el quinto fallo bloquea: %v", err)
	}
	// Bloqueada: ni el código bueno ni uno de recuperación pasan, y no se gasta nada.
	if _, err := e.svc.Verify(ctx, e.user, e.code(t, enr, 0), "ip"); !errors.As(err, &locked) {
		t.Fatalf("el código bueno tampoco pasa bloqueado: %v", err)
	}
	if m, err := e.svc.Verify(ctx, e.user, codes[0], "ip"); err != nil || m != twofactor.MethodRecovery {
		t.Fatalf("el de recuperación sí pasa: %v %v", m, err)
	}
	rows, _ := e.q.ListAuditForActor(ctx, store.ListAuditForActorParams{ActorID: &e.user.ID, ID: 1 << 62, Limit: 50})
	var lockedAudit bool
	for _, r := range rows {
		lockedAudit = lockedAudit || r.Action == audit.TOTPLocked
	}
	if !lockedAudit {
		t.Fatal("falta auth.totp.locked en la auditoría")
	}
	// Pasado el bloqueo, vuelve a funcionar y el contador empieza de cero.
	e.now = e.now.Add(twofactor.LockFor + time.Second)
	if _, err := e.svc.Verify(ctx, e.user, e.code(t, enr, 0), "ip"); err != nil {
		t.Fatalf("tras el bloqueo: %v", err)
	}
	if _, err := e.svc.Verify(ctx, e.user, "000000", "ip"); !errors.Is(err, twofactor.ErrInvalidCode) {
		t.Fatalf("un fallo suelto no bloquea: %v", err)
	}
}

// La espera crece con los fallos del día, el día tiene tope y solo el primer bloqueo avisa.
func TestEscalaYTopeDiario(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	enr, codes := e.enable(t)
	var locked *twofactor.LockedError
	for _, want := range []time.Duration{twofactor.LockFor, twofactor.LockForSecond, twofactor.LockForLong, 0} {
		for i := 1; i < twofactor.MaxAttempts; i++ {
			if _, err := e.svc.Verify(ctx, e.user, "000000", "ip"); !errors.Is(err, twofactor.ErrInvalidCode) {
				t.Fatalf("intento %d: %v", i, err)
			}
		}
		if _, err := e.svc.Verify(ctx, e.user, "000000", "ip"); !errors.As(err, &locked) {
			t.Fatalf("el quinto bloquea: %v", err)
		}
		if want != 0 {
			if locked.In != want {
				t.Fatalf("espera %v, quería %v", locked.In, want)
			}
			e.now = e.now.Add(want + time.Second)
		}
	}
	if locked.In < 22*time.Hour {
		t.Fatalf("con 20 fallos se espera al fin del día: %v", locked.In)
	}
	if m, err := e.svc.Verify(ctx, e.user, codes[0], "ip"); err != nil || m != twofactor.MethodRecovery {
		t.Fatalf("la salida sigue abierta: %v %v", m, err)
	}
	rows, _ := e.q.ListAuditForActor(ctx, store.ListAuditForActorParams{ActorID: &e.user.ID, ID: 1 << 62, Limit: 100})
	n := map[string]int{}
	for _, r := range rows {
		n[r.Action]++
	}
	if n[audit.TOTPLocked] != 1 || n[audit.TOTPLockedQuiet] != 3 {
		t.Fatalf("avisos %d, bloqueos sin aviso %d", n[audit.TOTPLocked], n[audit.TOTPLockedQuiet])
	}
	e.now = e.now.Add(locked.In + time.Second)
	if _, err := e.svc.Verify(ctx, e.user, e.code(t, enr, 0), "ip"); err != nil {
		t.Fatalf("pasado el día vuelve a valer: %v", err)
	}
}

// El freno de recuperación es por conexión: quien falla desde otra no deja fuera a la persona.
func TestFrenoDeRecuperacion(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	_, codes := e.enable(t)
	var locked *twofactor.LockedError
	for i := 1; i <= twofactor.MaxAttempts; i++ {
		_, err := e.svc.Verify(ctx, e.user, "2222-2222-2222-2222", "203.0.113.9")
		if errors.As(err, &locked) != (i == twofactor.MaxAttempts) {
			t.Fatalf("intento %d: %v", i, err)
		}
	}
	if _, err := e.svc.Verify(ctx, e.user, codes[0], "203.0.113.9"); !errors.As(err, &locked) {
		t.Fatalf("la conexión frenada espera: %v", err)
	}
	if _, err := e.svc.Verify(ctx, e.user, codes[0], "198.51.100.7"); err != nil {
		t.Fatalf("desde otra conexión sí: %v", err)
	}
}

// En el alta se frenan los fallos seguidos, pero no cuentan para el día ni avisan: quien está en ella ya ve el secreto.
func TestElAltaNoCuentaParaElDia(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if _, err := e.svc.Begin(ctx, e.user); err != nil {
		t.Fatal(err)
	}
	var locked *twofactor.LockedError
	for i := 1; i <= twofactor.MaxAttempts; i++ {
		_, err := e.svc.Confirm(ctx, e.user, "000000", "ip")
		if errors.As(err, &locked) != (i == twofactor.MaxAttempts) {
			t.Fatalf("intento %d: %v", i, err)
		}
	}
	if row, err := e.q.GetUserTOTP(ctx, e.user.ID); err != nil || row.DayFailures != 0 || row.AlertedAt.Valid {
		t.Fatalf("el alta no cuenta para el día: %+v %v", row, err)
	}
}

func TestDesactivar(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	enr, _ := e.enable(t)

	// Una organización que exige factor y la persona sin passkey: no se puede dejar sin nada.
	org, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "acme", Name: "Acme"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: org.ID, UserID: e.user.ID, Role: "reader"}); err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetOrgStrongAuth(ctx, store.SetOrgStrongAuthParams{ID: org.ID, RequireStrongAuth: true}); err != nil {
		t.Fatal(err)
	}
	var pol *twofactor.PolicyError
	if err := e.svc.Disable(ctx, e.user, "ip"); !errors.As(err, &pol) {
		t.Fatalf("no deja sin factor a quien la organización lo exige: %v", err)
	}
	if st, _ := e.svc.Status(ctx, e.user.ID); !st.Enabled {
		t.Fatal("sigue activado")
	}
	// Con una passkey sí se puede (la passkey cumple la política).
	if err := e.q.AddCredential(ctx, store.AddCredentialParams{CredentialID: []byte("c1"), UserID: e.user.ID, Name: "llave", Credential: []byte(`{}`)}); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Disable(ctx, e.user, "ip"); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Disable(ctx, e.user, "ip"); !errors.Is(err, twofactor.ErrNotEnabled) {
		t.Fatalf("desactivar lo que no está activado: %v", err)
	}
	if _, err := e.svc.RegenerateRecoveryCodes(ctx, e.user, "ip"); !errors.Is(err, twofactor.ErrNotEnabled) {
		t.Fatalf("regenerar sin verificación en dos pasos: %v", err)
	}
	if st, _ := e.svc.Status(ctx, e.user.ID); st.Enabled || st.Pending || st.RecoveryLeft != 0 {
		t.Fatalf("desactivado lo borra todo: %+v", st)
	}
	if need, _ := e.q.HasConfirmedTOTP(ctx, e.user.ID); need {
		t.Fatal("ya no pide segundo factor")
	}
	// Y se puede volver a configurar con otro secreto.
	again, err := e.svc.Begin(ctx, e.user)
	if err != nil || again.Secret == enr.Secret {
		t.Fatalf("nueva alta: %v", err)
	}
}

func TestCancelarAlta(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if _, err := e.svc.Begin(ctx, e.user); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Cancel(ctx, e.user.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := e.svc.Pending(ctx, e.user); ok {
		t.Fatal("cancelada")
	}
	// Cancelar no toca un TOTP ya activo.
	enr, _ := e.enable(t)
	if err := e.svc.Cancel(ctx, e.user.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Verify(ctx, e.user, e.code(t, enr, 0), "ip"); err != nil {
		t.Fatalf("el TOTP activo sigue: %v", err)
	}
}

func TestReset(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.enable(t)
	if err := e.svc.Reset(ctx, e.user); err != nil {
		t.Fatal(err)
	}
	if st, _ := e.svc.Status(ctx, e.user.ID); st.Enabled || st.RecoveryLeft != 0 {
		t.Fatalf("tras el reinicio: %+v", st)
	}
}
