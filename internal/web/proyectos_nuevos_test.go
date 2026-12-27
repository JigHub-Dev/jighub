package web_test

import (
	"context"
	"encoding/base64"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/jigd"
	"jighub/internal/migrate"
	"jighub/internal/onboarding"
	"jighub/internal/store"
)

// memJigd es un jigd en memoria para probar las pantallas de crear proyectos sin tocar el sistema de archivos.
type memJigd struct {
	mu    sync.Mutex
	names []string
}

func (m *memJigd) Projects(context.Context) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string{"jig"}, m.names...), nil
}

func (m *memJigd) ProjectIDs(ctx context.Context) ([]string, map[string]string, error) {
	names, err := m.Projects(ctx)
	return names, nil, err
}

func (m *memJigd) ProjectCreate(_ context.Context, project string, _ map[string]string, _, _ string) (jigd.Created, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.names = append(m.names, project)
	return jigd.Created{Project: project, Tx: 1}, nil
}

func (m *memJigd) ProjectDelete(_ context.Context, project, _, _ string) (jigd.Deleted, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.names = slices.DeleteFunc(m.names, func(n string) bool { return n == project })
	size := int64(1)
	return jigd.Deleted{Backup: jigd.Backup{Bytes: &size, ExpiresMs: 1798891200000}}, nil
}

func (m *memJigd) AcceptsGitBundle(context.Context) (bool, error) { return true, nil }
func (m *memJigd) GitCommits(context.Context, string, uint64, uint64) ([]jigd.GitCommit, error) {
	return nil, nil
}
func (m *memJigd) GitBundle(context.Context, string, uint64, string, int64) (jigd.GitBundle, error) {
	return jigd.GitBundle{}, nil
}

func (m *memJigd) ReadFile(context.Context, string, uint64, string, int64) ([]byte, jigd.CatInfo, error) {
	return nil, jigd.CatInfo{}, &jigd.Error{Code: "NotFound"}
}

func (m *memJigd) ProjectInfo(context.Context, string) (jigd.Info, error) { return jigd.Info{}, nil }

func (m *memJigd) ExpectProject(ctx context.Context, _ string) (context.Context, error) {
	return ctx, nil
}

func (m *memJigd) ExpectDelete(ctx context.Context, _ string, _ map[string]uint64) (context.Context, error) {
	return ctx, nil
}

func (m *memJigd) Trunks(context.Context, string) (jigd.TrunksResult, error) {
	return jigd.TrunksResult{}, nil
}

func (m *memJigd) Log(context.Context, string, uint64, uint64, int) (jigd.LogResult, error) {
	return jigd.LogResult{}, nil
}

func (m *memJigd) GitMirror(context.Context, string, bool) (jigd.GitMirrorInfo, error) {
	return jigd.GitMirrorInfo{}, nil
}

func (e *env) withOnboarding(t *testing.T) *onboarding.Service {
	t.Helper()
	svc, err := onboarding.New(e.pl, &memJigd{}, authz.New(e.q.(*store.Queries)), make([]byte, 32), onboarding.Settings{WorkDir: t.TempDir(), AllowHTTP: true, AllowPrivate: true})
	if err != nil {
		t.Fatal(err)
	}
	e.srv.SetOnboarding(svc)
	return svc
}

func TestNewProjectAndFirstSteps(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.withOnboarding(t)

	w := e.get(t, "/nuevo")
	form := body(w) // el cuerpo solo se lee una vez
	if b := form; w.Code != 200 || !strings.Contains(b, "Nuevo proyecto") || !strings.Contains(b, `name="nombre"`) || !strings.Contains(b, `value="equipo"`) {
		t.Fatalf("formulario: %d", w.Code)
	}
	// Una sola vía: las plantillas reemplazan al selector de lenguaje, y cada una enseña sus archivos sin JavaScript.
	// La vista previa lista solo el código de cada plantilla: la de Python, la más larga, tiene 6 archivos.
	if b := form; strings.Contains(b, `name="lang"`) || !strings.Contains(b, `type="radio" name="plantilla" value="vacio" checked`) ||
		!strings.Contains(b, `value="python"`) || !strings.Contains(b, "Archivos de la plantilla (6)") || !strings.Contains(b, "src/main.rs") {
		t.Errorf("plantillas en el formulario: %s", b[:min(len(b), 200)])
	}
	// Un nombre malo vuelve al formulario con el motivo y lo que ya estaba escrito.
	w = e.cpost(t, "/nuevo", url.Values{"org": {"equipo"}, "nombre": {"Mal:Nombre"}, "descripcion": {"algo que escribí"}, "visibilidad": {"private"}})
	if b := body(w); w.Code != 422 || !strings.Contains(b, "«:»") || !strings.Contains(b, "algo que escribí") {
		t.Fatalf("nombre malo: %d %s", w.Code, b[:min(len(b), 300)])
	}
	w = e.cpost(t, "/nuevo", url.Values{"org": {"equipo"}, "nombre": {"web-nueva"}, "descripcion": {"La web"}, "visibilidad": {"internal"}, "readme": {"1"}, "jigtoml": {"1"}, "plantilla": {"go"}, "licencia": {"mit"}})
	if w.Code != 303 || w.Header().Get("Location") != "/equipo/web-nueva/primeros-pasos?nuevo=1" {
		t.Fatalf("crear: %d %q %s", w.Code, w.Header().Get("Location"), body(w))
	}
	p, err := e.q.GetProject(context.Background(), store.GetProjectParams{OrgID: mustOrg(t, e).ID, Slug: "web-nueva"})
	if err != nil || p.Visibility != "internal" || p.Description != "La web" {
		t.Fatalf("proyecto: %+v %v", p, err)
	}
	w = e.get(t, "/equipo/web-nueva/primeros-pasos?nuevo=1")
	b := body(w)
	for _, want := range []string{`jig start &#34;describe la tarea&#34; --project web-nueva`, "git clone jig::web-nueva", "Proyecto creado", "jig agent-kit install --global"} {
		if !strings.Contains(b, want) {
			t.Errorf("primeros pasos: falta %q", want)
		}
	}
	// El nombre en vivo.
	if b := body(e.get(t, "/nuevo/nombre?org=equipo&nombre=web-nueva")); !strings.Contains(b, "no está disponible") {
		t.Errorf("nombre repetido en vivo: %s", b)
	}
	if b := body(e.get(t, "/nuevo/nombre?org=equipo&nombre=libre")); !strings.Contains(b, "está libre") {
		t.Errorf("nombre libre en vivo: %s", b)
	}
}

// Con jig abierto por red, `git clone jig::` no sirve desde otra máquina: se ofrece jh, y solo donde se reparte.
func TestPrimerosPasosConGitPorRed(t *testing.T) {
	e := newEnv(t, func(c *config.Config) { c.JigdPublicURL = jigdOpen })
	e.login(t)
	e.withOnboarding(t)
	w := e.cpost(t, "/nuevo", url.Values{"org": {"equipo"}, "nombre": {"por-red"}, "visibilidad": {"internal"}, "readme": {"1"}})
	if w.Code != 303 {
		t.Fatalf("crear: %d %s", w.Code, body(w))
	}
	const page = "/equipo/por-red/primeros-pasos"
	b := expect(t, e.get(t, page), 200, "¿Vienes de Git?", "/ayuda/usar-sin-dejar-git",
		"jig login "+jigdOpen, "jig clone "+jigdOpen+"/por-red", "jig --server "+jigdOpen+" --project por-red start")
	if strings.Contains(b, "start &#34;describe la tarea&#34; --project") {
		t.Error("con jig por red no se enseñan las órdenes de quien trabaja en la máquina de jigd")
	}
	if strings.Contains(b, "jig::") || strings.Contains(b, "jh subir .") {
		t.Error("sin JIGHUB_JH no se ofrece jh, y por red nunca jig::")
	}
	t.Setenv("JIGHUB_JH", "true")
	b = expect(t, e.get(t, page), 200, "/jh/install.sh", "jh entrar http://localhost:8080", "jig login "+jigdOpen,
		"jh subir . --dueno equipo --nombre por-red --visibilidad internal", "jh bajar . --git --dueno equipo --nombre por-red")
	if strings.Contains(b, "jig::") {
		t.Error("por red nunca jig::")
	}
}

// El código no lo trae el servidor: migrar va a un proyecto que ya existe y «Nuevo proyecto» dice cómo traer los issues.
func TestMigrarYNuevoSinTraerCodigo(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.withOnboarding(t)
	e.srv.SetMigrations(&migrate.Service{})
	if w := e.get(t, "/migrar"); w.Code != 303 || w.Header().Get("Location") != "/nuevo" {
		t.Errorf("/migrar: %d %q", w.Code, w.Header().Get("Location"))
	}
	m := body(e.get(t, "/migrar/github"))
	if !strings.Contains(m, `name="existente"`) || strings.Contains(m, `name="destino"`) || strings.Contains(m, "pieza-code") {
		t.Error("migrar solo va a un proyecto que ya existe y no ofrece el código")
	}
	nuevo := body(e.get(t, "/nuevo"))
	for _, origen := range []string{"github", "gitlab", "gitea", "bitbucket"} {
		if !strings.Contains(nuevo, `href="/migrar/`+origen+`"`) {
			t.Errorf("con migrar encendido, el proyecto nuevo dice cómo traer lo de %s", origen)
		}
	}
}

func TestArchiveAndDeleteScreens(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.withOnboarding(t)
	if w := e.cpost(t, "/nuevo", url.Values{"org": {"equipo"}, "nombre": {"borrable"}, "visibilidad": {"private"}}); w.Code != 303 {
		t.Fatalf("crear: %d", w.Code)
	}
	if b := body(e.get(t, "/equipo/borrable/ajustes/avanzado")); !strings.Contains(b, "Archivar el proyecto") || !strings.Contains(b, "Escribe borrable para confirmar") {
		t.Fatalf("avanzado: %s", b[:min(len(b), 300)])
	}
	if w := e.cpost(t, "/equipo/borrable/ajustes/archivar", url.Values{"accion": {"archivar"}}); w.Code != 303 {
		t.Fatalf("archivar: %d", w.Code)
	}
	// Archivado: se lee, se ve el aviso y no se escribe.
	if b := body(e.get(t, "/equipo/borrable/tronco")); !strings.Contains(b, "archivado") {
		t.Error("falta el aviso de archivado")
	}
	if w := e.cpost(t, "/equipo/borrable/etiquetas", url.Values{"nombre": {"x"}, "color": {"azul"}}); w.Code != 403 {
		t.Errorf("escribir en un archivado: %d", w.Code)
	}
	if w := e.cpost(t, "/equipo/borrable/ajustes/archivar", url.Values{"accion": {"reabrir"}}); w.Code != 303 {
		t.Fatalf("reabrir: %d", w.Code)
	}
	// Borrar: con otro nombre no pasa; con el nombre, sí, y se dice dónde quedó el respaldo.
	e.cpost(t, "/equipo/borrable/ajustes/borrar", url.Values{"confirmar": {"otro"}})
	if w := e.get(t, "/equipo/borrable/"); w.Code != 200 {
		t.Fatalf("no debía borrarse con otro nombre: %d", w.Code)
	}
	// La confirmación lleva el id de jig del proyecto que se enseña; con el de otro no se borra.
	e.sql(t, `UPDATE projects SET jigd_project_id = 'id-visto' WHERE slug = 'borrable'`)
	if b := body(e.get(t, "/equipo/borrable/ajustes/avanzado")); !strings.Contains(b, `name="jig_id" value="id-visto"`) {
		t.Error("la confirmación no lleva el id de jig")
	}
	e.cpost(t, "/equipo/borrable/ajustes/borrar", url.Values{"confirmar": {"borrable"}, "jig_id": {"id-de-otro"}})
	if w := e.get(t, "/equipo/borrable/"); w.Code != 200 {
		t.Fatalf("no debía borrarse con el id de otro: %d", w.Code)
	}
	done := e.cpost(t, "/equipo/borrable/ajustes/borrar", url.Values{"confirmar": {"borrable"}, "jig_id": {"id-visto"}})
	if done.Code != 303 || done.Header().Get("Location") != "/proyectos" {
		t.Fatalf("borrar: %d %q", done.Code, done.Header().Get("Location"))
	}
	var aviso []byte
	for _, c := range done.Result().Cookies() {
		if b, err := base64.RawURLEncoding.DecodeString(c.Value); err == nil && strings.HasPrefix(string(b), "ok|") {
			aviso = b
		}
	}
	if !strings.Contains(string(aviso), "guarda un respaldo hasta el") {
		t.Errorf("falta hasta cuándo se guarda el respaldo: %q", aviso)
	}
	if w := e.get(t, "/equipo/borrable/"); w.Code != 404 {
		t.Errorf("borrado: %d", w.Code)
	}
}

// El nombre en vivo responde donde quien pregunta puede crear; lo demás se contesta igual que una organización que no existe.
func TestNombreEnVivoSegunLaOrganizacion(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.withOnboarding(t)
	ctx := context.Background()
	org, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "reservada", Name: "Reservada SA", Private: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: "tomado", Name: "tomado", JigdProject: "reservada-tomado", Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	if b := body(e.get(t, "/nuevo/nombre?org=equipo&nombre=libre")); !strings.Contains(b, "está libre") {
		t.Fatalf("donde puede crear: %s", b)
	}
	for _, name := range []string{"tomado", "libre"} {
		got := body(e.get(t, "/nuevo/nombre?org=reservada&nombre="+name))
		if want := body(e.get(t, "/nuevo/nombre?org=no-existe&nombre="+name)); got != want {
			t.Errorf("nombre %q: %q, se esperaba %q", name, got, want)
		}
	}
}

// El formulario contesta por una organización que no se ve igual que por una que no existe.
func TestFormularioNuevoSegunLaOrganizacion(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.withOnboarding(t)
	if _, err := e.q.CreateOrg(context.Background(), store.CreateOrgParams{Slug: "reservada", Name: "Reservada SA", Private: true}); err != nil {
		t.Fatal(err)
	}
	for path, form := range map[string]url.Values{
		"/nuevo":           {"nombre": {"uno"}, "visibilidad": {"private"}},
		"/nuevo/plantilla": {"nombre": {"uno"}, "visibilidad": {"private"}, "desde": {"equipo/nada"}},
	} {
		form.Set("org", "reservada")
		got := e.cpost(t, path, form)
		form.Set("org", "no-existe")
		want := e.cpost(t, path, form)
		if strings.Contains(body(got), "Reservada SA") || got.Code != want.Code {
			t.Errorf("%s: %d (una que no existe: %d), con su nombre: %v", path, got.Code, want.Code, strings.Contains(body(got), "Reservada SA"))
		}
	}
}
