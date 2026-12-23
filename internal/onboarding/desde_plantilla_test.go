package onboarding_test

import (
	"context"
	"encoding/base64"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/copiarajustes"
	"jighub/internal/jigd"
	"jighub/internal/onboarding"
	"jighub/internal/quota"
	"jighub/internal/store"
)

// trasCrear actúa justo después de que jig crea el proyecto desde la plantilla, que es donde un alta puede quedar a medias.
type trasCrear struct {
	*jigd.Client
	after func(project string)
	// sinFicha: la primera ficha de ese proyecto después de crearlo no llega, así que no se apunta qué creó jig.
	sinFicha string
	created  bool
}

func (j *trasCrear) ProjectCreateFiles(ctx context.Context, project string, files []jigd.SourceFile, human, agent string) (jigd.Created, error) {
	out, err := j.Client.ProjectCreateFiles(ctx, project, files, human, agent)
	if err == nil {
		j.created = true
		if j.after != nil {
			j.after(project)
		}
	}
	return out, err
}

func (j *trasCrear) ProjectInfo(ctx context.Context, project string) (jigd.Info, error) {
	if j.created && project == j.sinFicha {
		j.sinFicha = ""
		return jigd.Info{}, jigd.ErrUnavailable
	}
	return j.Client.ProjectInfo(ctx, project)
}

// plantilla crea un proyecto de acme y lo marca como plantilla.
func (e *env) plantilla(name, vis string) store.Project {
	e.t.Helper()
	p := e.proyecto(name, vis)
	if err := e.svc.SetProjectTemplate(e.ctx, e.caller(e.owner), p, true); err != nil {
		e.t.Fatal(err)
	}
	return p
}

func (e *env) proyecto(name, vis string) store.Project {
	e.t.Helper()
	p, err := e.svc.Create(e.ctx, e.caller(e.owner), onboarding.NewProject{Org: e.org, Name: name, Visibility: vis, Initial: onboarding.Initial{Readme: true}})
	if err != nil {
		e.t.Fatal(err)
	}
	return p
}

func (e *env) desde(u store.User, org store.Organization, from, name, vis string) (onboarding.FromTemplate, error) {
	fromOrg, slug, _ := strings.Cut(from, "/")
	return e.svc.CreateFromTemplate(e.ctx, e.caller(u), onboarding.NewFromTemplate{Org: org, TemplateOrg: fromOrg, TemplateSlug: slug, Name: name, Visibility: vis})
}

// otraOrg es una segunda organización con su propia dueña.
func (e *env) otraOrg() (store.Organization, store.User) {
	e.t.Helper()
	admin, err := e.q.GetUserByHandle(e.ctx, "admin")
	if err != nil {
		e.t.Fatal(err)
	}
	acc := accounts.New(e.svc.Pool, e.svc.Authz)
	org, err := acc.CreateOrg(e.ctx, e.caller(admin), "otra", "Otra", false)
	if err != nil {
		e.t.Fatal(err)
	}
	u, err := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: "ajena", DisplayName: "Ajena"})
	if err != nil {
		e.t.Fatal(err)
	}
	if err := acc.AddMember(e.ctx, e.caller(admin), org, "ajena", authz.RoleOwner); err != nil {
		e.t.Fatal(err)
	}
	if err := acc.AnswerOwnership(e.ctx, e.caller(u), org, true); err != nil {
		e.t.Fatal(err)
	}
	return org, u
}

func (e *env) apuntesEnTotal() (n int) {
	e.t.Helper()
	if err := e.db.QueryRow(e.ctx, `SELECT count(*) FROM project_import_writes`).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

// nadaQuedo comprueba que un alta que falló no dejó proyecto en jig ni en jighub, ni plaza tomada.
func (e *env) nadaQuedo(name string) {
	e.t.Helper()
	if e.enJig(name) {
		e.t.Errorf("«%s» quedó en jig", name)
	}
	if _, err := e.q.GetProject(e.ctx, store.GetProjectParams{OrgID: e.org.ID, Slug: name}); err == nil {
		e.t.Errorf("«%s» quedó registrado", name)
	}
	if n, p := e.apuntesEnTotal(), e.plazas(); n != 0 || p != 0 {
		e.t.Errorf("«%s»: apuntes=%d plazas=%d", name, n, p)
	}
}

func TestCrearDesdePlantillaCopiaArchivosYAjustes(t *testing.T) {
	e := newEnv(t)
	src := e.plantilla("base", authz.VisPrivate)
	png := "\x89PNG\r\n\x1a\n\x00\x00\x00\x01"
	if _, err := e.jd.srv.Request("land", map[string]any{"project": "base", "motive": "más archivos", "task": "más archivos", "agent": "jigdtest", "files": []map[string]any{
		{"path": "bin/correr.sh", "content": "#!/bin/sh\necho hola\n", "executable": true},
		{"path": "img/logo.png", "content_base64": base64.StdEncoding.EncodeToString([]byte(png))},
		{"path": "docs/guia.md", "content": "<a> & </a>\n"},
		{"path": "ejemplo/.env.example", "content": "CLAVE=\n"},
	}}); err != nil {
		t.Fatal(err)
	}
	// Si jig deja entrar un .env, no se copia.
	_, envRefused := e.jd.srv.Request("land", map[string]any{"project": "base", "motive": "env", "task": "env", "agent": "jigdtest",
		"files": []map[string]any{{"path": "ejemplo/.env", "content": "PUERTO=1\n"}}})
	if _, err := e.q.CreateLabel(e.ctx, store.CreateLabelParams{OrgID: e.org.ID, ProjectID: &src.ID, Name: "de-la-plantilla", Color: "112233"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.UpsertTrunkSettings(e.ctx, store.UpsertTrunkSettingsParams{ProjectID: src.ID, PerOwner: 5, PrincipalPurpose: "lo estable"}); err != nil {
		t.Fatal(err)
	}
	if err := e.q.UpsertSecretSettings(e.ctx, store.UpsertSecretSettingsParams{ProjectID: src.ID, Detect: true, Hold: true}); err != nil {
		t.Fatal(err)
	}

	res, err := e.desde(e.owner, e.org, "acme/base", "copia", authz.VisPrivate)
	if err != nil {
		t.Fatal(err)
	}
	p := res.Project
	if p.Slug != "copia" || p.OriginProjectID != nil || p.VisibilityCap != nil || p.Visibility != authz.VisPrivate {
		t.Fatalf("proyecto: %+v", p)
	}
	for path, want := range map[string]string{"bin/correr.sh": "#!/bin/sh\necho hola\n", "img/logo.png": png, "docs/guia.md": "<a> & </a>\n", "ejemplo/.env.example": "CLAVE=\n"} {
		if got, _, err := e.jd.client.ReadFile(e.ctx, "copia", 1, path, 1<<20); err != nil || string(got) != want {
			t.Errorf("%s: %q %v", path, got, err)
		}
	}
	if tree, err := e.jd.client.Tree(e.ctx, "copia", 1, "bin"); err != nil || len(tree.Entries) != 1 {
		t.Errorf("bin: %+v %v", tree, err)
	} else if m, err := strconv.ParseUint(tree.Entries[0].Mode, 8, 32); err != nil || m&0o111 == 0 {
		t.Errorf("se perdió la marca de ejecutable: %s", tree.Entries[0].Mode)
	}
	if envRefused == nil {
		if _, _, err := e.jd.client.ReadFile(e.ctx, "copia", 1, "ejemplo/.env", 1<<20); err == nil {
			t.Error("se copió un .env")
		}
		if len(res.Skipped) != 1 || res.Skipped[0] != "ejemplo/.env" {
			t.Errorf("omitidos: %v", res.Skipped)
		}
	}
	if labels, err := e.q.ListProjectLabels(e.ctx, &p.ID); err != nil || len(labels) != 1 || labels[0].Name != "de-la-plantilla" {
		t.Errorf("etiquetas: %+v %v", labels, err)
	}
	if tr, err := e.q.GetTrunkSettings(e.ctx, p.ID); err != nil || tr.PerOwner != 5 || tr.PrincipalPurpose != "lo estable" {
		t.Errorf("troncos: %+v %v", tr, err)
	}
	if sec, err := e.q.GetSecretSettings(e.ctx, p.ID); err != nil || !sec.Hold {
		t.Errorf("claves: %+v %v", sec, err)
	}
	// Ni miembros ni webhooks: el único acceso propio es el de quien lo creó.
	var roles, hooks int
	if err := e.db.QueryRow(e.ctx, `SELECT (SELECT count(*) FROM project_roles WHERE project_id = $1), (SELECT count(*) FROM webhooks WHERE project_id = $1)`, p.ID).Scan(&roles, &hooks); err != nil {
		t.Fatal(err)
	}
	if roles != 1 || hooks != 0 {
		t.Errorf("accesos=%d webhooks=%d", roles, hooks)
	}
	if n, plazas := e.apuntesEnTotal(), e.plazas(); n != 0 || plazas != 0 {
		t.Errorf("apuntes=%d plazas=%d", n, plazas)
	}
	// No nace más visible que la plantilla; después no queda atado a ella (es la fila, sin tope).
	if _, err := e.q.SetProjectVisibility(e.ctx, store.SetProjectVisibilityParams{ID: p.ID, Visibility: authz.VisInternal}); err != nil {
		t.Errorf("después lo decide su dueño: %v", err)
	}
	if _, err := e.desde(e.owner, e.org, "acme/base", "otra-copia", authz.VisPublic); accounts.KindOf(err) != accounts.KindInvalid {
		t.Errorf("público desde privada: %v", err)
	}
	e.nadaQuedo("otra-copia")
}

func TestPlantillaAjenaNoSeUsaNiSeDetecta(t *testing.T) {
	e := newEnv(t)
	otra, ajena := e.otraOrg()
	e.plantilla("privada", authz.VisPrivate)
	e.plantilla("interna", authz.VisInternal)
	e.proyecto("sin-marcar", authz.VisPublic)
	e.plantilla("abierta", authz.VisPublic)

	_, absent := e.desde(ajena, otra, "acme/no-existe", "x", authz.VisPrivate)
	if accounts.KindOf(absent) != accounts.KindNotFound {
		t.Fatalf("inexistente: %v", absent)
	}
	for _, from := range []string{"acme/privada", "acme/interna", "acme/sin-marcar", "nadie/privada"} {
		if _, err := e.desde(ajena, otra, from, "x", authz.VisPrivate); accounts.KindOf(err) != accounts.KindNotFound || err.Error() != absent.Error() {
			t.Errorf("%s se distingue de una que no existe: %v", from, err)
		}
	}
	list, err := e.svc.ListProjectTemplates(e.ctx, authz.ActorOf(ajena), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Project.Slug != "abierta" {
		t.Errorf("lista de quien no es de acme: %+v", list)
	}
	if e.enJig("x") {
		t.Error("algo quedó en jig")
	}
	// La pública sí, y el proyecto nace en la organización de quien lo crea.
	res, err := e.desde(ajena, otra, "acme/abierta", "desde-fuera", authz.VisPublic)
	if err != nil || res.Project.OrgID != otra.ID {
		t.Fatalf("pública de otra organización: %+v %v", res.Project, err)
	}
	// Quien lee una interna no la saca de su organización.
	admin, _ := e.q.GetUserByHandle(e.ctx, "admin")
	acc := accounts.New(e.svc.Pool, e.svc.Authz)
	if err := acc.AddMember(e.ctx, e.caller(admin), otra, "dueno", authz.RoleOwner); err != nil {
		t.Fatal(err)
	}
	if err := acc.AnswerOwnership(e.ctx, e.caller(e.owner), otra, true); err != nil {
		t.Fatal(err)
	}
	if _, err := e.desde(e.owner, otra, "acme/interna", "fuga", authz.VisPrivate); accounts.KindOf(err) != accounts.KindForbidden {
		t.Errorf("interna fuera de su organización: %v", err)
	}
	if e.enJig("fuga") {
		t.Error("lo interno salió de su organización")
	}
}

func TestPlantillaNoPublicaPideEscritura(t *testing.T) {
	e := newEnv(t)
	e.plantilla("interna", authz.VisInternal)
	e.plantilla("abierta", authz.VisPublic)
	// Quien solo lee ve la pública y no la interna.
	list, err := e.svc.ListProjectTemplates(e.ctx, authz.ActorOf(e.reader), []uuid.UUID{e.org.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Project.Slug != "abierta" {
		t.Errorf("lista de quien solo lee: %+v", list)
	}
	// Puede crear y leer, pero no escribir: la interna no le sirve.
	actor := authz.ActorOf(e.owner).WithToken(authz.TokenScope{ID: uuid.New(), Permissions: map[authz.Action]bool{authz.ProjectRead: true, authz.OrgProjectCreate: true}})
	_, err = e.svc.CreateFromTemplate(e.ctx, accounts.Caller{Actor: actor, IP: "203.0.113.7"}, onboarding.NewFromTemplate{Org: e.org,
		TemplateOrg: "acme", TemplateSlug: "interna", Name: "copia", Visibility: authz.VisPrivate})
	if accounts.KindOf(err) != accounts.KindForbidden || !strings.Contains(err.Error(), "escritura") {
		t.Errorf("sin escritura: %v", err)
	}
	e.nadaQuedo("copia")
}

func TestPlantillaSinPermiso(t *testing.T) {
	e := newEnv(t)
	p := e.plantilla("base", authz.VisInternal)
	if _, err := e.desde(e.reader, e.org, "acme/base", "copia", authz.VisPrivate); accounts.KindOf(err) != accounts.KindForbidden {
		t.Errorf("un lector no crea proyectos: %v", err)
	}
	e.nadaQuedo("copia")
	if err := e.svc.SetProjectTemplate(e.ctx, e.caller(e.reader), p, false); accounts.KindOf(err) != accounts.KindForbidden {
		t.Errorf("un lector no desmarca: %v", err)
	}
	if is, err := e.q.IsProjectTemplate(e.ctx, p.ID); err != nil || !is {
		t.Errorf("sigue siendo plantilla: %v %v", is, err)
	}
}

func TestPlantillaConUnaClaveNoSeCopia(t *testing.T) {
	e := newEnv(t)
	e.plantilla("base", authz.VisPrivate)
	token := "gh" + "p_" + "a1B2c3D4e5F6g7H8i9J0k1L2m3N4o5P6q7R8"
	e.jd.srv.Land("base", "", "una clave", map[string]string{"config/ajustes.txt": "token = " + token + "\n"})
	_, err := e.desde(e.owner, e.org, "acme/base", "copia", authz.VisPrivate)
	if accounts.KindOf(err) != accounts.KindInvalid || !strings.Contains(err.Error(), "config/ajustes.txt") || strings.Contains(err.Error(), token[4:]) {
		t.Fatalf("con clave: %v", err)
	}
	e.nadaQuedo("copia")
}

func TestPlantillaQueFallaAMitadNoDejaNada(t *testing.T) {
	e := newEnv(t)
	src := e.plantilla("base", authz.VisPrivate)
	desmarca := func(string) {
		if err := e.svc.SetProjectTemplate(e.ctx, e.caller(e.owner), src, false); err != nil {
			t.Error(err)
		}
	}
	marca := func() {
		if err := e.svc.SetProjectTemplate(e.ctx, e.caller(e.owner), src, true); err != nil {
			t.Fatal(err)
		}
	}
	// Con lo que creó jig apuntado, y sin apuntarlo (entonces lo demuestra la huella del árbol).
	for _, sinFicha := range []string{"", "copia"} {
		e.svc.JD = &trasCrear{Client: e.jd.client, after: desmarca, sinFicha: sinFicha}
		if _, err := e.desde(e.owner, e.org, "acme/base", "copia", authz.VisPrivate); accounts.KindOf(err) != accounts.KindNotFound {
			t.Fatalf("sinFicha=%q: %v", sinFicha, err)
		}
		e.nadaQuedo("copia")
		marca()
	}
	// El nombre queda libre.
	e.svc.JD = e.jd.client
	if _, err := e.desde(e.owner, e.org, "acme/base", "copia", authz.VisPrivate); err != nil {
		t.Fatal(err)
	}
}

func TestPlantillaNoBorraLoQueYaSeUso(t *testing.T) {
	e := newEnv(t)
	src := e.plantilla("base", authz.VisPrivate)
	e.svc.JD = &trasCrear{Client: e.jd.client, after: func(project string) {
		e.jd.srv.Land(project, "", "alguien ya trabaja en él", map[string]string{"nuevo.txt": "x\n"})
		if err := e.svc.SetProjectTemplate(e.ctx, e.caller(e.owner), src, false); err != nil {
			t.Error(err)
		}
	}}
	if _, err := e.desde(e.owner, e.org, "acme/base", "copia", authz.VisPrivate); err == nil {
		t.Fatal("debía fallar")
	}
	if !e.enJig("copia") {
		t.Error("se borró un proyecto con trabajo de otro")
	}
	if n, plazas := e.apuntesEnTotal(), e.plazas(); n != 1 || plazas != 1 {
		t.Errorf("lo que queda sigue apuntado y ocupa su plaza: apuntes=%d plazas=%d", n, plazas)
	}
}

func TestPlantillaRespetaElTopeDeProyectos(t *testing.T) {
	e := newEnv(t)
	e.plantilla("base", authz.VisPrivate)
	e.svc.Quota = quota.New(e.svc.Pool, true)
	if _, err := e.db.Exec(e.ctx, `INSERT INTO org_quota_overrides (org_id, resource, limit_value) VALUES ($1, 'projects', 2)`, e.org.ID); err != nil {
		t.Fatal(err)
	}
	e.svc.JD = &trasCrear{Client: e.jd.client, after: func(string) {
		if n := e.plazas(); n != 1 {
			t.Errorf("mientras se crea cuenta una sola plaza, no %d", n)
		}
	}}
	if _, err := e.desde(e.owner, e.org, "acme/base", "uno", authz.VisPrivate); err != nil {
		t.Fatal(err)
	}
	if _, err := e.desde(e.owner, e.org, "acme/base", "dos", authz.VisPrivate); accounts.KindOf(err) != accounts.KindQuota {
		t.Fatalf("pasado el tope: %v", err)
	}
	e.nadaQuedo("dos")
}

// conAjustes deja en la plantilla secciones apagadas, imagen, una referencia automática y un valor de propiedad, y conecta quien
// copia los ajustes.
func (e *env) conAjustes(p store.Project) (prop store.OrgProperty) {
	e.t.Helper()
	acc := accounts.New(e.svc.Pool, e.svc.Authz)
	e.svc.Copier = &copiarajustes.Service{Q: e.q, Authz: e.svc.Authz, Accounts: acc}
	if _, err := e.q.SetProjectSections(e.ctx, store.SetProjectSectionsParams{ID: p.ID, IssuesOff: true, WikiOff: true}); err != nil {
		e.t.Fatal(err)
	}
	if err := e.q.UpsertProjectCover(e.ctx, store.UpsertProjectCoverParams{ProjectID: p.ID, Mime: "image/jpeg", Data: []byte("imagen"), Version: "v1", UploadedBy: &e.owner.ID}); err != nil {
		e.t.Fatal(err)
	}
	if _, err := acc.AddProjectAutolink(e.ctx, e.caller(e.owner), p, "JIRA-", "https://interno.example/browse/JIRA-<num>"); err != nil {
		e.t.Fatal(err)
	}
	prop, err := acc.CreateProperty(e.ctx, e.caller(e.owner), e.org, accounts.PropertyInput{Name: "Equipo", Kind: accounts.PropertyText})
	if err != nil {
		e.t.Fatal(err)
	}
	if err := acc.SetProjectProperties(e.ctx, e.caller(e.owner), p, map[uuid.UUID]string{prop.ID: "Núcleo"}); err != nil {
		e.t.Fatal(err)
	}
	return prop
}

// heredado es lo que tiene el proyecto de esos ajustes.
func (e *env) heredado(p store.Project, prop store.OrgProperty) (cover string, links int, value string) {
	e.t.Helper()
	if c, err := e.q.GetProjectCover(e.ctx, p.ID); err == nil {
		cover = string(c.Data)
	}
	list, err := e.q.ListProjectAutolinks(e.ctx, p.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	values, err := accounts.ProjectPropertyValues(e.ctx, e.q, p.OrgID, []uuid.UUID{p.ID})
	if err != nil {
		e.t.Fatal(err)
	}
	return cover, len(list), values[p.ID][prop.ID]
}

func TestPlantillaHeredaSeccionesImagenReferenciasYPropiedades(t *testing.T) {
	e := newEnv(t)
	src := e.plantilla("base", authz.VisPrivate)
	prop := e.conAjustes(src)
	res, err := e.desde(e.owner, e.org, "acme/base", "copia", authz.VisPrivate)
	if err != nil {
		t.Fatal(err)
	}
	p := res.Project
	if !p.IssuesOff || !p.WikiOff || p.DiscussionsOn {
		t.Errorf("secciones: %+v", p)
	}
	if cover, links, value := e.heredado(p, prop); cover != "imagen" || links != 1 || value != "Núcleo" || len(res.NotCopied) != 0 {
		t.Errorf("imagen=%q referencias=%d propiedad=%q sin copiar=%v", cover, links, value, res.NotCopied)
	}
	// Son dos imágenes: quitar la de la plantilla no toca la copia.
	if _, err := e.q.DeleteProjectCover(e.ctx, src.ID); err != nil {
		t.Fatal(err)
	}
	if cover, _, _ := e.heredado(p, prop); cover != "imagen" {
		t.Error("la copia se quedó sin imagen")
	}
}

// Un agente copia la imagen solo con la marca en su token y si quien responde por él puede ponerla.
func TestPlantillaImagenDeUnAgente(t *testing.T) {
	e := newEnv(t)
	e.conAjustes(e.plantilla("base", authz.VisInternal))
	bot, err := accounts.New(e.svc.Pool, e.svc.Authz).CreateAgent(e.ctx, e.caller(e.owner), accounts.AgentInput{Handle: "bot-imagen"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.UpsertOrgMember(e.ctx, store.UpsertOrgMemberParams{OrgID: e.org.ID, UserID: bot.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	crear := func(name string, perms ...authz.Action) (onboarding.FromTemplate, bool) {
		t.Helper()
		scope := authz.TokenScope{ID: uuid.New(), Permissions: map[authz.Action]bool{}}
		for _, p := range perms {
			scope.Permissions[p] = true
		}
		res, err := e.svc.CreateFromTemplate(e.ctx, accounts.Caller{Actor: authz.ActorOf(bot).WithToken(scope), IP: "203.0.113.7"}, onboarding.NewFromTemplate{Org: e.org,
			TemplateOrg: "acme", TemplateSlug: "base", Name: name, Visibility: authz.VisInternal})
		if err != nil {
			t.Fatal(err)
		}
		_, err = e.q.GetProjectCover(e.ctx, res.Project.ID)
		return res, err == nil
	}
	base := []authz.Action{authz.ProjectRead, authz.ProjectLand, authz.OrgProjectCreate}
	if res, copied := crear("sin-marca", base...); copied || !strings.Contains(strings.Join(res.NotCopied, " "), "project.image") {
		t.Errorf("sin la marca: copiada=%v %v", copied, res.NotCopied)
	}
	if _, copied := crear("con-marca", append(base, authz.ProjectImage)...); !copied {
		t.Error("con la marca y el responsable dueño, se copia")
	}
}

func TestPlantillaSinAjustesDeLaPlantillaNoCopiaReferencias(t *testing.T) {
	e := newEnv(t)
	prop := e.conAjustes(e.plantilla("base", authz.VisPrivate))
	// Un token que crea, lee y escribe, pero no administra: ni ve las referencias de la plantilla ni pone propiedades.
	actor := authz.ActorOf(e.owner).WithToken(authz.TokenScope{ID: uuid.New(), Permissions: map[authz.Action]bool{
		authz.ProjectRead: true, authz.ProjectLand: true, authz.OrgProjectCreate: true}})
	res, err := e.svc.CreateFromTemplate(e.ctx, accounts.Caller{Actor: actor, IP: "203.0.113.7"}, onboarding.NewFromTemplate{Org: e.org,
		TemplateOrg: "acme", TemplateSlug: "base", Name: "copia", Visibility: authz.VisPrivate})
	if err != nil {
		t.Fatal(err)
	}
	if _, links, value := e.heredado(res.Project, prop); links != 0 || value != "" || len(res.NotCopied) == 0 {
		t.Errorf("referencias=%d propiedad=%q sin copiar=%v", links, value, res.NotCopied)
	}
	if strings.Contains(strings.Join(res.NotCopied, " "), "interno.example") {
		t.Errorf("el aviso enseña una dirección: %v", res.NotCopied)
	}
}

func TestPlantillaDeOtraOrganizacionNoLlevaReferenciasNiPropiedades(t *testing.T) {
	e := newEnv(t)
	prop := e.conAjustes(e.plantilla("abierta", authz.VisPublic))
	otra, ajena := e.otraOrg()
	// Ni quien es de las dos y administra la plantilla las saca de su organización.
	admin, err := e.q.GetUserByHandle(e.ctx, "admin")
	if err != nil {
		t.Fatal(err)
	}
	acc := accounts.New(e.svc.Pool, e.svc.Authz)
	if err := acc.AddMember(e.ctx, e.caller(admin), otra, "dueno", authz.RoleOwner); err != nil {
		t.Fatal(err)
	}
	if err := acc.AnswerOwnership(e.ctx, e.caller(e.owner), otra, true); err != nil {
		t.Fatal(err)
	}
	for name, u := range map[string]store.User{"de-ajena": ajena, "de-dueno": e.owner} {
		res, err := e.desde(u, otra, "acme/abierta", name, authz.VisPrivate)
		if err != nil {
			t.Fatal(err)
		}
		if cover, links, value := e.heredado(res.Project, prop); cover != "imagen" || links != 0 || value != "" || len(res.NotCopied) != 0 {
			t.Errorf("%s: imagen=%q referencias=%d propiedad=%q sin copiar=%v", name, cover, links, value, res.NotCopied)
		}
	}
}
