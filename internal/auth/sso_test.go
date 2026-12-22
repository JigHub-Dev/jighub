package auth_test

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/sso"
	"jighub/internal/store"
	"jighub/internal/totp"
	"jighub/internal/twofactor"
)

// ssoSetup deja en la organización «acme» una conexión SSO con el dominio empresa.test verificado.
type ssoSetup struct {
	Active   bool
	JIT      bool
	Role     string
	AMR      []string
	Domains  []string // dominios que la conexión admite (por defecto, empresa.test)
	Verified []string // dominios verificados de la organización (por defecto, empresa.test)
}

func (a *acct) sso(t *testing.T, o ssoSetup) store.SsoConnection {
	t.Helper()
	ctx := context.Background()
	if o.Role == "" {
		o.Role = "reader"
	}
	if o.Domains == nil {
		o.Domains = []string{"empresa.test"}
	}
	if o.Verified == nil {
		o.Verified = []string{"empresa.test"}
	}
	for _, d := range o.Verified {
		row, err := a.q.CreateOrgDomain(ctx, store.CreateOrgDomainParams{OrgID: a.org.ID, Domain: d, Token: sso.NewToken()})
		if err != nil {
			t.Fatal(err)
		}
		if n, err := a.q.VerifyOrgDomain(ctx, row.ID); err != nil || n != 1 {
			t.Fatalf("verificar %s: %d %v", d, n, err)
		}
	}
	amr := o.AMR
	if amr == nil {
		amr = []string{}
	}
	conn, err := a.q.CreateSSOConnection(ctx, store.CreateSSOConnectionParams{ID: uuid.New(), OrgID: a.org.ID, Name: "Okta de Acme", Issuer: "https://idp.acme.test",
		ClientID: "jighub", ClientSecretSealed: []byte("sellado"), AllowedDomains: o.Domains, DefaultRole: o.Role, JitEnabled: o.JIT, AcceptedAmr: amr, SessionHours: 168})
	if err != nil {
		t.Fatal(err)
	}
	if o.Active {
		if err := a.q.SetSSOConnectionState(ctx, store.SetSSOConnectionStateParams{ID: conn.ID, State: "active"}); err != nil {
			t.Fatal(err)
		}
		conn.State = "active"
	}
	return conn
}

func yes() *bool { v := true; return &v }
func no() *bool  { v := false; return &v }

func claims(sub, email string) sso.Claims {
	return sso.Claims{Issuer: "https://idp.acme.test", Subject: sub, Email: email, EmailVerified: yes(), Name: "Ana Prueba"}
}

func (a *acct) loginSSO(conn store.SsoConnection, cl sso.Claims) (auth.SSOOutcome, error) {
	return a.s.LoginWithSSO(context.Background(), auth.SSOLogin{Connection: conn, Claims: cl, Client: auth.Client{UserAgent: "prueba", IP: "203.0.113.7"}})
}

// ssoOfSession dice por qué conexión entró una sesión (uuid.Nil si no fue por SSO).
func (a *acct) ssoOfSession(t *testing.T, token string) uuid.UUID {
	t.Helper()
	var id *uuid.UUID
	if err := a.pool.QueryRow(context.Background(), `SELECT sso_connection_id FROM sessions WHERE token_hash = $1`, auth.SessionHash(token)).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if id == nil {
		return uuid.Nil
	}
	return *id
}

func (a *acct) auditActions(t *testing.T, user uuid.UUID) map[string]int {
	t.Helper()
	rows, err := a.q.ListAuditForActor(context.Background(), store.ListAuditForActorParams{ActorID: &user, ID: 1 << 62, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]int{}
	for _, r := range rows {
		out[r.Action]++
	}
	return out
}

func TestSSOAltaAlPrimerAcceso(t *testing.T) {
	a := newAcct(t)
	ctx := context.Background()
	conn := a.sso(t, ssoSetup{Active: true, JIT: true, Role: "contributor"})

	out, err := a.loginSSO(conn, claims("sub-1", "Ana.Prueba@Empresa.test"))
	if err != nil {
		t.Fatal(err)
	}
	if !out.Created || !out.Joined || out.Token == "" || out.Pending != uuid.Nil {
		t.Fatalf("alta: %+v", out)
	}
	if out.User.Handle != "ana-prueba" || out.User.Email == nil {
		t.Fatalf("cuenta: %+v", out.User)
	}
	if role, _ := a.q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: a.org.ID, UserID: out.User.ID}); role != "contributor" {
		t.Fatalf("rol del alta: %q", role)
	}
	if id, err := a.q.GetIdentity(ctx, store.GetIdentityParams{Provider: auth.SSOProvider(conn.ID), Subject: "sub-1"}); err != nil || id.UserID != out.User.ID {
		t.Fatalf("identidad ligada a la conexión: %+v %v", id, err)
	}
	if got := a.ssoOfSession(t, out.Token); got != conn.ID {
		t.Fatalf("la sesión debe quedar marcada como SSO de la conexión: %s", got)
	}
	acts := a.auditActions(t, out.User.ID)
	if acts[audit.SSOJIT] != 1 || acts[audit.SSOLogin] != 1 {
		t.Fatalf("auditoría: %v", acts)
	}

	// Segunda entrada: la misma cuenta, sin alta ni rol nuevo, aunque el proveedor mande el correo en otro formato.
	again, err := a.loginSSO(conn, claims("sub-1", "ana.prueba@empresa.test"))
	if err != nil || again.Created || again.Joined || again.User.ID != out.User.ID || again.Token == "" {
		t.Fatalf("segunda entrada: %+v %v", again, err)
	}
	// El SSO no sube ni baja a quien ya está dentro.
	if err := a.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: a.org.ID, UserID: out.User.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.loginSSO(conn, claims("sub-1", "ana.prueba@empresa.test")); err != nil {
		t.Fatal(err)
	}
	if role, _ := a.q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: a.org.ID, UserID: out.User.ID}); role != "maintainer" {
		t.Fatalf("el rol cambiado a mano debe conservarse: %q", role)
	}
}

func TestSSOSinVerificacionDeCorreoDelProveedor(t *testing.T) {
	a := newAcct(t)
	conn := a.sso(t, ssoSetup{Active: true, JIT: true})
	// Muchos proveedores de empresa callan email_verified: se acepta; solo se rechaza un «false» explícito.
	cl := claims("sub-1", "ana@empresa.test")
	cl.EmailVerified = nil
	if _, err := a.loginSSO(conn, cl); err != nil {
		t.Fatalf("sin email_verified: %v", err)
	}
	cl = claims("sub-2", "beto@empresa.test")
	cl.EmailVerified = no()
	if _, err := a.loginSSO(conn, cl); !errors.Is(err, auth.ErrSSOEmailUnverif) {
		t.Fatalf("email_verified=false: %v", err)
	}
}

func TestSSORechazos(t *testing.T) {
	ctx := context.Background()
	t.Run("sin correo", func(t *testing.T) {
		a := newAcct(t)
		conn := a.sso(t, ssoSetup{Active: true, JIT: true})
		if _, err := a.loginSSO(conn, claims("s", "")); !errors.Is(err, auth.ErrSSONoEmail) {
			t.Fatal(err)
		}
	})
	t.Run("sin identidad", func(t *testing.T) {
		a := newAcct(t)
		conn := a.sso(t, ssoSetup{Active: true, JIT: true})
		if _, err := a.loginSSO(conn, claims("", "ana@empresa.test")); err == nil {
			t.Fatal("sin sub no se entra")
		}
	})
	t.Run("dominio que la conexión no admite", func(t *testing.T) {
		a := newAcct(t)
		conn := a.sso(t, ssoSetup{Active: true, JIT: true})
		if _, err := a.loginSSO(conn, claims("s", "ana@otra.test")); !errors.Is(err, auth.ErrSSODomain) {
			t.Fatal(err)
		}
	})
	t.Run("dominio admitido pero no verificado", func(t *testing.T) {
		a := newAcct(t)
		conn := a.sso(t, ssoSetup{Active: true, JIT: true, Domains: []string{"empresa.test", "sinverificar.test"}})
		if _, err := a.loginSSO(conn, claims("s", "ana@sinverificar.test")); !errors.Is(err, auth.ErrSSODomain) {
			t.Fatalf("un dominio sin verificar no deja entrar: %v", err)
		}
		if _, err := a.q.FindUserByEmailSSO(ctx, "ana@sinverificar.test"); err == nil {
			t.Fatal("no debe haberse creado la cuenta")
		}
	})
	t.Run("dominio que dejó de estar verificado", func(t *testing.T) {
		a := newAcct(t)
		conn := a.sso(t, ssoSetup{Active: true, JIT: true})
		if _, err := a.loginSSO(conn, claims("s", "ana@empresa.test")); err != nil {
			t.Fatal(err)
		}
		if _, err := a.pool.Exec(ctx, `UPDATE org_domains SET verified_at = NULL WHERE org_id = $1`, a.org.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := a.loginSSO(conn, claims("s", "ana@empresa.test")); !errors.Is(err, auth.ErrSSODomain) {
			t.Fatalf("al quitar la verificación se corta también a quien ya había entrado: %v", err)
		}
	})
	t.Run("conexión en borrador", func(t *testing.T) {
		a := newAcct(t)
		conn := a.sso(t, ssoSetup{Active: false, JIT: true})
		if _, err := a.loginSSO(conn, claims("s", "ana@empresa.test")); !errors.Is(err, auth.ErrSSOInactive) {
			t.Fatal(err)
		}
	})
	t.Run("alta automática apagada", func(t *testing.T) {
		a := newAcct(t)
		conn := a.sso(t, ssoSetup{Active: true, JIT: false})
		if _, err := a.loginSSO(conn, claims("s", "ana@empresa.test")); !errors.Is(err, auth.ErrSSONotProvisioned) {
			t.Fatal(err)
		}
	})
	t.Run("el correo ya es de una cuenta: no se vincula por coincidencia", func(t *testing.T) {
		a := newAcct(t)
		conn := a.sso(t, ssoSetup{Active: true, JIT: true})
		u, err := a.q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
		if err != nil {
			t.Fatal(err)
		}
		mail := "ana@empresa.test"
		if err := a.q.SetUserEmail(ctx, store.SetUserEmailParams{ID: u.ID, Email: &mail}); err != nil {
			t.Fatal(err)
		}
		if _, err := a.loginSSO(conn, claims("s", "ANA@empresa.test")); !errors.Is(err, auth.ErrSSOEmailTaken) {
			t.Fatalf("quien tiene cuenta debe entrar con ella y vincular: %v", err)
		}
		if _, err := a.q.GetIdentity(ctx, store.GetIdentityParams{Provider: auth.SSOProvider(conn.ID), Subject: "s"}); err == nil {
			t.Fatal("no debe haberse creado la identidad")
		}
	})
	t.Run("cuenta desactivada", func(t *testing.T) {
		a := newAcct(t)
		conn := a.sso(t, ssoSetup{Active: true, JIT: true})
		out, err := a.loginSSO(conn, claims("s", "ana@empresa.test"))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := a.pool.Exec(ctx, `UPDATE users SET disabled_at = now() WHERE id = $1`, out.User.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := a.loginSSO(conn, claims("s", "ana@empresa.test")); !errors.Is(err, auth.ErrAccountDisabled) {
			t.Fatal(err)
		}
	})
}

// La identidad es de la conexión: el mismo `sub` de otro proveedor (otra conexión) no es la misma persona.
func TestSSOLaIdentidadEsDeLaConexion(t *testing.T) {
	a := newAcct(t)
	ctx := context.Background()
	conn := a.sso(t, ssoSetup{Active: true, JIT: true})
	if _, err := a.loginSSO(conn, claims("mismo-sub", "ana@empresa.test")); err != nil {
		t.Fatal(err)
	}
	other, err := a.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	conn2, err := a.q.CreateSSOConnection(ctx, store.CreateSSOConnectionParams{ID: uuid.New(), OrgID: other.ID, Name: "Otro", Issuer: "https://otro.test", ClientID: "c",
		ClientSecretSealed: []byte("x"), AllowedDomains: []string{"otra.test"}, DefaultRole: "reader", JitEnabled: true, AcceptedAmr: []string{}, SessionHours: 168})
	if err != nil {
		t.Fatal(err)
	}
	if auth.SSOProvider(conn.ID) == auth.SSOProvider(conn2.ID) {
		t.Fatal("cada conexión tiene su propio proveedor de identidad")
	}
	if _, err := a.q.GetIdentity(ctx, store.GetIdentityParams{Provider: auth.SSOProvider(conn2.ID), Subject: "mismo-sub"}); err == nil {
		t.Fatal("el sub de otra conexión no existe aquí")
	}
}

func TestSSOVincularCuentaQueYaEntro(t *testing.T) {
	a := newAcct(t)
	ctx := context.Background()
	conn := a.sso(t, ssoSetup{Active: true, JIT: true, Role: "reader"})

	// Ana ya tiene cuenta (entró con GitHub) y una sesión normal.
	first, err := a.s.LoginWithProfile(ctx, gh("1", "ana"), auth.OAuthData{}, a.opts(auth.SignupInvite))
	if err != nil || first.Token == "" {
		t.Fatalf("entrada con GitHub: %+v %v", first, err)
	}
	if got := a.ssoOfSession(t, first.Token); got != uuid.Nil {
		t.Fatalf("una sesión de GitHub no es SSO: %s", got)
	}
	if role, _ := a.q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: a.org.ID, UserID: first.User.ID}); role != "owner" {
		t.Fatalf("ana es dueña de acme: %q", role)
	}

	link := first.User.ID
	in := auth.SSOLogin{Connection: conn, Claims: claims("sub-ana", "ana@empresa.test"), Client: auth.Client{IP: "203.0.113.7"}, Link: &link, CurrentToken: first.Token}
	// Sin haber aceptado en la pantalla «Vincular» no se liga nada, ni con la sesión confirmada.
	in.Confirmed = true
	if _, err := a.s.LoginWithSSO(ctx, in); !errors.Is(err, auth.ErrSSOLinkConsent) || a.ssoOfSession(t, first.Token) != uuid.Nil {
		t.Fatalf("ligar sin consentimiento: %v", err)
	}
	in.Consent, in.Confirmed = true, false
	// Ligar una identidad nueva pide además «confirma que eres tú»: con la sesión sin confirmar no se liga nada.
	if _, err := a.s.LoginWithSSO(ctx, in); !errors.Is(err, auth.ErrSSOLinkConfirm) || a.ssoOfSession(t, first.Token) != uuid.Nil {
		t.Fatalf("ligar sin confirmar: %v", err)
	}
	in.Confirmed = true
	out, err := a.s.LoginWithSSO(ctx, in)
	if err != nil || !out.Linked || out.Created || out.Token != "" {
		t.Fatalf("vincular: %+v %v", out, err)
	}
	if got := a.ssoOfSession(t, first.Token); got != conn.ID {
		t.Fatalf("la sesión actual pasa a ser SSO: %s", got)
	}
	if role, _ := a.q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: a.org.ID, UserID: first.User.ID}); role != "owner" {
		t.Fatalf("vincular no cambia el rol: %q", role)
	}
	if a.auditActions(t, first.User.ID)[audit.SSOLinked] != 1 {
		t.Fatal("falta sso.identity.linked en la auditoría")
	}
	// Desde entonces entra por SSO a su propia cuenta.
	back, err := a.loginSSO(conn, claims("sub-ana", "ana@empresa.test"))
	if err != nil || back.User.ID != first.User.ID || back.Created {
		t.Fatalf("entrada ya vinculada: %+v %v", back, err)
	}

	// Beto no puede quedarse con la identidad de Ana.
	beto, err := a.s.LoginWithProfile(ctx, gh("2", "beto"), auth.OAuthData{}, a.opts(auth.SignupOpen))
	if err != nil {
		t.Fatal(err)
	}
	bid := beto.User.ID
	if _, err := a.s.LoginWithSSO(ctx, auth.SSOLogin{Connection: conn, Claims: claims("sub-ana", "ana@empresa.test"), Link: &bid, CurrentToken: beto.Token}); !errors.Is(err, auth.ErrIdentityTaken) {
		t.Fatalf("identidad de otra persona: %v", err)
	}
}

// Un SSO no sustituye a la verificación en dos pasos de jighub, salvo que el proveedor dé fe con un `amr` que la conexión acepta.
func TestSSONoSustituyeAlSegundoFactor(t *testing.T) {
	a := newAcct(t)
	ctx := context.Background()
	conn := a.sso(t, ssoSetup{Active: true, JIT: true})

	first, err := a.loginSSO(conn, claims("sub-1", "ana@empresa.test"))
	if err != nil || first.Token == "" || first.Pending != uuid.Nil {
		t.Fatalf("sin TOTP entra directo: %+v %v", first, err)
	}
	tf := twofactor.New(a.pool, bytes.Repeat([]byte{3}, 32))
	enr, err := tf.Begin(ctx, first.User)
	if err != nil {
		t.Fatal(err)
	}
	sec, _ := totp.DecodeSecret(enr.Secret)
	if _, err := tf.Confirm(ctx, first.User, totp.Code(sec, totp.Step(timeNow())), "ip"); err != nil {
		t.Fatal(err)
	}

	// 1. Con TOTP y un proveedor que no declara nada: reto, sin sesión.
	out, err := a.loginSSO(conn, claims("sub-1", "ana@empresa.test"))
	if err != nil {
		t.Fatal(err)
	}
	if out.Token != "" || out.Pending == uuid.Nil {
		t.Fatalf("con TOTP el SSO deja un reto, no una sesión: %+v", out)
	}
	// 2. El proveedor declara un amr, pero la conexión no acepta ninguno: sigue el reto.
	cl := claims("sub-1", "ana@empresa.test")
	cl.AMR = []string{"pwd", "mfa"}
	if out, err = a.loginSSO(conn, cl); err != nil || out.Token != "" || out.Pending == uuid.Nil {
		t.Fatalf("amr que la conexión no acepta: %+v %v", out, err)
	}
	// 3. La conexión acepta otro valor de amr que el proveedor no mandó: sigue el reto.
	accepting := conn
	accepting.AcceptedAmr = []string{"hwk"}
	if out, err = a.loginSSO(accepting, cl); err != nil || out.Token != "" || out.Pending == uuid.Nil {
		t.Fatalf("amr distinto del aceptado: %+v %v", out, err)
	}
	// 4. Al terminar el reto con el código, la sesión sigue siendo SSO de la conexión.
	user, token, err := a.s.FinishSecondFactor(ctx, out.Pending, auth.Client{UserAgent: "prueba"})
	if err != nil || user.ID != first.User.ID || token == "" {
		t.Fatalf("terminar el reto: %v", err)
	}
	if got := a.ssoOfSession(t, token); got != conn.ID {
		t.Fatalf("la sesión que sale del reto debe ser SSO: %s", got)
	}
	// 5. La conexión acepta mfa y el proveedor lo declara, pero no la puso quien administra la instalación: su dueño no puede
	// saltarse el segundo paso de la persona.
	accepting.AcceptedAmr = []string{"mfa", "hwk"}
	if out, err = a.loginSSO(accepting, cl); err != nil || out.Token != "" || out.Pending == uuid.Nil {
		t.Fatalf("el proveedor de una organización no da fe: %+v %v", out, err)
	}
	// 6. En la instalación de una sola empresa (la puso quien la administra) sí da fe y queda anotado.
	admin, err := a.q.CreateUser(ctx, store.CreateUserParams{Handle: "admin", DisplayName: "Admin"})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.q.SetInstanceAdmin(ctx, store.SetInstanceAdminParams{ID: admin.ID, IsInstanceAdmin: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.pool.Exec(ctx, `UPDATE sso_connections SET created_by = $1 WHERE id = $2`, admin.ID, conn.ID); err != nil {
		t.Fatal(err)
	}
	out, err = a.loginSSO(accepting, cl)
	if err != nil || out.Token == "" || out.Pending != uuid.Nil {
		t.Fatalf("amr aceptado: %+v %v", out, err)
	}
	if got := a.ssoOfSession(t, out.Token); got != conn.ID {
		t.Fatalf("sesión SSO: %s", got)
	}
}

func TestSSOExigirSSO(t *testing.T) {
	a := newAcct(t)
	ctx := context.Background()
	conn := a.sso(t, ssoSetup{Active: true, JIT: true})
	az := authz.New(a.q)

	out, err := a.loginSSO(conn, claims("sub-1", "ana@empresa.test"))
	if err != nil {
		t.Fatal(err)
	}
	actor := authz.ActorOf(out.User)
	plain, err := a.s.NewSession(ctx, out.User.ID, auth.Client{UserAgent: "prueba"})
	if err != nil {
		t.Fatal(err)
	}
	blocked := func(token string) bool {
		t.Helper()
		b, err := az.SSOBlocked(authz.WithSession(ctx, auth.SessionHash(token)), actor, a.org.ID)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}

	// Con la política apagada nadie queda fuera.
	if blocked(plain) || blocked(out.Token) {
		t.Fatal("sin la política no se bloquea a nadie")
	}
	if err := a.q.SetOrgRequireSSO(ctx, store.SetOrgRequireSSOParams{ID: a.org.ID, RequireSso: true}); err != nil {
		t.Fatal(err)
	}
	if !blocked(plain) {
		t.Fatal("una sesión que no es SSO queda fuera de la organización")
	}
	if blocked(out.Token) {
		t.Fatal("la sesión SSO reciente pasa")
	}
	// Sin sesión en el contexto (API, tareas internas) la decisión no bloquea: la puerta web es la que ve sesiones.
	if b, err := az.SSOBlocked(ctx, actor, a.org.ID); err != nil || b {
		t.Fatalf("sin sesión web: %v %v", b, err)
	}
	// Un agente (o un token) no pasa por la política.
	agent := actor
	agent.Kind = "agent"
	if b, err := az.SSOBlocked(authz.WithSession(ctx, auth.SessionHash(plain)), agent, a.org.ID); err != nil || b {
		t.Fatalf("un agente no tiene sesión SSO que exigir: %v %v", b, err)
	}
	// Una sesión SSO vieja (más de session_hours) deja de valer.
	if _, err := a.pool.Exec(ctx, `UPDATE sessions SET sso_at = now() - interval '200 hours' WHERE token_hash = $1`, auth.SessionHash(out.Token)); err != nil {
		t.Fatal(err)
	}
	if !blocked(out.Token) {
		t.Fatal("la sesión SSO vencida (más de 168 h) ya no basta")
	}
	// Volver a entrar la renueva.
	fresh, err := a.loginSSO(conn, claims("sub-1", "ana@empresa.test"))
	if err != nil || blocked(fresh.Token) {
		t.Fatalf("renovada: %v", err)
	}
	// Si la conexión se desactiva, ninguna sesión SSO vale.
	if err := a.q.SetSSOConnectionState(ctx, store.SetSSOConnectionStateParams{ID: conn.ID, State: "draft"}); err != nil {
		t.Fatal(err)
	}
	if !blocked(fresh.Token) {
		t.Fatal("con la conexión en borrador ninguna sesión SSO vale")
	}
	// Quien no es miembro de la organización no queda fuera por una política que no le toca.
	stranger, err := a.q.CreateUser(ctx, store.CreateUserParams{Handle: "ajeno", DisplayName: "Ajeno"})
	if err != nil {
		t.Fatal(err)
	}
	tok, _ := a.s.NewSession(ctx, stranger.ID, auth.Client{})
	if b, err := az.SSOBlocked(authz.WithSession(ctx, auth.SessionHash(tok)), authz.ActorOf(stranger), a.org.ID); err != nil || b {
		t.Fatalf("un no miembro: %v %v", b, err)
	}
	// Preguntar por un miembro con la sesión de otra persona no dice nada de él.
	if blocked(tok) {
		t.Fatal("la sesión de otra persona no decide")
	}
	// Una sesión que se revocó con la petición en curso ya no vale.
	if !blocked("sesion-que-no-existe") {
		t.Fatal("sin fila de sesión, la política deja fuera")
	}
}

func TestSSODominiosPermitidos(t *testing.T) {
	a := newAcct(t)
	conn := a.sso(t, ssoSetup{Active: true, JIT: true, Domains: []string{"empresa.test", "filial.test", "sinverificar.test"}, Verified: []string{"empresa.test", "filial.test", "otro.test"}})
	got, err := a.s.AllowedSSODomains(context.Background(), conn)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != "empresa.test" || got[1] != "filial.test" {
		t.Fatalf("solo los admitidos por la conexión y verificados: %v", got)
	}
}
