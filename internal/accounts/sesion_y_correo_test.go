package accounts_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/secret"
	"jighub/internal/store"
)

// sesionWeb abre una sesión de u en la que demostró quién es hace `hours` horas, y da el contexto de sus peticiones.
func (e *env) sesionWeb(t *testing.T, u store.User, name string, hours int) context.Context {
	t.Helper()
	hash := secret.Hash("edad-" + name)
	if err := e.q.CreateSession(context.Background(), store.CreateSessionParams{ID: uuid.New(), TokenHash: hash, UserID: u.ID,
		ExpiresAt: pgtype.Timestamptz{Time: time.Now().Add(24 * time.Hour), Valid: true}, UserAgent: "prueba", Ip: "203.0.113.7", Device: "Prueba"}); err != nil {
		t.Fatal(err)
	}
	e.exec(t, "UPDATE sessions SET created_at = now() - ($2::int * interval '1 hour') WHERE token_hash = $1", hash, hours)
	return authz.WithSession(context.Background(), hash)
}

func TestDuracionMaximaDeLaSesion(t *testing.T) {
	e := newEnv(t)
	az := authz.New(e.q)
	lee := func(ctx context.Context, u store.User, org store.Organization) bool {
		return az.Can(ctx, authz.ActorOf(u), authz.OrgRead, authz.OrgRes(org.ID))
	}
	duenoViejo, duenoNuevo := e.sesionWeb(t, e.owner, "dueno-viejo", 30), e.sesionWeb(t, e.owner, "dueno-nuevo", 0)
	viejo, nuevo := e.sesionWeb(t, e.reader, "lector-viejo", 30), e.sesionWeb(t, e.reader, "lector-nuevo", 1)
	otra, err := e.svc.CreateOrg(context.Background(), e.caller(e.admin), "otra", "Otra", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AddMember(context.Background(), e.caller(e.admin), otra, e.reader.Handle, authz.RoleReader); err != nil {
		t.Fatal(err)
	}
	pon := func(ctx context.Context, u store.User, hours int) error {
		return e.svc.SetSessionMaxHours(ctx, e.caller(u), e.org, hours)
	}

	if !lee(viejo, e.reader, e.org) {
		t.Fatal("sin límite, la sesión vieja abre la organización")
	}
	wantKind(t, pon(e.sesionWeb(t, e.maint, "mante", 0), e.maint, 8), accounts.KindForbidden, "un mantenedor no lo pone")
	wantKind(t, pon(e.sesionWeb(t, e.outsider, "fuera", 0), e.outsider, 8), accounts.KindForbidden, "ni alguien de fuera")
	wantKind(t, pon(duenoNuevo, e.owner, 1), accounts.KindInvalid, "menos de dos horas no")
	wantKind(t, pon(duenoViejo, e.owner, 8), accounts.KindInvalid, "no puede ponerlo quien se quedaría fuera")
	conToken := e.caller(e.owner)
	conToken.Actor.Token = &authz.TokenScope{}
	if err := e.svc.SetSessionMaxHours(duenoNuevo, conToken, e.org, 8); err == nil {
		t.Fatal("con un token no se cambia")
	}
	if err := pon(duenoNuevo, e.owner, 8); err != nil {
		t.Fatal(err)
	}
	e.org, err = e.q.GetOrgBySlug(context.Background(), e.org.Slug)
	if err != nil || e.org.SessionMaxHours != 8 {
		t.Fatalf("guardado: %d (%v)", e.org.SessionMaxHours, err)
	}

	if lee(viejo, e.reader, e.org) {
		t.Fatal("la sesión pasada no abre la organización")
	}
	if az.Can(viejo, authz.ActorOf(e.reader), authz.ProjectRead, authz.ProjectRes(e.proj)) {
		t.Fatal("ni sus proyectos")
	}
	if !lee(nuevo, e.reader, e.org) {
		t.Fatal("la reciente sí")
	}
	if !lee(viejo, e.reader, otra) {
		t.Fatal("lo que no es de esa organización no cambia")
	}
	// Los tokens no miran la sesión, y la sesión de una persona no dice nada de otra.
	actor := authz.ActorOf(e.reader)
	actor.Token = &authz.TokenScope{}
	if old, err := az.SessionTooOld(viejo, actor, e.org.ID); err != nil || old {
		t.Fatalf("un token no tiene sesión que caducar: %v %v", old, err)
	}
	if old, err := az.SessionTooOld(viejo, authz.ActorOf(e.owner), e.org.ID); err != nil || old {
		t.Fatalf("la sesión es de otra persona: %v %v", old, err)
	}
	if old, err := az.SessionTooOld(viejo, authz.ActorOf(e.outsider), e.org.ID); err != nil || old {
		t.Fatalf("quien no tiene nada allí no cambia: %v %v", old, err)
	}
	// Confirmar quién es vuelve a abrir, sin cerrar ni perder la sesión.
	e.exec(t, "UPDATE sessions SET confirmed_at = now() WHERE token_hash = $1", authz.SessionHashFrom(viejo))
	if !lee(viejo, e.reader, e.org) {
		t.Fatal("recién confirmada, abre")
	}
	e.exec(t, "UPDATE sessions SET confirmed_at = NULL WHERE token_hash = $1", authz.SessionHashFrom(viejo))

	wantKind(t, pon(viejo, e.reader, 0), accounts.KindForbidden, "quien no es dueño no lo quita")
	// El dueño con la sesión pasada llega a la pestaña Seguridad y lo apaga.
	if !az.Can(duenoViejo, authz.ActorOf(e.owner), authz.OrgSecurity, authz.OrgRes(e.org.ID)) {
		t.Fatal("la pestaña Seguridad no la frena la política")
	}
	if err := pon(duenoViejo, e.owner, 0); err != nil {
		t.Fatal(err)
	}
	if !lee(viejo, e.reader, e.org) {
		t.Fatal("apagado, la sesión vieja vuelve a abrir")
	}
}

func TestCorreoSoloADominiosQuienLoEnciende(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	pon := func(u store.User, on bool) error {
		return e.svc.SetMailVerifiedDomainsOnly(ctx, e.caller(u), e.org, on)
	}
	correo := func(address string) {
		t.Helper()
		if err := e.q.SetUserEmail(ctx, store.SetUserEmailParams{ID: e.owner.ID, Email: &address}); err != nil {
			t.Fatal(err)
		}
	}

	wantKind(t, pon(e.owner, true), accounts.KindInvalid, "sin dominio verificado no se enciende")
	e.verificar(t, e.org, "acme.test")
	wantKind(t, pon(e.maint, true), accounts.KindForbidden, "un mantenedor no la enciende")
	wantKind(t, pon(e.outsider, true), accounts.KindForbidden, "ni alguien de fuera")
	correo("dueno@otra.test")
	wantKind(t, pon(e.owner, true), accounts.KindInvalid, "quien la enciende se quedaría sin avisos")
	correo("dueno@acme.test")
	if err := pon(e.owner, true); err != nil {
		t.Fatal(err)
	}
	cur, err := e.q.GetOrgBySlug(ctx, e.org.Slug)
	if err != nil || !cur.MailVerifiedDomainsOnly {
		t.Fatalf("encendida: %v (%v)", cur.MailVerifiedDomainsOnly, err)
	}
	domains, err := e.q.ListOrgDomains(ctx, e.org.ID)
	if err != nil || len(domains) != 1 {
		t.Fatalf("dominios: %+v (%v)", domains, err)
	}
	wantKind(t, e.svc.RemoveOrgDomain(ctx, e.caller(e.owner), e.org, domains[0].ID), accounts.KindInvalid, "el último dominio no se quita con la regla puesta")
	wantKind(t, pon(e.outsider, false), accounts.KindForbidden, "alguien de fuera no la apaga")
	if err := pon(e.owner, false); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.RemoveOrgDomain(ctx, e.caller(e.owner), e.org, domains[0].ID); err != nil {
		t.Fatalf("apagada, se quita: %v", err)
	}
}
