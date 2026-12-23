package trunks_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/dbtest"
	"jighub/internal/store"
	"jighub/internal/trunks"
)

func TestParsePatterns(t *testing.T) {
	got, err := trunks.ParsePatterns([]string{" V* ", "@produccion", "", "v*", "*-final"})
	if err != nil || !slices.Equal(got, []string{"*-final", "produccion", "v*"}) {
		t.Fatalf("patrones: %v %v", got, err)
	}
	for _, bad := range []string{"v?", "v[0-9]", "1.*", "a/b", `v\*`, strings.Repeat("a", 65)} {
		if _, err := trunks.ParsePatterns([]string{bad}); err == nil {
			t.Errorf("%q no debería servir", bad)
		}
	}
	many := make([]string, trunks.MaxProtected+1)
	for i := range many {
		many[i] = "a" + strings.Repeat("x", i)
	}
	if _, err := trunks.ParsePatterns(many); err == nil {
		t.Error("pasó el tope")
	}
	if p, ok := trunks.ProtectedBy(got, "V1.0"); !ok || p != "v*" {
		t.Errorf("V1.0: %q %v", p, ok)
	}
	if _, ok := trunks.ProtectedBy(got, "estable"); ok {
		t.Error("estable no está protegido")
	}
}

// Un agente endurece la lista de marcadores protegidos, pero no la relaja; una persona sí.
func TestAgentOnlyHardensProtected(t *testing.T) {
	pool := dbtest.Pool(t)
	q := store.New(pool)
	ctx := context.Background()
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jig", Name: "jig", JigdProject: "jig", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "marta", DisplayName: "marta"})
	if err != nil {
		t.Fatal(err)
	}
	a, err := q.CreateAgent(ctx, store.CreateAgentParams{Handle: "bot", DisplayName: "Bot", ResponsibleUserID: &u.ID})
	if err != nil {
		t.Fatal(err)
	}
	person := trunks.Actor{Kind: "user", ID: &u.ID, Name: u.Handle, ResponsibleID: &u.ID}
	agent := trunks.Actor{Kind: "agent", ID: &a.ID, Name: a.Handle, ResponsibleID: &u.ID}
	s := trunks.New(q, &fakeJig{})

	save := func(who trunks.Actor, list ...string) {
		t.Helper()
		if _, err := s.SaveProtected(ctx, p, who, list); err != nil {
			t.Fatalf("%s %v: %v", who.Name, list, err)
		}
	}
	refused := func(list ...string) {
		t.Helper()
		before, _ := s.Protected(ctx, p.ID)
		_, err := s.SaveProtected(ctx, p, agent, list)
		var te *trunks.Error
		if !errors.As(err, &te) || te.Code != "Forbidden" || !strings.Contains(te.Msg, "persona") {
			t.Errorf("el agente con %v: %v", list, err)
		}
		if now, _ := s.Protected(ctx, p.ID); !slices.Equal(now, before) {
			t.Errorf("negado con %v, pero cambió: %v", list, now)
		}
	}

	save(agent, "v1*") // sin lista todavía: añadir
	save(agent, "v1*", "produccion")
	save(agent, "v*", "produccion") // v* cubre lo que protegía v1*
	refused("produccion")           // quitar
	refused("v1*", "produccion")    // estrechar
	refused("v*x", "produccion")
	refused()
	// Lo que añadió una persona tampoco se lo lleva una lista que el agente leyó antes.
	save(person, "v*", "produccion", "estable")
	refused("v*", "produccion", "nuevo")
	save(person, "v1*")
	save(person)

	// La escritura no pisa una lista distinta de la que se comprobó.
	save(person, "v*")
	n, err := q.ReplaceProtectedMarkers(ctx, store.ReplaceProtectedMarkersParams{ProjectID: p.ID, Patterns: []string{}, Seen: []string{}})
	if err != nil || n != 0 {
		t.Errorf("con una lista vieja: %d %v", n, err)
	}
}

// Borrar un marcador quema su nombre en jig: un agente no borra ninguno, protegido o no; una persona sí.
func TestAgentDoesNotDeleteMarkers(t *testing.T) {
	pool := dbtest.Pool(t)
	q := store.New(pool)
	ctx := context.Background()
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jig", Name: "jig", JigdProject: "jig", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "marta", DisplayName: "marta"})
	if err != nil {
		t.Fatal(err)
	}
	a, err := q.CreateAgent(ctx, store.CreateAgentParams{Handle: "bot", DisplayName: "Bot", ResponsibleUserID: &u.ID})
	if err != nil {
		t.Fatal(err)
	}
	s := trunks.New(q, &fakeJig{})
	person := trunks.Actor{Kind: "user", ID: &u.ID, Name: u.Handle, ResponsibleID: &u.ID}
	if err := s.CreateMarker(ctx, p, person, "estable", "moving", 3, "x"); err != nil {
		t.Fatal(err)
	}
	var te *trunks.Error
	err = s.DeleteMarker(ctx, p, trunks.Actor{Kind: "agent", ID: &a.ID, Name: a.Handle, ResponsibleID: &u.ID}, "estable", "x")
	if !errors.As(err, &te) || te.Code != "Forbidden" || !strings.Contains(te.Msg, "persona") {
		t.Errorf("el agente: %v", err)
	}
	if err := s.DeleteMarker(ctx, p, person, "estable", "x"); err != nil {
		t.Errorf("la persona: %v", err)
	}
}

// Solo quien mantiene crea, mueve o borra un nombre protegido, también al publicar una versión (EnsureFixedTag).
func TestProtectedMarkers(t *testing.T) {
	pool := dbtest.Pool(t)
	q := store.New(pool)
	ctx := context.Background()
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jig", Name: "jig", JigdProject: "jig", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	account := func(handle string, role authz.Role) trunks.Actor {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
		if err != nil {
			t.Fatal(err)
		}
		if err := q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: p.ID, UserID: &u.ID, Role: string(role)}); err != nil {
			t.Fatal(err)
		}
		return trunks.Actor{Kind: "user", ID: &u.ID, Name: handle, ResponsibleID: &u.ID}
	}
	maint, contrib := account("marta", authz.RoleMaintainer), account("mario", authz.RoleContributor)
	f := &fakeJig{}
	s := trunks.New(q, f)
	if _, err := s.SaveProtected(ctx, p, maint, []string{"v*", "produccion"}); err != nil {
		t.Fatal(err)
	}

	forbidden := func(what string, err error) {
		t.Helper()
		var te *trunks.Error
		if !errors.As(err, &te) || te.Code != "Forbidden" {
			t.Errorf("%s: %v", what, err)
		}
	}
	forbidden("crear", s.CreateMarker(ctx, p, contrib, "v1", "fixed", 3, "x"))
	forbidden("publicar", s.EnsureFixedTag(ctx, p, contrib, "v1", 3, "Versión v1"))
	if err := s.CreateMarker(ctx, p, maint, "produccion", "moving", 3, "x"); err != nil {
		t.Fatal(err)
	}
	forbidden("mover", s.MoveMarker(ctx, p, contrib, "produccion", 4, "x"))
	forbidden("borrar", s.DeleteMarker(ctx, p, contrib, "produccion", "x"))
	if err := s.CreateMarker(ctx, p, contrib, "estable", "moving", 3, "x"); err != nil {
		t.Errorf("un nombre libre: %v", err)
	}
	if err := s.MoveMarker(ctx, p, maint, "produccion", 4, "x"); err != nil {
		t.Errorf("quien mantiene: %v", err)
	}
	// Un token de quien mantiene sin project.settings no hereda la excepción.
	u, err := q.GetUser(ctx, *maint.ID)
	if err != nil {
		t.Fatal(err)
	}
	narrow := authz.ActorOf(u)
	narrow.Token = &authz.TokenScope{Permissions: map[authz.Action]bool{authz.ProjectRead: true, authz.ProjectLand: true}}
	withToken := authz.WithActor(ctx, func() authz.Actor { return narrow })
	forbidden("token corto", s.MoveMarker(withToken, p, maint, "produccion", 5, "x"))

	// Sin patrones vuelve a ser libre.
	if _, err := s.SaveProtected(ctx, p, maint, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteMarker(ctx, p, contrib, "produccion", "x"); err != nil {
		t.Errorf("sin protección: %v", err)
	}
}

// flakyRoles falla una sola lectura de permisos: la que hace «left».
type flakyRoles struct {
	store.Querier
	left *int
}

func (f flakyRoles) fail() error {
	if *f.left--; *f.left == 0 {
		return errors.New("base caída")
	}
	return nil
}

func (f flakyRoles) GetUser(ctx context.Context, id uuid.UUID) (store.User, error) {
	if err := f.fail(); err != nil {
		return store.User{}, err
	}
	return f.Querier.GetUser(ctx, id)
}

func (f flakyRoles) GetProjectByID(ctx context.Context, id uuid.UUID) (store.Project, error) {
	if err := f.fail(); err != nil {
		return store.Project{}, err
	}
	return f.Querier.GetProjectByID(ctx, id)
}

func (f flakyRoles) GetOrgMemberRole(ctx context.Context, arg store.GetOrgMemberRoleParams) (string, error) {
	if err := f.fail(); err != nil {
		return "", err
	}
	return f.Querier.GetOrgMemberRole(ctx, arg)
}

func (f flakyRoles) RolesOfUserOnProject(ctx context.Context, arg store.RolesOfUserOnProjectParams) ([]string, error) {
	if err := f.fail(); err != nil {
		return nil, err
	}
	return f.Querier.RolesOfUserOnProject(ctx, arg)
}

// No poder comprobar el permiso es un fallo, no una negativa: con una negativa la publicación programada se quita.
func TestProtectedNameReadFailureIsNotARefusal(t *testing.T) {
	pool := dbtest.Pool(t)
	q := store.New(pool)
	ctx := context.Background()
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jig", Name: "jig", JigdProject: "jig", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "marta", DisplayName: "marta"})
	if err != nil {
		t.Fatal(err)
	}
	if err := q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: p.ID, UserID: &u.ID, Role: string(authz.RoleMaintainer)}); err != nil {
		t.Fatal(err)
	}
	who := trunks.Actor{Kind: "user", ID: &u.ID, Name: u.Handle, ResponsibleID: &u.ID}
	if _, err := trunks.New(q, &fakeJig{}).SaveProtected(ctx, p, who, []string{"v*"}); err != nil {
		t.Fatal(err)
	}
	for n := 1; ; n++ {
		left := n
		err := trunks.New(flakyRoles{q, &left}, &fakeJig{}).GuardName(ctx, p, who, "v1")
		if trunks.IsUserError(err) {
			t.Fatalf("con la lectura %d caída se negó: %v", n, err)
		}
		if left > 0 {
			return
		}
	}
}
