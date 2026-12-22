package tokens_test

import (
	"context"
	"strconv"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/citrust"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// Ataques contra la identidad de CI: quien se va deja una política que apunta a su propio repositorio.

// casa deja a Beto de dueño y a Ana manteniendo la organización, con una política hacia un agente de la organización.
func casa(t *testing.T) (*ciEnv, store.TrustPolicy) {
	t.Helper()
	c := newCIEnv(t)
	ctx := context.Background()
	for u, role := range map[store.User]string{c.other: "owner", c.person: "maintainer"} {
		if err := c.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: c.org.ID, UserID: u.ID, Role: role}); err != nil {
			t.Fatal(err)
		}
	}
	bot, err := c.acc.CreateAgent(ctx, c.caller(c.other), accounts.AgentInput{Handle: "casa", Org: &c.org})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: c.org.ID, ProjectID: c.priv.ID, UserID: &bot.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	pol := c.policy(t, func(in *accounts.CIPolicyInput) { in.AgentHandle = bot.Handle })
	if _, oe := c.swap(c.tok(t, nil), nil); oe != nil {
		t.Fatalf("la política recién creada debe valer: %v", oe)
	}
	return c, pol
}

func (c *ciEnv) closed(t *testing.T, why string) {
	t.Helper()
	if _, oe := c.swap(c.tok(t, nil), nil); oe == nil || oe.Code != "invalid_grant" {
		t.Errorf("%s: el CI sigue obteniendo token (%v)", why, oe)
	}
}

func (c *ciEnv) confirm(t *testing.T, pol store.TrustPolicy) {
	t.Helper()
	if err := c.acc.ConfirmCITrust(context.Background(), c.caller(c.other), c.target(), pol.ID); err != nil {
		t.Fatalf("confirmar: %v", err)
	}
	if _, oe := c.swap(c.tok(t, nil), nil); oe != nil {
		t.Errorf("confirmada por quien puede, debe valer: %v", oe)
	}
}

func TestCIDeQuienFueSacadaNoCanjea(t *testing.T) {
	c, pol := casa(t)
	ctx := context.Background()
	if err := c.acc.RemoveMember(ctx, c.caller(c.other), c.org, c.person.ID); err != nil {
		t.Fatal(err)
	}
	c.closed(t, "sacada")
	// Volver a admitirla no le devuelve la política.
	if err := c.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: c.org.ID, UserID: c.person.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	c.closed(t, "readmitida sin confirmar")
	c.confirm(t, pol)
}

func TestCIReactivarLaCuentaNoDevuelveLaPolitica(t *testing.T) {
	c, pol := casa(t)
	ctx := context.Background()
	if _, err := c.pool.Exec(ctx, "UPDATE users SET is_instance_admin = true WHERE id = $1", c.other.ID); err != nil {
		t.Fatal(err)
	}
	admin, err := c.q.GetUser(ctx, c.other.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, off := range []bool{true, false} {
		if _, err := c.acc.AdminSetDisabled(ctx, c.caller(admin), c.person.Handle, off); err != nil {
			t.Fatal(err)
		}
	}
	c.closed(t, "reactivada")
	c.confirm(t, pol)
}

func TestCIQuienBajaDeRolNoConservaLaPolitica(t *testing.T) {
	c, _ := casa(t)
	if err := c.acc.SetMemberRole(context.Background(), c.caller(c.other), c.org, c.person.ID, "contributor"); err != nil {
		t.Fatal(err)
	}
	c.closed(t, "ya no administra agentes de la organización")
}

func TestCISinCreadoraOCaducadaPideConfirmacion(t *testing.T) {
	c, pol := casa(t)
	ctx := context.Background()
	if _, err := c.pool.Exec(ctx, "UPDATE trust_policies SET created_by = NULL WHERE id = $1", pol.ID); err != nil {
		t.Fatal(err)
	}
	c.closed(t, "sin creadora conocida")
	c.confirm(t, pol)
	if _, err := c.pool.Exec(ctx, "UPDATE trust_policies SET expires_at = now() - interval '1 second' WHERE id = $1", pol.ID); err != nil {
		t.Fatal(err)
	}
	c.closed(t, "caducada")
	c.confirm(t, pol)
}

// Ataque: otra organización copia el `sub` y la audiencia para hacer ambigua, o tapar, la política de la víctima.
func TestCIOtraOrganizacionNoPuedeDenegar(t *testing.T) {
	c, pol := casa(t)
	ctx := context.Background()
	otra, err := c.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "atacante", Name: "Atacante"})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if _, err := c.pool.Exec(ctx, `INSERT INTO trust_policies (org_id, name, issuer, audience, conditions, agent_id, permissions, created_by)
			SELECT $1, 'copia-' || $2::text, issuer, audience, conditions, agent_id, permissions, created_by FROM trust_policies WHERE id = $3`,
			otra.ID, strconv.Itoa(i), pol.ID); err != nil {
			t.Fatal(err)
		}
	}
	if _, oe := c.swap(c.tok(t, nil), nil); oe != nil {
		t.Errorf("las copias de otra organización tapan la propia: %v", oe)
	}
	if _, oe := c.swap(c.tok(t, nil), func(r *tokens.ExchangeRequest) { r.Org = "atacante" }); oe == nil {
		t.Error("las copias no valen en su organización: nadie allí responde por ellas")
	}
	if _, oe := c.swap(c.tok(t, nil), func(r *tokens.ExchangeRequest) { r.Org = "" }); oe == nil || oe.Code != "invalid_request" {
		t.Errorf("sin organización no se mira ninguna política: %v", oe)
	}
}

// Una política caducada o sin nadie que responda no hace ambigua a la que sí vale.
func TestCILasQueNoValenNoCuentan(t *testing.T) {
	c, pol := casa(t)
	ctx := context.Background()
	for _, set := range []string{"now() - interval '1 second', created_by", "expires_at, NULL"} {
		if _, err := c.pool.Exec(ctx, `INSERT INTO trust_policies (org_id, project_id, name, issuer, audience, conditions, agent_id, permissions, expires_at, created_by)
			SELECT org_id, project_id, 'vieja-' || gen_random_uuid()::text, issuer, audience, conditions, agent_id, permissions, `+set+` FROM trust_policies WHERE id = $1`,
			pol.ID); err != nil {
			t.Fatal(err)
		}
	}
	if _, oe := c.swap(c.tok(t, nil), nil); oe != nil {
		t.Errorf("una caducada y una sin creadora hacen ambigua a la buena: %v", oe)
	}
}

func TestCIRenovarNoReactivaUnaPausada(t *testing.T) {
	c, pol := casa(t)
	ctx := context.Background()
	if err := c.acc.SetCITrustEnabled(ctx, c.caller(c.other), c.target(), pol.ID, false); err != nil {
		t.Fatal(err)
	}
	if err := c.acc.ConfirmCITrust(ctx, c.caller(c.other), c.target(), pol.ID); err != nil {
		t.Fatal(err)
	}
	c.closed(t, "pausada y renovada")
}

// Ataque: quien mantiene otro proyecto de la misma organización copia `sub` y audiencia para volver ambigua la política ajena.
func TestCIOtroProyectoNoPuedeDenegar(t *testing.T) {
	c, pol := casa(t)
	ctx := context.Background()
	if err := c.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: c.org.ID, ProjectID: c.pub.ID, UserID: &pol.AgentID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.pool.Exec(ctx, `INSERT INTO trust_policies (org_id, project_id, name, issuer, audience, conditions, agent_id, permissions, created_by)
		SELECT org_id, $1, 'en-otro', issuer, audience, conditions, agent_id, permissions, $2 FROM trust_policies WHERE id = $3`,
		c.pub.ID, c.other.ID, pol.ID); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{c.priv.Slug, c.pub.Slug} {
		if _, oe := c.swap(c.tok(t, nil), func(r *tokens.ExchangeRequest) { r.Project = p }); oe != nil {
			t.Errorf("%s: la política del otro proyecto estorba: %v", p, oe)
		}
	}
	if _, oe := c.swap(c.tok(t, nil), func(r *tokens.ExchangeRequest) { r.Project = "" }); oe == nil {
		t.Error("sin proyecto solo valen las políticas de toda la organización, y no hay ninguna")
	}
}

// La organización ve en su auditoría por qué falla su CI aunque no haya ninguna política vigente.
func TestCIElFalloSinPoliticaVigenteSeVeEnLaOrganizacion(t *testing.T) {
	c, pol := casa(t)
	if _, err := c.pool.Exec(context.Background(), "UPDATE trust_policies SET expires_at = now() - interval '1 second' WHERE id = $1", pol.ID); err != nil {
		t.Fatal(err)
	}
	c.closed(t, "caducada")
	if c.count(t, "SELECT count(*) FROM audit_events WHERE action = 'ci.exchange' AND result = 'denied' AND org_id = $1", c.org.ID) != 1 {
		t.Error("el rechazo no quedó en la auditoría de la organización")
	}
}

// Ataque: un JWT basura con el nombre de la víctima no escribe en su auditoría, y uno bien firmado tiene tope.
func TestCINadieLlenaLaAuditoriaAjena(t *testing.T) {
	c, _ := casa(t)
	count := func() int {
		return c.count(t, "SELECT count(*) FROM audit_events WHERE action = 'ci.exchange' AND result = 'denied' AND org_id = $1", c.org.ID)
	}
	junk := b64.EncodeToString([]byte(`{"alg":"none"}`)) + "." + b64.EncodeToString([]byte(`{"iss":"`+c.idp.srv.URL+`"}`)) + "."
	for range 3 {
		c.swap(junk, nil)
	}
	c.swap(c.tok(t, func(m map[string]any) { m["aud"] = "https://otro.example.com" }), nil)
	if n := count(); n != 0 {
		t.Errorf("sin firma y audiencia válidas no se apunta en la organización: %d", n)
	}
	for range 80 {
		c.swap(c.tok(t, func(m map[string]any) { m["sub"] = "repo:otro/repo:ref:refs/heads/main" }), nil)
	}
	// Los iguales se agrupan: una línea por motivo distinto (hasta 20 por ventana) y el resto en el resumen.
	if n := count(); n < 1 || n > 20 {
		t.Errorf("tope de rechazos apuntados: %d", n)
	}
}

// Quien mantiene un proyecto no suplanta con la suya la política de toda la organización.
func TestCILaDeLaOrganizacionMandaSobreLaDelProyecto(t *testing.T) {
	c, pol := casa(t)
	ctx := context.Background()
	if err := c.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: c.org.ID, UserID: pol.AgentID, Role: "reader"}); err != nil {
		t.Fatal(err)
	}
	var org string
	if err := c.pool.QueryRow(ctx, `INSERT INTO trust_policies (org_id, name, issuer, audience, conditions, agent_id, permissions, created_by)
		SELECT org_id, 'de-todos', issuer, audience, conditions, agent_id, permissions, $1 FROM trust_policies WHERE id = $2 RETURNING id::text`,
		c.other.ID, pol.ID).Scan(&org); err != nil {
		t.Fatal(err)
	}
	resp, oe := c.swap(c.tok(t, nil), nil)
	if oe != nil {
		t.Fatal(oe)
	}
	if got := c.verify(t, resp.AccessToken).ClientID; got != "ci:"+org {
		t.Errorf("manda la de la organización, salió %s", got)
	}
}

// Ataque: quien responde por una política baja de rol (o pierde lo que tuviera) y se lo devuelven: la política queda caducada y
// no revive. Al bajar de rol la caduca la base en la misma escritura; lo que se pierde por otro camino lo caduca el barrido.
func TestCIElBarridoRecuerdaQueDejoDeValer(t *testing.T) {
	c, pol := casa(t)
	ctx := context.Background()
	az := authz.New(c.q)
	sweep := func(want int, when string) {
		t.Helper()
		if n, err := citrust.ExpireStale(ctx, c.q, az, &c.org.ID); err != nil || n != want {
			t.Fatalf("%s: el barrido caduca %d, debía %d (%v)", when, n, want, err)
		}
	}
	role := func(u uuid.UUID, r string) {
		t.Helper()
		if err := c.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: c.org.ID, UserID: u, Role: r}); err != nil {
			t.Fatal(err)
		}
	}
	sweep(0, "con su creadora en orden")

	role(*pol.CreatedBy, "reader")
	if live, err := c.q.ListCurrentTrustPolicies(ctx, &c.org.ID); err != nil || len(live) != 0 {
		t.Fatalf("al bajar de rol queda caducada en el acto, sin esperar al barrido: %d vigentes (%v)", len(live), err)
	}
	role(*pol.CreatedBy, "owner")
	if _, oe := c.swap(c.tok(t, nil), nil); oe == nil {
		t.Error("al devolverle el rol la política revivió")
	}

	// Sin cambio de rol que avise a la base: la fila de miembro desaparece y lo tiene que ver el barrido.
	c.confirm(t, pol)
	sweep(0, "recién confirmada")
	if _, err := c.pool.Exec(ctx, "DELETE FROM org_members WHERE org_id = $1 AND user_id = $2", c.org.ID, c.other.ID); err != nil {
		t.Fatal(err)
	}
	sweep(1, "quien la confirmó ya no está")
	role(c.other.ID, "owner")
	if _, oe := c.swap(c.tok(t, nil), nil); oe == nil {
		t.Error("al volver a admitirla la política revivió")
	}
}
