package jigdauth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

type issuerEnv struct {
	iss                                 *Issuer
	q                                   *store.Queries
	ana, beto, mara, bot, orgbot, fuera store.User
	mio, ajeno                          store.Project
}

func newIssuerEnv(t *testing.T) *issuerEnv {
	t.Helper()
	ctx := context.Background()
	master := make([]byte, 32)
	_, _ = rand.Read(master)
	q := store.New(dbtest.Pool(t))
	keys, err := tokens.NewKeyring(ctx, q, master)
	if err != nil {
		t.Fatal(err)
	}
	e := &issuerEnv{q: q, iss: &Issuer{Iss: "https://jighub.test", Aud: "https://jigd.test", Accounts: q, Authz: authz.New(q)}}
	e.iss.SetKeys(keys)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	org, err := q.CreateOrg(ctx, store.CreateOrgParams{Slug: "equipo", Name: "Equipo"})
	must(err)
	project := func(org uuid.UUID, slug, jigdName string) store.Project {
		p, err := q.CreateProject(ctx, store.CreateProjectParams{OrgID: org, Slug: slug, Name: slug, JigdProject: jigdName, Visibility: "public"})
		must(err)
		return p
	}
	e.mio, e.ajeno = project(org.ID, "mio", "mio"), project(org.ID, "ajeno", "ajeno")
	for _, u := range []struct {
		handle string
		u      *store.User
	}{{"ana", &e.ana}, {"beto", &e.beto}, {"mara", &e.mara}, {"fuera", &e.fuera}} {
		*u.u, err = q.CreateUser(ctx, store.CreateUserParams{Handle: u.handle, DisplayName: u.handle})
		must(err)
	}
	e.bot, err = q.CreateAgent(ctx, store.CreateAgentParams{Handle: "bot", DisplayName: "bot", ResponsibleUserID: &e.ana.ID})
	must(err)
	e.orgbot, err = q.CreateAgent(ctx, store.CreateAgentParams{Handle: "orgbot", DisplayName: "orgbot", ResponsibleOrgID: &org.ID})
	must(err)
	for u, role := range map[*store.User]string{&e.ana: "contributor", &e.mara: "maintainer", &e.bot: "maintainer", &e.orgbot: "contributor", &e.fuera: "maintainer"} {
		must(q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: e.mio.ID, UserID: &u.ID, Role: role}))
	}
	must(q.SetUserDisabled(ctx, store.SetUserDisabledParams{ID: e.fuera.ID, DisabledAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}))
	e.fuera.DisabledAt = pgtype.Timestamptz{Time: time.Now(), Valid: true}
	return e
}

func as(a authz.Actor) context.Context {
	return authz.WithActor(context.Background(), func() authz.Actor { return a })
}

type claims struct {
	Sub         string `json:"sub"`
	Kind        string `json:"kind"`
	Human       string `json:"human"`
	Responsible string `json:"responsible"`
	Scope       string `json:"scope"`
	ActAs       string `json:"act_as"`
	// Un mapa o nada: con otra forma jig da el token por inválido.
	ProjectID map[string]string `json:"project_id"`
}

// ask pide un token; devuelve sus reclamaciones o la negativa.
func (e *issuerEnv) ask(t *testing.T, ctx context.Context, r jigd.TokenRequest) (claims, error) {
	t.Helper()
	var c claims
	tok, _, err := e.iss.Token(ctx, r)
	if err != nil {
		var je *jigd.Error
		if !errors.As(err, &je) || je.Code != "Forbidden" || !strings.Contains(string(je.Details), jigd.ReasonNoRole) {
			t.Fatalf("%+v: la negativa no es un Forbidden del emisor: %v", r, err)
		}
		return c, err
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.Split(tok, ".")[1])
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	return c, nil
}

// El actor de la petición es el de cuando entró: decide la cuenta de ahora.
func TestEmisorDecideConLaCuentaDeAhora(t *testing.T) {
	e := newIssuerEnv(t)
	antes := authz.ActorOf(e.ana)
	antes.Admin = true // ya no administra la instalación
	if c, err := e.ask(t, as(antes), jigd.TokenRequest{Handle: "ana", Scope: "project:ajeno:land"}); err == nil {
		t.Fatalf("recibió con el cargo que ya no tiene: %+v", c)
	}
}

// Una persona recibe el token solo para lo que puede en ese proyecto, a su nombre y nada más.
func TestEmisorDeUnaPersona(t *testing.T) {
	e := newIssuerEnv(t)
	for _, u := range []store.User{e.ana, e.mara} {
		for _, s := range []string{"project:mio:land", "project:mio:trunk"} {
			c, err := e.ask(t, as(authz.ActorOf(u)), jigd.TokenRequest{Handle: u.Handle, Scope: s})
			if err != nil {
				t.Fatalf("%s %s: %v", u.Handle, s, err)
			}
			if c.Sub != u.Handle || c.Human != u.Handle || c.Kind != "person" || c.Scope != s || c.ActAs != "" || c.Responsible != "user:"+u.ID.String() {
				t.Errorf("%s %s: %+v", u.Handle, s, c)
			}
		}
	}
	for _, s := range []string{"project:mio:approve", "project:mio:admin"} {
		if _, err := e.ask(t, as(authz.ActorOf(e.mara)), jigd.TokenRequest{Handle: "mara", Scope: s}); err != nil {
			t.Errorf("mara %s: %v", s, err)
		}
		if c, err := e.ask(t, as(authz.ActorOf(e.ana)), jigd.TokenRequest{Handle: "ana", Scope: s}); err == nil {
			t.Errorf("ana contribuye y recibió %s: %+v", s, c)
		}
	}

	agent, err := e.ask(t, as(authz.ActorOf(e.bot)), jigd.TokenRequest{Handle: "bot", Scope: "project:mio:land"})
	if err != nil || agent.Kind != "agent" || agent.Sub != "bot" || agent.Human != "ana" || agent.Responsible != "user:"+e.ana.ID.String() {
		t.Errorf("agente: %+v %v", agent, err)
	}
	// Un agente de organización actúa con un token que emitió alguien que la administra: sin eso no se firma nada.
	sin := as(authz.ActorOf(e.orgbot))
	if c, err := e.ask(t, sin, jigd.TokenRequest{Handle: "orgbot", Scope: "project:mio:land"}); err == nil {
		t.Errorf("agente de la organización sin quien responda: %+v", c)
	}
	con := func(issuer uuid.UUID) context.Context {
		a := authz.ActorOf(e.orgbot)
		a.Token = &authz.TokenScope{Permissions: map[authz.Action]bool{authz.ProjectRead: true, authz.ProjectLand: true}, Issuer: &issuer}
		return as(a)
	}
	if err := e.q.UpsertOrgMember(context.Background(), store.UpsertOrgMemberParams{OrgID: e.mio.OrgID, UserID: e.mara.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	agent, err = e.ask(t, con(e.mara.ID), jigd.TokenRequest{Handle: "orgbot", Scope: "project:mio:land"})
	if err != nil || agent.Human != "" || !strings.HasPrefix(agent.Responsible, "org:") {
		t.Errorf("agente de la organización: %+v %v", agent, err)
	}
	if c, err := e.ask(t, con(e.beto.ID), jigd.TokenRequest{Handle: "orgbot", Scope: "project:mio:land"}); err == nil {
		t.Errorf("con un token emitido por quien no la administra: %+v", c)
	}

	token := func(u store.User, projects []uuid.UUID, actions ...authz.Action) authz.Actor {
		a := authz.ActorOf(u)
		a.Token = &authz.TokenScope{Permissions: map[authz.Action]bool{}}
		for _, act := range actions {
			a.Token.Permissions[act] = true
		}
		if projects != nil {
			a.Token.ProjectIDs = map[uuid.UUID]bool{}
			for _, p := range projects {
				a.Token.ProjectIDs[p] = true
			}
		}
		return a
	}
	if _, err := e.ask(t, as(token(e.ana, nil, authz.ProjectRead, authz.ProjectLand)), jigd.TokenRequest{Handle: "ana", Scope: "project:mio:land"}); err != nil {
		t.Errorf("token de API con land: %v", err)
	}
	// Revertir pide además leer ese mismo proyecto.
	if c, err := e.ask(t, as(authz.ActorOf(e.ana)), jigd.TokenRequest{Handle: "ana", Scope: "project:mio:land project:mio:read"}); err != nil || c.Scope != "project:mio:land project:mio:read" {
		t.Errorf("token para revertir: %+v %v", c, err)
	}

	// La copia de una revisión (`note`) la firma quien puede entrar cambios, también con un token de API que lo permita.
	if c, err := e.ask(t, as(authz.ActorOf(e.ana)), jigd.TokenRequest{Handle: "ana", Scope: "project:mio:note"}); err != nil || c.Sub != "ana" || c.ActAs != "" {
		t.Errorf("nota de quien puede entrar cambios: %+v %v", c, err)
	}

	for name, tc := range map[string]struct {
		ctx context.Context
		req jigd.TokenRequest
	}{
		"sin rol, nota":                   {as(authz.ActorOf(e.beto)), jigd.TokenRequest{Handle: "beto", Scope: "project:mio:note"}},
		"nota con autor declarado":        {as(authz.ActorOf(e.ana)), jigd.TokenRequest{Handle: "ana", Scope: "project:mio:note", ActAs: "mara"}},
		"sin rol":                         {as(authz.ActorOf(e.beto)), jigd.TokenRequest{Handle: "beto", Scope: "project:mio:land"}},
		"sin rol, tronco":                 {as(authz.ActorOf(e.beto)), jigd.TokenRequest{Handle: "beto", Scope: "project:mio:trunk"}},
		"otro proyecto":                   {as(authz.ActorOf(e.ana)), jigd.TokenRequest{Handle: "ana", Scope: "project:ajeno:land"}},
		"proyecto que jighub no tiene":    {as(authz.ActorOf(e.mara)), jigd.TokenRequest{Handle: "mara", Scope: "project:otro:land"}},
		"sin petición":                    {context.Background(), jigd.TokenRequest{Handle: "ana", Scope: "project:mio:land"}},
		"anónimo":                         {as(authz.Anonymous()), jigd.TokenRequest{Handle: "ana", Scope: "project:mio:land"}},
		"a nombre de otra":                {as(authz.ActorOf(e.beto)), jigd.TokenRequest{Handle: "ana", Scope: "project:mio:land"}},
		"desactivada":                     {as(authz.ActorOf(e.fuera)), jigd.TokenRequest{Handle: "fuera", Scope: "project:mio:land"}},
		"token de API sin ese alcance":    {as(token(e.ana, nil, authz.ProjectRead, authz.ProjectPropose)), jigd.TokenRequest{Handle: "ana", Scope: "project:mio:land"}},
		"token de API de otro proyecto":   {as(token(e.ana, []uuid.UUID{e.ajeno.ID}, authz.ProjectLand)), jigd.TokenRequest{Handle: "ana", Scope: "project:mio:land"}},
		"agente que aprueba":              {as(authz.ActorOf(e.bot)), jigd.TokenRequest{Handle: "bot", Scope: "project:mio:approve"}},
		"dos clases a la vez":             {as(authz.ActorOf(e.mara)), jigd.TokenRequest{Handle: "mara", Scope: "project:mio:land project:mio:trunk"}},
		"leer otro proyecto de paso":      {as(authz.ActorOf(e.mara)), jigd.TokenRequest{Handle: "mara", Scope: "project:mio:land project:ajeno:read"}},
		"sin rol, revertir":               {as(authz.ActorOf(e.beto)), jigd.TokenRequest{Handle: "beto", Scope: "project:mio:land project:mio:read"}},
		"dos proyectos a la vez":          {as(authz.ActorOf(e.mara)), jigd.TokenRequest{Handle: "mara", Scope: "project:mio:land project:ajeno:land"}},
		"todos los proyectos":             {as(authz.ActorOf(e.mara)), jigd.TokenRequest{Handle: "mara", Scope: "all:land"}},
		"administrar todo":                {as(authz.ActorOf(e.mara)), jigd.TokenRequest{Handle: "mara", Scope: "project:mio:admin all:admin"}},
		"crear":                           {as(authz.ActorOf(e.mara)), jigd.TokenRequest{Handle: "mara", Scope: "project:mio:create"}},
		"una clase que no se le da":       {as(authz.ActorOf(e.mara)), jigd.TokenRequest{Handle: "mara", Scope: "project:mio:run"}},
		"autor en una aprobación":         {as(authz.ActorOf(e.mara)), jigd.TokenRequest{Handle: "mara", Scope: "project:mio:approve", ActAs: "beto"}},
		"cualquier autor":                 {as(authz.ActorOf(e.ana)), jigd.TokenRequest{Handle: "ana", Scope: "project:mio:land", ActAs: "*"}},
		"autor que no tiene cuenta":       {as(authz.ActorOf(e.ana)), jigd.TokenRequest{Handle: "ana", Scope: "project:mio:land", ActAs: "nadie"}},
		"declarar autor sin poder entrar": {as(authz.ActorOf(e.beto)), jigd.TokenRequest{Handle: "beto", Scope: "project:mio:land", ActAs: "ana"}},
	} {
		if c, err := e.ask(t, tc.ctx, tc.req); err == nil {
			t.Errorf("%s: se emitió %+v", name, c)
		}
	}

	// El autor de un cambio ajeno va solo, y solo en el token de quien puede entrarlo.
	for _, s := range []string{"project:mio:land", "project:mio:trunk"} {
		c, err := e.ask(t, as(authz.ActorOf(e.ana)), jigd.TokenRequest{Handle: "ana", Scope: s, ActAs: "beto"})
		if err != nil || c.ActAs != "beto" || c.Sub != "ana" {
			t.Errorf("unir la de otra persona (%s): %+v %v", s, c, err)
		}
	}

	// El nombre en jigd no es de una organización: si otra lo usa, hay que poder en las dos.
	ctx := context.Background()
	other, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.CreateProject(ctx, store.CreateProjectParams{OrgID: other.ID, Slug: "mio", Name: "mio", JigdProject: "mio", Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	if c, err := e.ask(t, as(authz.ActorOf(e.ana)), jigd.TokenRequest{Handle: "ana", Scope: "project:mio:land"}); err == nil {
		t.Errorf("otra organización usa el mismo proyecto de jigd y se emitió %+v", c)
	}
}

// El servicio lee, crea y administra; nunca escribe código, toca troncos, aprueba ni declara autores.
func TestEmisorDelServicio(t *testing.T) {
	e := newIssuerEnv(t)
	for _, s := range []string{"all:read", "all:read all:create", "project:nuevo:create", "project:mio:admin", "project:mio:admin all:admin", "all:runners"} {
		c, err := e.ask(t, context.Background(), jigd.TokenRequest{Scope: s})
		if err != nil || c.Sub != ServiceHandle || c.Human != "" || c.ActAs != "" || c.Scope != s {
			t.Errorf("servicio %q: %+v %v", s, c, err)
		}
	}
	for _, s := range []string{
		"project:mio:land", "project:mio:trunk", "project:mio:approve", "project:mio:note", "project:mio:land all:read", "all:land",
		"all:trunk", "all:admin", "all:create", "all:runners all:admin", "all:runners all:read", "all:read all:admin", "project:mio:create all:admin", "project:mio:admin project:mio:land", "",
		"project:nuevo:create project:mio:admin", "project:mio:create project:mio:land",
		"project:nuevo:create project:nuevo:admin", "project:nuevo:create project:nuevo:admin all:admin",
	} {
		if c, err := e.ask(t, as(authz.ActorOf(e.mara)), jigd.TokenRequest{Scope: s}); err == nil {
			t.Errorf("el servicio recibió %q: %+v", s, c)
		}
	}
	if _, err := e.ask(t, context.Background(), jigd.TokenRequest{Scope: "all:read", ActAs: "ana"}); err == nil {
		t.Error("el servicio declaró un autor")
	}
}

// Retirar lo propio: el alcance de la sola operación `reject`, a una persona con su sesión o a un agente con su token. No sirve para
// aprobar ni se le da al token de una persona.
func TestTokenParaRetirarNoApruebaNada(t *testing.T) {
	e := newIssuerEnv(t)
	person := authz.ActorOf(e.ana)
	if _, err := e.q.CreateProject(context.Background(), store.CreateProjectParams{OrgID: e.mio.OrgID, Slug: "oculto", Name: "oculto", JigdProject: "oculto", Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	ok := jigd.TokenRequest{Handle: "ana", Scope: "project:mio:reject", Withdraw: true}
	c, err := e.ask(t, as(person), ok)
	if err != nil || c.Scope != "project:mio:reject" || c.Human != "ana" {
		t.Fatalf("retirar: %+v %v", c, err)
	}
	for name, r := range map[string]struct {
		actor authz.Actor
		req   jigd.TokenRequest
	}{
		"sin la marca de retirada": {person, jigd.TokenRequest{Handle: "ana", Scope: "project:mio:reject"}},
		"aprobar con la marca":     {person, jigd.TokenRequest{Handle: "ana", Scope: "project:mio:approve", Withdraw: true}},
		"con un token de API":      {person.WithToken(authz.TokenScope{}), ok},
		"un agente sin token":      {authz.ActorOf(e.bot), jigd.TokenRequest{Handle: "bot", Scope: "project:mio:reject", Withdraw: true}},
		"a nombre de otra persona": {person, jigd.TokenRequest{Handle: "mara", Scope: "project:mio:reject", Withdraw: true}},
		"sin persona":              {person, jigd.TokenRequest{Scope: "project:mio:reject", Withdraw: true}},
		"cuenta desactivada":       {authz.ActorOf(e.fuera), jigd.TokenRequest{Handle: "fuera", Scope: "project:mio:reject", Withdraw: true}},
		"sin ver el proyecto":      {authz.ActorOf(e.beto), jigd.TokenRequest{Handle: "beto", Scope: "project:oculto:reject", Withdraw: true}},
	} {
		if _, err := e.ask(t, as(r.actor), r.req); err == nil {
			t.Errorf("%s: no debía emitirse", name)
		}
	}
}
