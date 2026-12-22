package accounts_test

// El aviso a una dueña sin nada guardado, desactivar a la vez que se da acceso y el cerrojo de las altas por SCIM.

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/db"
	"jighub/internal/sso"
	"jighub/internal/store"
)

func TestSacarAUnaDuenaSinNadaGuardadoLeAvisa(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	avisos := func() int {
		return e.count(t, "SELECT count(*) FROM audit_events WHERE action = 'account.access.cut' AND resource_id = $1", e.outsider.Handle)
	}
	duena := func() {
		t.Helper()
		if err := e.svc.AddMember(ctx, e.caller(e.admin), e.org, e.outsider.Handle, authz.RoleOwner); err != nil {
			t.Fatal(err)
		}
		if err := e.svc.AnswerOwnership(ctx, e.caller(e.outsider), e.org, true); err != nil {
			t.Fatal(err)
		}
	}
	duena()
	if err := e.svc.RemoveMember(ctx, e.caller(e.owner), e.org, e.outsider.ID); err != nil {
		t.Fatal(err)
	}
	if n := avisos(); n != 1 {
		t.Fatalf("sacar a una dueña sin tokens ni runners: %d avisos", n)
	}
	duena()
	if err := e.svc.RemoveMember(ctx, e.caller(e.outsider), e.org, e.outsider.ID); err != nil {
		t.Fatal(err)
	}
	if n := avisos(); n != 1 {
		t.Fatalf("irse por su pie sin nada guardado no avisa: %d avisos", n)
	}
}

// bloqueada espera a que alguna sesión quede esperando a la sesión pid y la devuelve.
func (e *env) bloqueada(t *testing.T, pid int32, what string) int32 {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		var out int32
		if err := e.pool.QueryRow(context.Background(), "SELECT coalesce((SELECT pid FROM pg_stat_activity WHERE $1::int = ANY(pg_blocking_pids(pid)) LIMIT 1), 0)", pid).Scan(&out); err != nil {
			t.Fatal(err)
		}
		if out != 0 {
			return out
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: nada quedó esperando", what)
		}
	}
}

// retiene abre una transacción con esa consulta hecha y devuelve su sesión.
func (e *env) retiene(t *testing.T, query string, args ...any) (pgx.Tx, int32) {
	t.Helper()
	ctx := context.Background()
	tx, err := e.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(ctx) })
	var pid int32
	if err := tx.QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&pid); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, query, args...); err != nil {
		t.Fatal(err)
	}
	return tx, pid
}

func TestDesactivarYDarAccesoSeEsperan(t *testing.T) {
	for _, first := range []string{"primero dar", "primero desactivar"} {
		t.Run(first, func(t *testing.T) {
			e := newEnv(t)
			ctx := context.Background()
			give := e.caller(e.owner) // con la cuenta como estaba al empezar la petición
			add := func() error {
				return e.svc.AddMember(ctx, give, e.org, e.outsider.Handle, authz.RoleContributor)
			}
			disable := func() error {
				_, err := e.svc.AdminSetDisabled(ctx, e.caller(e.admin), e.owner.Handle, true)
				return err
			}
			given, disabled := make(chan error, 1), make(chan error, 1)
			if first == "primero dar" {
				hold, pid := e.retiene(t, "SELECT 1 FROM organizations WHERE id = $1 FOR NO KEY UPDATE", e.org.ID)
				go func() { given <- add() }()
				giving := e.bloqueada(t, pid, "dar")
				go func() { disabled <- disable() }()
				e.bloqueada(t, giving, "desactivar detrás de dar")
				if err := hold.Rollback(ctx); err != nil {
					t.Fatal(err)
				}
				if err := <-given; err != nil {
					t.Fatal(err)
				}
			} else {
				// La desactivación se queda a medias: ya cortó y aún no ha confirmado.
				hold, pid := e.retiene(t, "SELECT 1 FROM users WHERE id = $1 FOR NO KEY UPDATE", e.owner.ID)
				go func() { disabled <- disable() }()
				closing := e.bloqueada(t, pid, "desactivar")
				go func() { given <- add() }()
				e.bloqueada(t, closing, "dar detrás de desactivar")
				if err := hold.Rollback(ctx); err != nil {
					t.Fatal(err)
				}
				if err := <-given; err == nil {
					t.Fatal("una cuenta recién desactivada dio acceso")
				}
				if n := e.count(t, "SELECT count(*) FROM org_members WHERE org_id = $1 AND user_id = $2", e.org.ID, e.outsider.ID); n != 0 {
					t.Fatal("quedó miembro quien se sumó detrás de la desactivación")
				}
			}
			if err := <-disabled; err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestAltaPorScimSinTopeDeCuentasNoEsperaElCerrojoDeAltas(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.verificar(t, e.org, "acme.test")
	p := e.scimCorriente(t)
	altas, err := auth.New(e.pool, store.New(e.pool), "http://localhost:8080", false)
	if err != nil {
		t.Fatal(err)
	}
	altas.Signup = auth.SignupOpen
	e.svc.NewDirectoryAccount = altas.DirectoryAccount
	hold, pid := e.retiene(t, "SELECT pg_advisory_xact_lock(hashtextextended('jighub:cuentas:' || current_schema(), 0))")
	in := func(name string) error {
		c, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		_, err := e.svc.ScimCreateUser(c, p, accounts.ScimUserInput{UserName: ptr(name)})
		return err
	}
	if err := in("sin-tope@acme.test"); err != nil {
		t.Fatalf("sin tope de cuentas: %v", err)
	}
	e.svc.MaxAccounts, altas.MaxAccounts = 1000, 1000
	done := make(chan error, 1)
	go func() { done <- in("con-tope@acme.test") }()
	e.bloqueada(t, pid, "con tope de cuentas")
	if err := hold.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("con tope de cuentas: %v", err)
	}
}

// Suspender cierra la cuenta en la misma transacción que la corta: un alta suya que esperaba el cerrojo ya no suma a nadie.
func TestSuspenderCierraAntesDeQueSuAltaPendienteEntre(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	give := e.caller(e.owner) // con la cuenta como estaba al empezar la petición
	hold, pid := e.retiene(t, "SELECT pg_advisory_xact_lock_shared(hashtextextended('jighub:acceso:' || current_schema() || ':' || $1::text, 0))", e.owner.ID.String())
	suspended, given := make(chan error, 1), make(chan error, 1)
	go func() {
		_, err := e.svc.Suspend(ctx, e.caller(e.admin), e.owner.Handle, "prueba")
		suspended <- err
	}()
	closing := e.bloqueada(t, pid, "suspender")
	go func() { given <- e.svc.AddMember(ctx, give, e.org, e.outsider.Handle, authz.RoleContributor) }()
	e.bloqueada(t, closing, "dar detrás de suspender")
	if err := hold.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-given; err == nil {
		t.Error("una cuenta recién suspendida dio acceso")
	}
	if err := <-suspended; err != nil {
		t.Fatal(err)
	}
	if n := e.count(t, "SELECT count(*) FROM org_members WHERE org_id = $1 AND user_id = $2", e.org.ID, e.outsider.ID); n != 0 {
		t.Error("quedó miembro quien se sumó detrás de la suspensión")
	}
}

// Otra alta guarda el nombre de cuenta elegido antes que esta: se elige el siguiente, sin un «ya existe» que no es cierto.
func TestAltaScimRepiteSiOtraTomaElNombreDeCuenta(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	p, _, _ := e.scimPrincipal(t, e.org, e.owner)
	hold, pid := e.retiene(t, "INSERT INTO users (handle, display_name) VALUES ('lucia', 'Otra Lucía')")
	type result struct {
		u   accounts.ScimUser
		err error
	}
	done := make(chan result, 1)
	go func() {
		u, err := e.svc.ScimCreateUser(ctx, p, accounts.ScimUserInput{UserName: ptr("lucia@acme.test")})
		done <- result{u, err}
	}()
	e.bloqueada(t, pid, "el alta con el mismo nombre")
	if err := hold.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	got := <-done
	if got.err != nil {
		t.Fatal(got.err)
	}
	if n := e.count(t, "SELECT count(*) FROM users WHERE id = $1 AND handle = 'lucia-2'", got.u.ID); n != 1 {
		t.Errorf("se esperaba la cuenta lucia-2: %+v", got.u)
	}
}

// El alta por SSO y la del directorio toman la organización antes que el freno de altas: a la vez, ninguna muere por abrazo mortal.
func TestAltaPorSSOYPorSCIMALaVezNoSeAbrazan(t *testing.T) {
	e := newEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	p, _, _ := e.scimPrincipal(t, e.org, e.owner)
	p.Admin = false                                                                                    // el freno solo cuenta las altas de quien no es de la administración
	altas, err := auth.New(e.pool, store.New(db.Joined{Pool: e.pool}), "http://localhost:8080", false) // como en web: el freno va en la transacción
	if err != nil {
		t.Fatal(err)
	}
	altas.Signup = auth.SignupOpen
	e.svc.NewDirectoryAccount = altas.DirectoryAccount
	conn, err := e.q.CreateSSOConnection(ctx, store.CreateSSOConnectionParams{ID: uuid.New(), OrgID: e.org.ID, Name: "IdP", Issuer: "https://idp.acme.test",
		ClientID: "jighub", ClientSecretSealed: []byte("sellado"), AllowedDomains: []string{"acme.test"}, DefaultRole: "reader", JitEnabled: true,
		AcceptedAmr: []string{}, SessionHours: 168, CreatedBy: &e.owner.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetSSOConnectionState(ctx, store.SetSSOConnectionStateParams{ID: conn.ID, State: "active"}); err != nil {
		t.Fatal(err)
	}
	conn.State = "active"
	hold, pid := e.retiene(t, "SELECT 1 FROM organizations WHERE id = $1 FOR NO KEY UPDATE", e.org.ID)
	byScim, bySSO := make(chan error, 1), make(chan error, 1)
	go func() {
		_, err := e.svc.ScimCreateUser(ctx, p, accounts.ScimUserInput{UserName: ptr("directorio@acme.test")})
		byScim <- err
	}()
	first := e.bloqueada(t, pid, "el alta del directorio")
	go func() {
		verified := true
		_, err := altas.LoginWithSSO(ctx, auth.SSOLogin{Connection: conn, Client: auth.Client{UserAgent: "prueba", IP: "203.0.113.7"},
			Claims: sso.Claims{Issuer: conn.Issuer, Subject: "nueva", Email: "porsso@acme.test", EmailVerified: &verified, Name: "Por SSO"}})
		bySSO <- err
	}()
	e.bloqueada(t, first, "el alta por SSO detrás")
	if err := hold.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-byScim; err != nil {
		t.Errorf("por SCIM: %v", err)
	}
	if err := <-bySSO; err != nil {
		t.Errorf("por SSO: %v", err)
	}
}
