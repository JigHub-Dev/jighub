package authz_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/store"
)

func TestParseNetwork(t *testing.T) {
	for in, want := range map[string]string{
		"203.0.113.7": "203.0.113.7/32", "198.51.100.77/24": "198.51.100.0/24", "2001:db8::1": "2001:db8::1/128",
		"2001:DB8:1::/48": "2001:db8:1::/48", "::ffff:203.0.113.7": "203.0.113.7/32", "::ffff:198.51.100.0/120": "198.51.100.0/24",
	} {
		p, err := authz.ParseNetwork(in)
		if err != nil || p.String() != want {
			t.Errorf("%q: %v %v, se esperaba %s", in, p, err, want)
		}
	}
	for _, bad := range []string{"", "hola", "203.0.113", "203.0.113.7/33", "fe80::1%en0", "::ffff:198.51.100.0/80", "203.0.113.7:80"} {
		if p, err := authz.ParseNetwork(bad); err == nil {
			t.Errorf("%q no es un rango y salió %v", bad, p)
		}
	}
}

func TestInNetworks(t *testing.T) {
	list := []string{"198.51.100.0/24", "2001:db8::/32"}
	for addr, want := range map[string]bool{
		"198.51.100.9": true, "198.51.100.9:443": true, "[::ffff:198.51.100.9]:443": true, "2001:db8::5": true,
		"198.51.101.9": false, "2001:db9::5": false, "": false, "no-es": false,
	} {
		if got := authz.InNetworks(authz.ParseClientAddr(addr), list); got != want {
			t.Errorf("%q: %v", addr, got)
		}
	}
}

func (w *world) limit(t *testing.T, org store.Organization, networks ...string) {
	t.Helper()
	if err := w.q.UpsertOrgNetworks(context.Background(), store.UpsertOrgNetworksParams{OrgID: org.ID, Cidrs: networks, UpdatedBy: &w.owner.ID}); err != nil {
		t.Fatal(err)
	}
}

func inside() context.Context {
	return authz.WithOrigin(context.Background(), "198.51.100.7:4000")
}

func outside() context.Context {
	return authz.WithOrigin(context.Background(), "203.0.113.9:4000")
}

func TestRedesRecortanAQuienTieneConQueEntrar(t *testing.T) {
	w := newWorld(t)
	w.limit(t, w.org, "198.51.100.0/24")
	owner := authz.ActorOf(w.owner)
	org := authz.OrgRes(w.org.ID)

	for _, c := range []struct {
		what string
		ctx  context.Context
		u    store.User
		act  authz.Action
		res  authz.Resource
		want bool
	}{
		{"dueño dentro", inside(), w.owner, authz.OrgSettings, org, true},
		{"dueño dentro con IPv4 mapeada", authz.WithOrigin(context.Background(), "[::ffff:198.51.100.7]:1"), w.owner, authz.OrgSettings, org, true},
		{"dueño fuera", outside(), w.owner, authz.OrgSettings, org, false},
		{"dueño fuera ni siquiera toca la política de seguridad", outside(), w.owner, authz.OrgSecurity, org, false},
		{"dirección ilegible", authz.WithOrigin(context.Background(), "?"), w.owner, authz.OrgSettings, org, false},
		{"sin petición, un trabajo en segundo plano", context.Background(), w.owner, authz.OrgSettings, org, true},
		{"fuera, lo público se ve", outside(), w.owner, authz.ProjectRead, authz.ProjectRes(w.pub), true},
		{"fuera, lo interno no", outside(), w.owner, authz.ProjectRead, authz.ProjectRes(w.internal), false},
		{"fuera, lo privado no", outside(), w.teamer, authz.ProjectRead, authz.ProjectRes(w.priv), false},
		{"fuera, escribir en lo público no", outside(), w.contrib, authz.ProjectLand, authz.ProjectRes(w.pub), false},
		{"dentro, el del equipo entra", inside(), w.teamer, authz.ProjectRead, authz.ProjectRes(w.priv), true},
	} {
		if got := w.az.Can(c.ctx, authz.ActorOf(c.u), c.act, c.res); got != c.want {
			t.Errorf("%s: %v", c.what, got)
		}
	}

	d, err := w.az.Decide(outside(), owner, authz.OrgSettings, org)
	if err != nil || d.Allowed || d.Reason != authz.NetworkBlocked {
		t.Errorf("la razón dice que es la red: %+v %v", d, err)
	}
	if role, err := w.az.OrgRole(outside(), owner, w.org.ID); err != nil || role != authz.RoleNone {
		t.Errorf("fuera no hay rol: %q %v", role, err)
	}
	if w.az.Member(outside(), owner, authz.ProjectRes(w.pub)) {
		t.Error("fuera no se es «de los miembros» ni en lo público")
	}

	// La administración de la instalación también se recorta en la organización, pero no en la instalación.
	admin := authz.ActorOf(w.outsider)
	admin.Admin = true
	if w.az.Can(outside(), admin, authz.OrgSettings, org) {
		t.Error("la administración no entra en la organización desde fuera")
	}
	if !w.az.Can(outside(), admin, authz.InstanceRead, authz.Resource{Kind: authz.KindInstance}) {
		t.Error("la administración de la instalación, que es la salida, sigue abierta")
	}

	// Un token no salta el límite.
	tok := owner.WithToken(authz.TokenScope{Permissions: map[authz.Action]bool{authz.ProjectRead: true}})
	if w.az.Can(outside(), tok, authz.ProjectRead, authz.ProjectRes(w.priv)) {
		t.Error("el token desde fuera no lee lo privado")
	}
	if !w.az.Can(inside(), tok, authz.ProjectRead, authz.ProjectRes(w.priv)) {
		t.Error("el token desde dentro sí")
	}

	// Las listas siguen la misma regla.
	ids := func(ctx context.Context) map[uuid.UUID]bool {
		list, err := w.az.VisibleProjects(ctx, owner)
		if err != nil {
			t.Fatal(err)
		}
		out := map[uuid.UUID]bool{}
		for _, p := range list {
			out[p.ID] = true
		}
		return out
	}
	if got := ids(outside()); !got[w.pub.ID] || got[w.priv.ID] || got[w.internal.ID] {
		t.Errorf("lista desde fuera: %v", got)
	}
	if got := ids(inside()); !got[w.priv.ID] {
		t.Errorf("lista desde dentro: %v", got)
	}
}

func TestRedesDeUnaOrganizacionNoTocanOtra(t *testing.T) {
	w := newWorld(t)
	w.limit(t, w.org, "198.51.100.0/24")
	if err := w.q.UpsertOrgMember(context.Background(), store.UpsertOrgMemberParams{OrgID: w.oth.ID, UserID: w.owner.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	ctx := outside()
	if !w.az.Can(ctx, authz.ActorOf(w.owner), authz.ProjectRead, authz.ProjectRes(w.otherPriv)) {
		t.Error("la otra organización no limita nada")
	}
	if w.az.Can(ctx, authz.ActorOf(w.owner), authz.ProjectRead, authz.ProjectRes(w.priv)) {
		t.Error("la limitada sí, en la misma petición")
	}
	got := authz.Rejections(ctx)
	if len(got) != 1 || got[0].Org != w.org.ID || got[0].Account != w.owner.ID {
		t.Errorf("se apunta solo lo rechazado: %+v", got)
	}
}

func TestRedesPreguntarPorOtraCuenta(t *testing.T) {
	w := newWorld(t)
	w.limit(t, w.org, "198.51.100.0/24")
	res := authz.ProjectRes(w.priv)

	// Con la petición identificada como de alguien sin vínculo, preguntar por el dueño no lo recorta.
	ctx := outside()
	authz.Identify(ctx, w.outsider.ID)
	if !w.az.Can(ctx, authz.ActorOf(w.owner), authz.ProjectRead, res) {
		t.Error("por otra cuenta se pregunta sin la red de quien pide")
	}
	// Por sí misma, sí.
	ctx = outside()
	authz.Identify(ctx, w.owner.ID)
	if w.az.Can(ctx, authz.ActorOf(w.owner), authz.ProjectRead, res) {
		t.Error("quien pide se recorta")
	}
	// Sin nadie identificado (una máquina, un gancho), se recorta a cualquiera; WithoutOrigin pregunta en general.
	if w.az.Can(outside(), authz.ActorOf(w.owner), authz.ProjectRead, res) {
		t.Error("sin identificar se recorta")
	}
	if !w.az.Can(authz.WithoutOrigin(outside()), authz.ActorOf(w.owner), authz.ProjectRead, res) {
		t.Error("sin origen no hay recorte")
	}
}

// Quien no tiene ningún vínculo con la organización no pierde lo que ya podía hacer en lo público.
func TestRedesNoTocanAQuienNoEsDeLaOrganizacion(t *testing.T) {
	w := newWorld(t)
	before := w.az.Can(outside(), authz.ActorOf(w.outsider), authz.ProjectComment, authz.ProjectRes(w.pub))
	w.limit(t, w.org, "198.51.100.0/24")
	if got := w.az.Can(outside(), authz.ActorOf(w.outsider), authz.ProjectComment, authz.ProjectRes(w.pub)); got != before {
		t.Errorf("comentar en lo público: %v, antes %v", got, before)
	}
}
