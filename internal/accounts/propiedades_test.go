package accounts_test

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

func TestPropiedadesDeProyecto(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	list := accounts.PropertyInput{Name: "criticidad", Kind: accounts.PropertyList, Options: []string{" alta ", "", "baja\r"}}

	// Definir es de una persona dueña, con su sesión.
	_, err := e.svc.CreateProperty(ctx, e.caller(e.maint), e.org, list)
	wantKind(t, err, accounts.KindForbidden, "un mantenedor no define")
	_, err = e.svc.CreateProperty(ctx, e.caller(e.outsider), e.org, list)
	wantKind(t, err, accounts.KindForbidden, "quien no es de la organización tampoco")
	withToken := e.caller(e.owner)
	withToken.Actor = withToken.Actor.WithToken(authz.TokenScope{Permissions: map[authz.Action]bool{authz.OrgSettings: true, authz.ProjectSettings: true}})
	_, err = e.svc.CreateProperty(ctx, withToken, e.org, list)
	wantKind(t, err, accounts.KindForbidden, "ni con un token")

	crit, err := e.svc.CreateProperty(ctx, e.caller(e.owner), e.org, list)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(crit.Options, ",") != "alta,baja" {
		t.Fatalf("valores de la lista: %q", crit.Options)
	}
	team, err := e.svc.CreateProperty(ctx, e.caller(e.owner), e.org, accounts.PropertyInput{Name: "equipo", Kind: accounts.PropertyText})
	if err != nil {
		t.Fatal(err)
	}
	for what, in := range map[string]accounts.PropertyInput{
		"sin nombre":       {Kind: accounts.PropertyText},
		"con dos puntos":   {Name: "a:b", Kind: accounts.PropertyText},
		"nombre largo":     {Name: strings.Repeat("a", accounts.MaxPropertyName+1), Kind: accounts.PropertyText},
		"con salto":        {Name: "a\nb", Kind: accounts.PropertyText},
		"marca invisible":  {Name: "a\u202eb", Kind: accounts.PropertyText},
		"clase rara":       {Name: "x", Kind: "numero"},
		"lista sin valor":  {Name: "x", Kind: accounts.PropertyList},
		"valor repetido":   {Name: "x", Kind: accounts.PropertyList, Options: []string{"a", "A"}},
		"demasiados valor": {Name: "x", Kind: accounts.PropertyList, Options: distinct(accounts.MaxPropertyOptions + 1)},
	} {
		_, err := e.svc.CreateProperty(ctx, e.caller(e.owner), e.org, in)
		wantKind(t, err, accounts.KindInvalid, what)
	}
	_, err = e.svc.CreateProperty(ctx, e.caller(e.owner), e.org, accounts.PropertyInput{Name: "Equipo", Kind: accounts.PropertyText})
	wantKind(t, err, accounts.KindConflict, "nombre repetido")

	// Poner: administrar el proyecto y ser de la organización.
	set := func(u store.User, v map[uuid.UUID]string) error {
		return e.svc.SetProjectProperties(ctx, e.caller(u), e.proj, v)
	}
	one := map[uuid.UUID]string{team.ID: "pagos"}
	wantKind(t, set(e.reader, one), accounts.KindForbidden, "un lector de la organización no administra el proyecto")
	if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: e.org.ID, ProjectID: e.proj.ID, UserID: &e.outsider.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	wantKind(t, set(e.outsider, one), accounts.KindForbidden, "un colaborador externo que administra el proyecto tampoco")
	wantKind(t, set(e.maint, map[uuid.UUID]string{crit.ID: "media"}), accounts.KindInvalid, "fuera de la lista")
	wantKind(t, set(e.maint, map[uuid.UUID]string{team.ID: "pagos", uuid.New(): "x"}), accounts.KindNotFound, "propiedad que no existe")
	wantKind(t, set(e.maint, map[uuid.UUID]string{team.ID: strings.Repeat("a", accounts.MaxPropertyValue+1)}), accounts.KindInvalid, "valor largo")

	values := func() map[uuid.UUID]string {
		all, err := accounts.ProjectPropertyValues(ctx, e.q, e.org.ID, []uuid.UUID{e.proj.ID})
		if err != nil {
			t.Fatal(err)
		}
		return all[e.proj.ID]
	}
	if len(values()) != 0 {
		t.Fatalf("lo rechazado no deja nada: %v", values())
	}
	if err := set(e.maint, map[uuid.UUID]string{crit.ID: "ALTA", team.ID: "pagos"}); err != nil {
		t.Fatal(err)
	}
	if got := values(); got[crit.ID] != "alta" || got[team.ID] != "pagos" {
		t.Fatalf("valores: %v", got)
	}
	if !accounts.MatchProperties(values(), map[uuid.UUID]string{team.ID: "PAGOS"}) || accounts.MatchProperties(values(), map[uuid.UUID]string{team.ID: "pagos", crit.ID: "baja"}) {
		t.Fatal("el filtro no distingue mayúsculas y pide todas")
	}
	if n := e.count(t, "SELECT count(*) FROM audit_events WHERE action = 'project.properties.changed'"); n != 1 {
		t.Fatalf("auditoría: %d", n)
	}

	// Cambiar solo las mayúsculas conserva; quitar el valor de la lista lo borra.
	if err := e.svc.UpdateProperty(ctx, e.caller(e.owner), e.org, crit.ID, accounts.PropertyInput{Name: "criticidad", Options: []string{"Alta", "baja"}}); err != nil {
		t.Fatal(err)
	}
	if got := values()[crit.ID]; got != "Alta" {
		t.Fatalf("mayúsculas: %q", got)
	}
	wantKind(t, e.svc.UpdateProperty(ctx, e.caller(e.maint), e.org, crit.ID, accounts.PropertyInput{Name: "c", Options: []string{"x"}}), accounts.KindForbidden, "un mantenedor no cambia")
	wantKind(t, e.svc.DeleteProperty(ctx, e.caller(e.maint), e.org, crit.ID), accounts.KindForbidden, "ni borra")
	if err := e.svc.UpdateProperty(ctx, e.caller(e.owner), e.org, crit.ID, accounts.PropertyInput{Name: "criticidad", Options: []string{"baja"}}); err != nil {
		t.Fatal(err)
	}
	if _, set := values()[crit.ID]; set {
		t.Fatal("el valor quitado de la lista sigue puesto")
	}
	if err := set(e.maint, map[uuid.UUID]string{team.ID: ""}); err != nil {
		t.Fatal(err)
	}
	if len(values()) != 0 {
		t.Fatalf("quitar: %v", values())
	}

	// Un proyecto que cambia de organización no se lleva sus valores.
	if err := set(e.maint, one); err != nil {
		t.Fatal(err)
	}
	other := e.otraOrgConRol(t, authz.RoleOwner)
	// La propiedad de otra organización no se toca desde esta.
	wantKind(t, e.svc.DeleteProperty(ctx, e.caller(e.admin), other, team.ID), accounts.KindNotFound, "propiedad ajena")
	if _, err := e.svc.TransferProject(ctx, e.caller(e.owner), e.proj, other, e.proj.Slug); err != nil {
		t.Fatal(err)
	}
	if n := e.count(t, "SELECT count(*) FROM project_property_values"); n != 0 {
		t.Fatalf("valores tras el traspaso: %d", n)
	}

	// Tope de propiedades: ya hay dos.
	for i := 2; i < accounts.MaxOrgProperties; i++ {
		if _, err := e.svc.CreateProperty(ctx, e.caller(e.owner), e.org, accounts.PropertyInput{Name: "p" + strconv.Itoa(i), Kind: accounts.PropertyText}); err != nil {
			t.Fatal(err)
		}
	}
	_, err = e.svc.CreateProperty(ctx, e.caller(e.owner), e.org, accounts.PropertyInput{Name: "una más", Kind: accounts.PropertyText})
	wantKind(t, err, accounts.KindInvalid, "tope de propiedades")
}

// El valor por omisión es de los proyectos que nacen; una obligatoria no se deja vacía y se sabe a quién le falta.
func TestPropiedadesObligatoriasYPorOmision(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.caller(e.owner)
	list := func(def string) accounts.PropertyInput {
		return accounts.PropertyInput{Name: "criticidad", Kind: accounts.PropertyList, Options: []string{"alta", "baja"}, Required: true, Default: def}
	}
	_, err := e.svc.CreateProperty(ctx, owner, e.org, list("media"))
	wantKind(t, err, accounts.KindInvalid, "por omisión fuera de la lista")
	_, err = e.svc.CreateProperty(ctx, owner, e.org, accounts.PropertyInput{Name: "x", Kind: accounts.PropertyText, Default: "a\nb"})
	wantKind(t, err, accounts.KindInvalid, "por omisión con salto de línea")
	crit, err := e.svc.CreateProperty(ctx, owner, e.org, list("BAJA"))
	if err != nil {
		t.Fatal(err)
	}
	if !crit.Required || crit.DefaultValue != "baja" {
		t.Fatalf("definición: %+v", crit)
	}
	team, err := e.svc.CreateProperty(ctx, owner, e.org, accounts.PropertyInput{Name: "equipo", Kind: accounts.PropertyText, Required: true})
	if err != nil {
		t.Fatal(err)
	}
	values := func(p store.Project) map[uuid.UUID]string {
		all, err := accounts.ProjectPropertyValues(ctx, e.q, p.OrgID, []uuid.UUID{p.ID})
		if err != nil {
			t.Fatal(err)
		}
		return all[p.ID]
	}
	missing := func(p store.Project) string {
		defs, err := e.q.ListOrgProperties(ctx, p.OrgID)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(accounts.MissingProperties(defs, values(p)), ",")
	}
	// Lo que ya existía no cambia.
	if got := values(e.proj); len(got) != 0 || missing(e.proj) != "criticidad,equipo" {
		t.Fatalf("el que ya estaba: %v, faltan %q", got, missing(e.proj))
	}
	// Uno nuevo nace con el valor por omisión; a la obligatoria sin él no se le inventa nada y no impide crear.
	nuevo, err := e.svc.CreateProject(ctx, e.alta(e.maint), e.org, "nuevo", "Nuevo", "", "nuevo", authz.VisPrivate)
	if err != nil {
		t.Fatal(err)
	}
	if got := values(nuevo); got[crit.ID] != "baja" || len(got) != 1 || missing(nuevo) != "equipo" {
		t.Fatalf("el nuevo: %v, faltan %q", got, missing(nuevo))
	}
	if !accounts.MatchProperties(values(nuevo), map[uuid.UUID]string{team.ID: ""}) || accounts.MatchProperties(values(nuevo), map[uuid.UUID]string{crit.ID: ""}) {
		t.Fatal("el filtro sin valor")
	}

	// Una obligatoria no se deja vacía, tenga o no valor, y entonces no entra nada.
	set := func(v map[uuid.UUID]string) error {
		return e.svc.SetProjectProperties(ctx, e.caller(e.maint), nuevo, v)
	}
	wantKind(t, set(map[uuid.UUID]string{crit.ID: " "}), accounts.KindInvalid, "vaciar una puesta")
	wantKind(t, set(map[uuid.UUID]string{crit.ID: "alta", team.ID: ""}), accounts.KindInvalid, "dejar vacía una sin poner")
	if got := values(nuevo)[crit.ID]; got != "baja" {
		t.Fatalf("entró a medias: %q", got)
	}
	if err := set(map[uuid.UUID]string{team.ID: "pagos"}); err != nil {
		t.Fatal(err)
	}
	if missing(nuevo) != "" {
		t.Fatalf("faltan: %q", missing(nuevo))
	}

	// Quitar de la lista el valor por omisión pide cambiarlo también; cambiarlo no toca los que ya hay.
	wantKind(t, e.svc.UpdateProperty(ctx, owner, e.org, crit.ID, accounts.PropertyInput{Name: "criticidad", Options: []string{"alta"}, Default: "baja"}),
		accounts.KindInvalid, "por omisión que se quita")
	if err := e.svc.UpdateProperty(ctx, owner, e.org, crit.ID, accounts.PropertyInput{Name: "criticidad", Options: []string{"Alta", "baja"}, Default: "alta"}); err != nil {
		t.Fatal(err)
	}
	if got := values(nuevo)[crit.ID]; got != "baja" {
		t.Fatalf("el valor por omisión no es retroactivo: %q", got)
	}
	// Sin marcar ya se puede vaciar.
	if err := set(map[uuid.UUID]string{crit.ID: ""}); err != nil {
		t.Fatal(err)
	}

	// Un traspaso no es un alta: no recibe los valores por omisión de la organización que lo recibe.
	other := e.otraOrgConRol(t, authz.RoleOwner)
	if _, err := e.pool.Exec(ctx, `INSERT INTO org_properties (org_id, name, kind, default_value) VALUES ($1, 'zona', 'text', 'sur')`, other.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.TransferProject(ctx, owner, nuevo, other, nuevo.Slug); err != nil {
		t.Fatal(err)
	}
	if n := e.count(t, "SELECT count(*) FROM project_property_values"); n != 0 {
		t.Fatalf("valores tras el traspaso: %d", n)
	}
}

// distinct son n valores distintos.
func distinct(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = "v" + strconv.Itoa(i)
	}
	return out
}
