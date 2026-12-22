package accounts_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/dbtest"
	"jighub/internal/rls"
	"jighub/internal/secret"
	"jighub/internal/store"
)

func ptr[T any](v T) *T { return &v }

// scimPrincipal emite un token SCIM con el dueño de la organización y lo autentica por el camino real. Estas pruebas son las de una
// empresa: el token cuenta como de la administración y «acme» tiene verificado acme.test (scim_ataque_test.go, lo contrario).
func (e *env) scimPrincipal(t *testing.T, org store.Organization, owner store.User) (accounts.ScimPrincipal, string, store.ScimToken) {
	t.Helper()
	ctx := context.Background()
	raw, tok, err := e.svc.CreateScimToken(ctx, e.caller(owner), org, "Okta", 0, "")
	if err != nil {
		t.Fatalf("emitir el token SCIM de %s: %v", org.Slug, err)
	}
	p, err := e.svc.ScimAuthenticate(ctx, org.Slug, raw, "198.51.100.9")
	if err != nil {
		t.Fatalf("autenticar el token recién emitido: %v", err)
	}
	p.Admin = true
	if org.ID == e.org.ID {
		e.verificar(t, org, "acme.test")
	}
	return p, raw, tok
}

func (e *env) otraOrg(t *testing.T) store.Organization {
	t.Helper()
	o, err := e.svc.CreateOrg(context.Background(), e.caller(e.admin), "otra", "Otra", false)
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func (e *env) memberRole(t *testing.T, org store.Organization, u uuid.UUID) string {
	t.Helper()
	r, err := e.q.GetOrgMemberRole(context.Background(), store.GetOrgMemberRoleParams{OrgID: org.ID, UserID: u})
	if err != nil {
		return ""
	}
	return r
}

func (e *env) count(t *testing.T, query string, args ...any) int {
	t.Helper()
	var n int
	if err := e.pool.QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (e *env) auditRows(t *testing.T, org store.Organization) []store.ListAuditForOrgRow {
	t.Helper()
	rows, err := e.q.ListAuditForOrg(context.Background(), store.ListAuditForOrgParams{OrgID: &org.ID, ID: 1 << 62, Limit: 300})
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestScimTokenCicloDeVida(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()

	// Solo un dueño humano emite, lista y revoca.
	_, _, err := e.svc.CreateScimToken(ctx, e.caller(e.maint), e.org, "Okta", 0, "")
	wantKind(t, err, accounts.KindForbidden, "un mantenedor no emite tokens SCIM")
	_, err = e.svc.ScimTokens(ctx, e.caller(e.maint), e.org)
	wantKind(t, err, accounts.KindForbidden, "un mantenedor no lista tokens SCIM")

	// Validaciones: nombre, vencimiento y rol.
	_, _, err = e.svc.CreateScimToken(ctx, e.caller(e.owner), e.org, "  ", 0, "")
	wantKind(t, err, accounts.KindInvalid, "sin nombre")
	_, _, err = e.svc.CreateScimToken(ctx, e.caller(e.owner), e.org, "Okta", accounts.ScimMaxTTL+time.Hour, "")
	wantKind(t, err, accounts.KindInvalid, "más de 90 días")
	_, _, err = e.svc.CreateScimToken(ctx, e.caller(e.owner), e.org, "Okta", time.Minute, "")
	wantKind(t, err, accounts.KindInvalid, "menos de una hora")
	_, _, err = e.svc.CreateScimToken(ctx, e.caller(e.owner), e.org, "Okta", 0, authz.RoleOwner)
	wantKind(t, err, accounts.KindInvalid, "SCIM no da el rol de dueño por defecto")

	raw, tok, err := e.svc.CreateScimToken(ctx, e.caller(e.owner), e.org, "Okta", 0, authz.RoleReader)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(raw, accounts.ScimPrefix) || len(raw) != len(accounts.ScimPrefix)+40 {
		t.Errorf("forma del token inesperada: %d caracteres", len(raw))
	}
	if string(tok.TokenHash) == raw || fmt.Sprintf("%x", tok.TokenHash) == raw {
		t.Error("solo debe guardarse el SHA-256, nunca el secreto")
	}
	if tok.DefaultRole != string(authz.RoleReader) {
		t.Errorf("rol por defecto: %s", tok.DefaultRole)
	}
	if max := tok.CreatedAt.Time.Add(accounts.ScimMaxTTL); tok.ExpiresAt.Time.After(max.Add(time.Second)) {
		t.Errorf("el vencimiento %v pasa de 90 días", tok.ExpiresAt.Time)
	}

	p, err := e.svc.ScimAuthenticate(ctx, "acme", raw, "198.51.100.9")
	if err != nil {
		t.Fatalf("un token vigente autentica: %v", err)
	}
	if p.Org.ID != e.org.ID || p.TokenID != tok.ID || p.DefaultRole != authz.RoleReader {
		t.Errorf("principal inesperado: %+v", p)
	}
	// El slug se compara sin mayúsculas ni espacios.
	if _, err := e.svc.ScimAuthenticate(ctx, " ACME ", raw, "198.51.100.9"); err != nil {
		t.Errorf("el slug no distingue mayúsculas: %v", err)
	}

	// Revocar: desde ese momento el mismo secreto ya no sirve, y revocar dos veces es «no existe».
	wantKind(t, e.svc.RevokeScimToken(ctx, e.caller(e.maint), e.org, tok.ID), accounts.KindForbidden, "un mantenedor no revoca")
	if err := e.svc.RevokeScimToken(ctx, e.caller(e.owner), e.org, tok.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.ScimAuthenticate(ctx, "acme", raw, "198.51.100.9"); !errors.Is(err, accounts.ErrScimUnauthorized) {
		t.Errorf("un token revocado no autentica: %v", err)
	}
	wantKind(t, e.svc.RevokeScimToken(ctx, e.caller(e.owner), e.org, tok.ID), accounts.KindNotFound, "revocar de nuevo")

	acts := e.auditActions(t)
	for _, want := range []string{audit.ScimTokenCreated + ":ok", audit.ScimTokenRevoked + ":ok", audit.ScimTokenRejected + ":denied"} {
		if !contains(acts, want) {
			t.Errorf("falta %s en la auditoría: %v", want, acts)
		}
	}
	for _, r := range e.auditRows(t, e.org) {
		if strings.Contains(string(r.Detail), raw) {
			t.Errorf("la auditoría no debe guardar el secreto del token (%s)", r.Action)
		}
	}
}

func TestScimTokenVencidoYMalFormado(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	_, raw, tok := e.scimPrincipal(t, e.org, e.owner)

	// Vence: se retrocede el reloj de la fila (la restricción exige expires_at > created_at).
	if _, err := e.pool.Exec(ctx, "UPDATE scim_tokens SET created_at = now() - interval '2 days', expires_at = now() - interval '1 day' WHERE id = $1", tok.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.ScimAuthenticate(ctx, "acme", raw, "198.51.100.9"); !errors.Is(err, accounts.ErrScimUnauthorized) {
		t.Errorf("un token vencido no autentica: %v", err)
	}
	// Un vencido no cuenta para el tope de vigentes.
	for i := 0; i < 5; i++ {
		if _, _, err := e.svc.CreateScimToken(ctx, e.caller(e.owner), e.org, fmt.Sprintf("t%d", i), 0, ""); err != nil {
			t.Fatalf("el token %d cabe (el vencido no cuenta): %v", i+1, err)
		}
	}
	_, _, err := e.svc.CreateScimToken(ctx, e.caller(e.owner), e.org, "uno más", 0, "")
	wantKind(t, err, accounts.KindConflict, "el sexto token vigente")

	bad := map[string]string{
		"vacío":                         "",
		"sin prefijo":                   strings.Repeat("a", 48),
		"prefijo de jh_pat_":            "jh_pat_" + secret.Random(41),
		"corto":                         accounts.ScimPrefix + "abc",
		"largo":                         accounts.ScimPrefix + secret.Random(60),
		"bien formado pero desconocido": accounts.ScimPrefix + secret.Random(40),
	}
	for name, v := range bad {
		if _, err := e.svc.ScimAuthenticate(ctx, "acme", v, "198.51.100.9"); !errors.Is(err, accounts.ErrScimUnauthorized) {
			t.Errorf("%s: debe ser ErrScimUnauthorized, fue %v", name, err)
		}
	}
	// Una organización que no existe responde igual: no revela cuáles hay.
	if _, err := e.svc.ScimAuthenticate(ctx, "no-existe", raw, "198.51.100.9"); !errors.Is(err, accounts.ErrScimUnauthorized) {
		t.Errorf("organización inexistente: %v", err)
	}
	if n := e.count(t, "SELECT count(*) FROM audit_events WHERE org_id = $1 AND action = $2 AND result = 'denied'", e.org.ID, audit.ScimTokenRejected); n != 1 {
		t.Errorf("solo el token vencido, que fue de la organización, deja rastro: %d registros", n)
	}
}

func TestScimAislamientoEntreOrganizaciones(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	otra := e.otraOrg(t)
	pAcme, rawAcme, _ := e.scimPrincipal(t, e.org, e.owner)
	pOtra, rawOtra, _ := e.scimPrincipal(t, otra, e.admin)

	// El token de una organización no vale en la otra, ni al revés.
	if _, err := e.svc.ScimAuthenticate(ctx, "otra", rawAcme, "198.51.100.9"); !errors.Is(err, accounts.ErrScimUnauthorized) {
		t.Errorf("el token de acme no vale en otra: %v", err)
	}
	if _, err := e.svc.ScimAuthenticate(ctx, "acme", rawOtra, "198.51.100.9"); !errors.Is(err, accounts.ErrScimUnauthorized) {
		t.Errorf("el token de otra no vale en acme: %v", err)
	}
	// Un token que no es de la organización no escribe en su auditoría: la llenaría cualquiera desde fuera.
	if n := e.count(t, "SELECT count(*) FROM audit_events WHERE org_id = $1 AND action = $2", otra.ID, audit.ScimTokenRejected); n != 0 {
		t.Errorf("un token ajeno escribió en la auditoría de otra: %d", n)
	}

	ana, err := e.svc.ScimCreateUser(ctx, pAcme, accounts.ScimUserInput{UserName: ptr("ana@acme.test"), ExternalID: ptr("00u-ana")})
	if err != nil {
		t.Fatal(err)
	}
	// Lo que SCIM de acme creó no se ve ni se toca desde otra.
	if us, total, err := e.svc.ScimListUsers(ctx, pOtra, accounts.ScimUserFilter{UserName: "ana@acme.test"}, 1, 50); err != nil || total != 0 || len(us) != 0 {
		t.Errorf("otra no ve a ana: total=%d err=%v", total, err)
	}
	if _, err := e.svc.ScimGetUser(ctx, pOtra, ana.ID); accounts.KindOf(err) != accounts.KindNotFound {
		t.Errorf("leer a ana desde otra: %v", err)
	}
	if _, err := e.svc.ScimUpdateUser(ctx, pOtra, ana.ID, accounts.ScimUserInput{Active: ptr(false)}); accounts.KindOf(err) != accounts.KindNotFound {
		t.Errorf("desactivar a ana desde otra: %v", err)
	}
	if err := e.svc.ScimDeactivateUser(ctx, pOtra, ana.ID); accounts.KindOf(err) != accounts.KindNotFound {
		t.Errorf("DELETE de ana desde otra: %v", err)
	}
	if e.memberRole(t, e.org, ana.ID) == "" {
		t.Error("ana sigue siendo miembro de acme tras los intentos desde otra")
	}
	if _, err := e.svc.ScimUpdateUser(ctx, pOtra, ana.ID, accounts.ScimUserInput{Role: ptr("maintainer")}); accounts.KindOf(err) != accounts.KindNotFound {
		t.Errorf("cambiar el rol de ana desde otra: %v", err)
	}

	// Los equipos tampoco cruzan.
	g, err := e.svc.ScimCreateGroup(ctx, pAcme, accounts.ScimGroupInput{DisplayName: ptr("Plataforma")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.ScimGetGroup(ctx, pOtra, g.ID); accounts.KindOf(err) != accounts.KindNotFound {
		t.Errorf("leer el grupo de acme desde otra: %v", err)
	}
	if err := e.svc.ScimDeleteGroup(ctx, pOtra, g.ID); accounts.KindOf(err) != accounts.KindNotFound {
		t.Errorf("borrar el grupo de acme desde otra: %v", err)
	}
	if _, err := e.svc.ScimUpdateGroup(ctx, pOtra, g.ID, accounts.ScimGroupInput{Add: []uuid.UUID{ana.ID}}); accounts.KindOf(err) != accounts.KindNotFound {
		t.Errorf("sumar gente al grupo de acme desde otra: %v", err)
	}
	if _, total, _ := e.svc.ScimListGroups(ctx, pOtra, accounts.ScimGroupFilter{}, 1, 50); total != 0 {
		t.Errorf("otra no ve grupos de acme: %d", total)
	}

	// Los eventos de cada organización son los suyos.
	for _, r := range e.auditRows(t, otra) {
		if strings.HasPrefix(r.Action, "scim.user.") || strings.HasPrefix(r.Action, "scim.group.") {
			t.Errorf("otra no debe tener auditoría de lo que SCIM hizo en acme: %s", r.Action)
		}
	}
	// El mismo userName puede existir en las dos organizaciones. «otra» no tiene verificado acme.test: enlaza a quien ya es miembro.
	if err := e.svc.AddMember(ctx, e.caller(e.admin), otra, ana.Handle, authz.RoleReader); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.ScimCreateUser(ctx, pOtra, accounts.ScimUserInput{UserName: ptr("ana@acme.test"), ExternalID: ptr("00u-ana")}); err != nil {
		t.Errorf("el mismo userName en otra organización es otra fila de enlace: %v", err)
	}
	// Revocar el token de una no afecta al de la otra.
	toks, err := e.svc.ScimTokens(ctx, e.caller(e.owner), e.org)
	if err != nil || len(toks) != 1 {
		t.Fatalf("tokens de acme: %v %v", toks, err)
	}
	if err := e.svc.RevokeScimToken(ctx, e.caller(e.owner), e.org, toks[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.ScimAuthenticate(ctx, "otra", rawOtra, "198.51.100.9"); err != nil {
		t.Errorf("el token de otra sigue vigente: %v", err)
	}
	// Un dueño de acme no ve ni revoca los tokens de otra.
	wantKind(t, e.svc.RevokeScimToken(ctx, e.caller(e.owner), otra, pOtra.TokenID), accounts.KindForbidden, "dueño de acme sobre tokens de otra")
	if _, err := e.svc.ScimTokens(ctx, e.caller(e.owner), otra); accounts.KindOf(err) != accounts.KindForbidden {
		t.Errorf("un dueño de acme no lista tokens de otra: %v", err)
	}
}

// Una persona con sesión y dos tokens: uno sin lista de proyectos y otro limitado a un proyecto de acme.
func (e *env) sesionYTokens(t *testing.T, u store.User, proj store.Project) (session []byte, free, scoped store.ApiToken) {
	t.Helper()
	ctx := context.Background()
	session = secret.Hash("sesion-" + u.Handle)
	if err := e.q.CreateSession(ctx, store.CreateSessionParams{ID: uuid.New(), TokenHash: session, UserID: u.ID,
		ExpiresAt: pgtype.Timestamptz{Time: time.Now().Add(24 * time.Hour), Valid: true}, UserAgent: "prueba", Ip: "203.0.113.7", Device: "Prueba"}); err != nil {
		t.Fatal(err)
	}
	mk := func(name string, projects []uuid.UUID) store.ApiToken {
		tok, err := e.q.CreateToken(ctx, store.CreateTokenParams{UserID: u.ID, Name: name, Prefix: "jh_pat_x", TokenHash: secret.Hash(name + u.Handle),
			Permissions: []string{"repo:read"}, ProjectIds: projects, CreatedBy: &u.ID,
			ExpiresAt: pgtype.Timestamptz{Time: time.Now().Add(24 * time.Hour), Valid: true}})
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	return session, mk("libre", nil), mk("de-acme", []uuid.UUID{proj.ID})
}

func (e *env) sessionAlive(t *testing.T, hash []byte) bool {
	t.Helper()
	_, err := e.q.GetSessionID(context.Background(), hash)
	return err == nil
}

func (e *env) tokenRevoked(t *testing.T, id uuid.UUID) bool {
	t.Helper()
	tok, err := e.q.GetToken(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return tok.RevokedAt.Valid
}

func TestScimBajaConActiveFalseConservaLosDatos(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	p, _, _ := e.scimPrincipal(t, e.org, e.owner)

	ana, err := e.svc.ScimCreateUser(ctx, p, accounts.ScimUserInput{UserName: ptr("ana@acme.test"), DisplayName: ptr("Ana"), ExternalID: ptr("00u-ana"), Role: ptr("maintainer")})
	if err != nil {
		t.Fatal(err)
	}
	if !ana.Active || ana.Role != "maintainer" || !ana.Managed {
		t.Fatalf("alta inesperada: %+v", ana)
	}
	// Ana aporta algo que debe sobrevivir: una cuenta con historia en un proyecto de la organización.
	if _, err := e.pool.Exec(ctx, "UPDATE projects SET created_by = $1 WHERE id = $2", ana.ID, e.proj.ID); err != nil {
		t.Fatal(err)
	}
	session, free, scoped := e.sesionYTokens(t, store.User{ID: ana.ID, Handle: ana.Handle}, e.proj)

	got, err := e.svc.ScimUpdateUser(ctx, p, ana.ID, accounts.ScimUserInput{Active: ptr(false)})
	if err != nil {
		t.Fatalf("active=false: %v", err)
	}
	if got.Active || got.Role != "maintainer" {
		t.Errorf("desactivada, con el rol guardado para volver: %+v", got)
	}
	if e.memberRole(t, e.org, ana.ID) != "" {
		t.Error("deja de ser miembro de la organización")
	}
	// SCIM actúa sobre la pertenencia, no sobre la cuenta: aunque no tenga otra organización, su sesión sigue.
	if !e.sessionAlive(t, session) {
		t.Error("la baja en una organización no cierra sus sesiones")
	}
	if e.tokenRevoked(t, free.ID) || !e.tokenRevoked(t, scoped.ID) {
		t.Error("se revoca el token limitado a proyectos de acme y solo ese")
	}
	// Los datos no se borran: la cuenta, su fila de enlace y lo que creó siguen.
	if u, err := e.q.GetUser(ctx, ana.ID); err != nil || u.Handle != ana.Handle || u.DisabledAt.Valid {
		t.Errorf("la cuenta sigue existiendo y activa en la instalación: %+v %v", u, err)
	}
	if e.count(t, "SELECT count(*) FROM scim_resources WHERE org_id = $1 AND user_id = $2 AND NOT active", e.org.ID, ana.ID) != 1 {
		t.Error("el enlace SCIM sigue, marcado como inactivo")
	}
	if e.count(t, "SELECT count(*) FROM projects WHERE id = $1 AND created_by = $2", e.proj.ID, ana.ID) != 1 {
		t.Error("el proyecto que creó sigue ahí")
	}
	var detail string
	for _, r := range e.auditRows(t, e.org) {
		if r.Action == audit.ScimUserDeactivate {
			if r.ActorKind != audit.ActorScim || r.TokenID == nil || *r.TokenID != p.TokenID {
				t.Errorf("la baja la hace el token SCIM: %+v", r)
			}
			detail = string(r.Detail)
		}
	}
	if !strings.Contains(detail, "sesiones_cerradas") || !strings.Contains(detail, "tokens_cortados") {
		t.Errorf("la auditoría cuenta lo revocado: %s", detail)
	}

	// Repetir la baja (o un DELETE) no falla ni vuelve a auditar.
	n := len(e.auditRows(t, e.org))
	if err := e.svc.ScimDeactivateUser(ctx, p, ana.ID); err != nil {
		t.Errorf("DELETE sobre una persona ya desactivada: %v", err)
	}
	if len(e.auditRows(t, e.org)) != n {
		t.Error("la baja repetida no se vuelve a anotar")
	}

	// Volver a activar la devuelve con el rol que tenía.
	back, err := e.svc.ScimUpdateUser(ctx, p, ana.ID, accounts.ScimUserInput{Active: ptr(true)})
	if err != nil {
		t.Fatal(err)
	}
	if !back.Active || e.memberRole(t, e.org, ana.ID) != "maintainer" {
		t.Errorf("reactivada con su rol: %+v", back)
	}
	// Los tokens revocados siguen revocados: reactivar no los resucita.
	if !e.tokenRevoked(t, scoped.ID) {
		t.Error("reactivar no devuelve los tokens")
	}
}

func TestScimBajaConOtraOrganizacionConservaLoDemas(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	otra := e.otraOrg(t)
	p, _, _ := e.scimPrincipal(t, e.org, e.owner)

	ana, err := e.svc.ScimCreateUser(ctx, p, accounts.ScimUserInput{UserName: ptr("ana@acme.test")})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AddMember(ctx, e.caller(e.admin), otra, ana.Handle, authz.RoleContributor); err != nil {
		t.Fatal(err)
	}
	session, free, scoped := e.sesionYTokens(t, store.User{ID: ana.ID, Handle: ana.Handle}, e.proj)

	if err := e.svc.ScimDeactivateUser(ctx, p, ana.ID); err != nil {
		t.Fatal(err)
	}
	if e.memberRole(t, e.org, ana.ID) != "" || e.memberRole(t, otra, ana.ID) != string(authz.RoleContributor) {
		t.Error("sale de acme y sigue en otra")
	}
	if !e.sessionAlive(t, session) {
		t.Error("su sesión sigue: aún tiene otra organización")
	}
	if e.tokenRevoked(t, free.ID) {
		t.Error("el token sin lista de proyectos sigue valiendo para lo demás")
	}
	if !e.tokenRevoked(t, scoped.ID) {
		t.Error("el token limitado a proyectos de acme se revoca")
	}
}

func TestScimNoCreaNiDegradaDuenos(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	p, _, _ := e.scimPrincipal(t, e.org, e.owner)

	// Crear con el rol de dueño: se rechaza, y no queda ni la cuenta ni el miembro.
	_, err := e.svc.ScimCreateUser(ctx, p, accounts.ScimUserInput{UserName: ptr("jefa@acme.test"), Role: ptr("owner")})
	wantKind(t, err, accounts.KindInvalid, "alta con rol owner")
	if _, err := e.q.GetUserByHandle(ctx, "jefa"); err == nil {
		t.Error("el alta rechazada no debe dejar la cuenta")
	}
	// Un rol que no existe tampoco.
	_, err = e.svc.ScimCreateUser(ctx, p, accounts.ScimUserInput{UserName: ptr("otro@acme.test"), Role: ptr("superadmin")})
	wantKind(t, err, accounts.KindInvalid, "rol inexistente")

	// Enlazar a un dueño existente por correo es posible, pero SCIM no puede degradarlo ni desactivarlo.
	email := "dueno@acme.test"
	if err := e.q.SetUserEmail(ctx, store.SetUserEmailParams{ID: e.owner.ID, Email: &email}); err != nil {
		t.Fatal(err)
	}
	linked, err := e.svc.ScimCreateUser(ctx, p, accounts.ScimUserInput{UserName: ptr("dueno@acme.test"), ExternalID: ptr("00u-dueno"), Role: ptr("reader")})
	if err != nil {
		t.Fatalf("enlazar al dueño por correo: %v", err)
	}
	if linked.ID != e.owner.ID || linked.Role != string(authz.RoleOwner) || !linked.Active {
		t.Errorf("el alta sobre un dueño lo enlaza y no le cambia el rol: %+v", linked)
	}
	if e.memberRole(t, e.org, e.owner.ID) != string(authz.RoleOwner) {
		t.Fatal("sigue siendo dueño")
	}
	for name, in := range map[string]accounts.ScimUserInput{
		"active=false":   {Active: ptr(false)},
		"rol reader":     {Role: ptr("reader")},
		"rol maintainer": {Role: ptr("maintainer")},
	} {
		_, err := e.svc.ScimUpdateUser(ctx, p, e.owner.ID, in)
		wantKind(t, err, accounts.KindForbidden, "degradar al dueño con "+name)
	}
	wantKind(t, e.svc.ScimDeactivateUser(ctx, p, e.owner.ID), accounts.KindForbidden, "DELETE sobre el dueño")
	// Dar el rol de dueño a quien no lo es.
	ana, err := e.svc.ScimCreateUser(ctx, p, accounts.ScimUserInput{UserName: ptr("ana@acme.test")})
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.ScimUpdateUser(ctx, p, ana.ID, accounts.ScimUserInput{Role: ptr("owner")})
	wantKind(t, err, accounts.KindInvalid, "ascender a dueño por SCIM")
	if e.memberRole(t, e.org, ana.ID) == string(authz.RoleOwner) {
		t.Error("SCIM no hace dueños")
	}
	// Repetir el rol de dueño tal como está no cambia nada y no falla.
	if _, err := e.svc.ScimUpdateUser(ctx, p, e.owner.ID, accounts.ScimUserInput{Role: ptr("owner")}); err != nil {
		t.Errorf("dejar al dueño como está: %v", err)
	}
	// Un token SCIM nunca nace con el rol de dueño.
	_, _, err = e.svc.CreateScimToken(ctx, e.caller(e.owner), e.org, "otro", 0, authz.RoleOwner)
	wantKind(t, err, accounts.KindInvalid, "token con rol por defecto owner")
}

func TestScimEnlacePorCorreoSinDuplicar(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	p, _, _ := e.scimPrincipal(t, e.org, e.owner)

	// Una cuenta que ya existía en la instalación, con su correo, y que no es de acme.
	email := "Lola.Mora@Acme.Test"
	lola := e.newUser(t, "lola")
	if err := e.q.SetUserEmail(ctx, store.SetUserEmailParams{ID: lola.ID, Email: &email}); err != nil {
		t.Fatal(err)
	}
	before := e.count(t, "SELECT count(*) FROM users")

	got, err := e.svc.ScimCreateUser(ctx, p, accounts.ScimUserInput{UserName: ptr("lola.mora@acme.test"), ExternalID: ptr("00u-lola"), DisplayName: ptr("Otro Nombre")})
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != lola.ID {
		t.Fatalf("debe enlazar la cuenta existente, no crear otra: %+v", got)
	}
	if e.count(t, "SELECT count(*) FROM users") != before {
		t.Error("no se crean cuentas nuevas")
	}
	if e.count(t, "SELECT count(*) FROM users WHERE lower(email) = 'lola.mora@acme.test'") != 1 {
		t.Error("el correo sigue en una sola cuenta")
	}
	if got.Managed || !got.Linked || !got.Active || e.memberRole(t, e.org, lola.ID) != string(authz.RoleContributor) {
		t.Errorf("enlazada, no gestionada, activa y con el rol por defecto del token: %+v", got)
	}
	// Una cuenta que SCIM no creó conserva su nombre: el proveedor no la renombra.
	if _, err := e.svc.ScimUpdateUser(ctx, p, lola.ID, accounts.ScimUserInput{DisplayName: ptr("Renombrada"), Email: ptr("otro@acme.test")}); err != nil {
		t.Fatal(err)
	}
	if u, _ := e.q.GetUser(ctx, lola.ID); u.DisplayName != "lola" || u.Email == nil || !strings.EqualFold(*u.Email, "lola.mora@acme.test") {
		t.Errorf("SCIM no cambia nombre ni correo de una cuenta que no creó: %+v", u)
	}

	// Repetir el alta es un conflicto (409), por userName y por externalId, y no crea nada.
	_, err = e.svc.ScimCreateUser(ctx, p, accounts.ScimUserInput{UserName: ptr("lola.mora@acme.test")})
	wantKind(t, err, accounts.KindConflict, "mismo userName")
	_, err = e.svc.ScimCreateUser(ctx, p, accounts.ScimUserInput{UserName: ptr("otra@acme.test"), ExternalID: ptr("00u-lola")})
	wantKind(t, err, accounts.KindConflict, "mismo externalId")
	if e.count(t, "SELECT count(*) FROM users") != before {
		t.Error("los conflictos no dejan cuentas")
	}
	// Con el correo en otra capitalización también es la misma cuenta.
	_, err = e.svc.ScimCreateUser(ctx, p, accounts.ScimUserInput{UserName: ptr("otro-nombre"), Email: ptr("LOLA.MORA@acme.test")})
	wantKind(t, err, accounts.KindConflict, "mismo correo con otras mayúsculas")

	// Un correo nuevo crea la cuenta una sola vez; el segundo proveedor (otra organización) la enlaza en vez de duplicarla.
	nueva, err := e.svc.ScimCreateUser(ctx, p, accounts.ScimUserInput{UserName: ptr("nuevo@acme.test")})
	if err != nil || !nueva.Managed {
		t.Fatalf("alta nueva: %+v %v", nueva, err)
	}
	otra := e.otraOrg(t)
	pOtra, _, _ := e.scimPrincipal(t, otra, e.admin)
	// «otra» no tiene verificado acme.test: ni enlaza esa cuenta ni crea una segunda.
	_, err = e.svc.ScimCreateUser(ctx, pOtra, accounts.ScimUserInput{UserName: ptr("nuevo@acme.test")})
	wantKind(t, err, accounts.KindForbidden, "enlazar un correo de un dominio ajeno")
	if e.memberRole(t, otra, nueva.ID) != "" || e.count(t, "SELECT count(*) FROM users WHERE lower(email) = 'nuevo@acme.test'") != 1 {
		t.Error("la cuenta no entra en «otra» sin consentirlo")
	}
	// Dos altas con handles que chocan reciben nombres de cuenta distintos.
	a, err := e.svc.ScimCreateUser(ctx, p, accounts.ScimUserInput{UserName: ptr("sam@uno.test")})
	if err != nil {
		t.Fatal(err)
	}
	b, err := e.svc.ScimCreateUser(ctx, p, accounts.ScimUserInput{UserName: ptr("sam@dos.test")})
	if err != nil {
		t.Fatal(err)
	}
	if a.ID == b.ID || a.Handle == b.Handle {
		t.Errorf("handles repetidos: %s y %s", a.Handle, b.Handle)
	}
}

func TestScimCuotaDeMiembros(t *testing.T) {
	e := newEnv(t) // 4 personas; el plan Gratis deja 5
	e.cloud(t)
	ctx := context.Background()
	p, _, _ := e.scimPrincipal(t, e.org, e.owner)

	if _, err := e.svc.ScimCreateUser(ctx, p, accounts.ScimUserInput{UserName: ptr("cabe@acme.test")}); err != nil {
		t.Fatalf("la quinta persona cabe: %v", err)
	}
	_, err := e.svc.ScimCreateUser(ctx, p, accounts.ScimUserInput{UserName: ptr("sobra@acme.test")})
	e.wantQuota(t, err, "members", "sexta persona por SCIM")
	if _, gerr := e.q.GetUserByHandle(ctx, "sobra"); gerr == nil {
		t.Error("la rechazada no debe dejar cuenta ni miembro")
	}
	if e.count(t, "SELECT count(*) FROM scim_resources WHERE org_id = $1 AND user_name = 'sobra@acme.test'", e.org.ID) != 0 {
		t.Error("la rechazada no deja enlace")
	}
	// Alta sin activar (active=false) no gasta plaza: queda enlazada pero fuera.
	off, err := e.svc.ScimCreateUser(ctx, p, accounts.ScimUserInput{UserName: ptr("fuera@acme.test"), Active: ptr(false)})
	if err != nil {
		t.Fatalf("una cuenta inactiva no gasta plaza: %v", err)
	}
	if off.Active || e.memberRole(t, e.org, off.ID) != "" {
		t.Errorf("inactiva y sin membresía: %+v", off)
	}
	// Activarla con el cupo lleno se rechaza y sigue inactiva; al liberar una plaza, cabe.
	_, err = e.svc.ScimUpdateUser(ctx, p, off.ID, accounts.ScimUserInput{Active: ptr(true)})
	e.wantQuota(t, err, "members", "reactivar con el cupo lleno")
	if e.memberRole(t, e.org, off.ID) != "" {
		t.Error("no entra si no cabe")
	}
	cabe, err := e.q.GetUserByHandle(ctx, "cabe")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.ScimDeactivateUser(ctx, p, cabe.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.ScimUpdateUser(ctx, p, off.ID, accounts.ScimUserInput{Active: ptr(true)}); err != nil {
		t.Errorf("con una plaza libre cabe: %v", err)
	}
}

func TestScimGruposNoAscienden(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	p, _, _ := e.scimPrincipal(t, e.org, e.owner)

	ana, err := e.svc.ScimCreateUser(ctx, p, accounts.ScimUserInput{UserName: ptr("ana@acme.test")})
	if err != nil {
		t.Fatal(err)
	}
	g, err := e.svc.ScimCreateGroup(ctx, p, accounts.ScimGroupInput{DisplayName: ptr("Plataforma"), SetMembers: &[]uuid.UUID{ana.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Members) != 1 || g.Members[0].ID != ana.ID {
		t.Fatalf("miembros del grupo: %+v", g.Members)
	}
	// Una persona de fuera de la organización no entra en un equipo por SCIM.
	_, err = e.svc.ScimUpdateGroup(ctx, p, g.ID, accounts.ScimGroupInput{Add: []uuid.UUID{e.outsider.ID}})
	if err == nil {
		t.Error("quien no es miembro de la organización no se suma a un grupo")
	}
	// Desactivar a la persona la saca de sus equipos.
	if err := e.svc.ScimDeactivateUser(ctx, p, ana.ID); err != nil {
		t.Fatal(err)
	}
	got, err := e.svc.ScimGetGroup(ctx, p, g.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Members) != 0 {
		t.Errorf("la baja la saca del grupo: %+v", got.Members)
	}
}

// En la nube la petición SCIM solo ve su organización: sin mirar fuera, la baja cerraba las sesiones y revocaba los tokens de
// quien sigue en otra.
func TestScimBajaEnLaNubeVeLasOtrasOrganizaciones(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	otra := e.otraOrg(t)
	p, _, _ := e.scimPrincipal(t, e.org, e.owner)
	ana, err := e.svc.ScimCreateUser(ctx, p, accounts.ScimUserInput{UserName: ptr("ana@acme.test")})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AddMember(ctx, e.caller(e.admin), otra, ana.Handle, authz.RoleContributor); err != nil {
		t.Fatal(err)
	}
	session, free, _ := e.sesionYTokens(t, store.User{ID: ana.ID, Handle: ana.Handle}, e.proj)

	app := dbtest.CloudPool(t, e.pool)
	nube := accounts.New(app, authz.New(store.New(app)))
	if err := nube.ScimDeactivateUser(rls.WithOrg(ctx, e.org.ID), p, ana.ID); err != nil {
		t.Fatal(err)
	}
	if e.memberRole(t, e.org, ana.ID) != "" {
		t.Error("sale de acme")
	}
	if !e.sessionAlive(t, session) || e.tokenRevoked(t, free.ID) {
		t.Error("sigue en otra organización: ni se cierran sus sesiones ni se revocan sus tokens")
	}
}
