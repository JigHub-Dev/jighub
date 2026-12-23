package web_test

import (
	"context"
	"encoding/base64"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/migrate"
	"jighub/internal/onboarding"
	"jighub/internal/store"
)

// memJigd es un jigd en memoria para probar las pantallas de crear e importar sin tocar el sistema de archivos.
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
func (m *memJigd) GitBundle(context.Context, string, uint64, string, int64) (jigd.GitBundle, error) {
	return jigd.GitBundle{}, nil
}

func (m *memJigd) ReadFile(context.Context, string, uint64, string, int64) ([]byte, jigd.CatInfo, error) {
	return nil, jigd.CatInfo{}, &jigd.Error{Code: "NotFound"}
}

func (m *memJigd) ImportStatus(context.Context, string) (jigd.ImportStatus, error) {
	return jigd.ImportStatus{State: "unknown"}, nil
}

func (m *memJigd) GitImport(context.Context, string, string, string, bool) (jigd.GitImported, error) {
	return jigd.GitImported{}, nil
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

func (m *memJigd) GitPush(context.Context, string, string, string, string) (jigd.GitPushed, error) {
	return jigd.GitPushed{}, nil
}

func (e *env) withOnboarding(t *testing.T) (*onboarding.Service, *[]uuid.UUID) {
	t.Helper()
	var queued []uuid.UUID
	svc, err := onboarding.New(e.pl, &memJigd{}, authz.New(e.q.(*store.Queries)), make([]byte, 32), onboarding.Settings{WorkDir: t.TempDir(), AllowHTTP: true, AllowPrivate: true})
	if err != nil {
		t.Fatal(err)
	}
	svc.Enqueue = func(_ context.Context, _ pgx.Tx, id uuid.UUID) error { queued = append(queued, id); return nil }
	e.srv.SetOnboarding(svc)
	return svc, &queued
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
	if b := body(e.get(t, "/nuevo/nombre?org=equipo&nombre=web-nueva")); !strings.Contains(b, "Ya hay un proyecto") {
		t.Errorf("nombre repetido en vivo: %s", b)
	}
	if b := body(e.get(t, "/nuevo/nombre?org=equipo&nombre=libre")); !strings.Contains(b, "está libre") {
		t.Errorf("nombre libre en vivo: %s", b)
	}
}

func TestImportScreens(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	_, queued := e.withOnboarding(t)

	get := e.get(t, "/importar")
	if b := body(get); get.Code != 200 || !strings.Contains(b, "Dirección del repositorio") || !strings.Contains(b, `href="/ayuda/de-github-a-jighub"`) {
		t.Fatalf("formulario: %d", get.Code)
	}
	// Una dirección con usuario y contraseña se rechaza, y el token que se escribió no vuelve a la página.
	w := e.cpost(t, "/importar", url.Values{"org": {"equipo"}, "url": {"https://usuario:clave@github.com/a/b"}, "token": {"ghp_secreto"}, "visibilidad": {"private"}})
	if b := body(w); w.Code != 422 || !strings.Contains(b, "usuario ni contraseña") || strings.Contains(b, "ghp_secreto") || strings.Contains(b, "clave@") {
		t.Fatalf("dirección con credenciales: %d", w.Code)
	}
	w = e.cpost(t, "/importar", url.Values{"org": {"equipo"}, "url": {"http://127.0.0.1:9/x/proyecto.git"}, "token": {"ghp_secreto"}, "visibilidad": {"private"}, "historia": {"1"}})
	if w.Code != 303 || !strings.HasPrefix(w.Header().Get("Location"), "/importaciones/") || len(*queued) != 1 {
		t.Fatalf("importar: %d %q cola=%v", w.Code, w.Header().Get("Location"), *queued)
	}
	loc := w.Header().Get("Location")
	if cc := w.Header().Get("Cache-Control"); !strings.Contains(cc, "no-store") {
		t.Errorf("la respuesta de importar debía ser no-store: %q", cc)
	}
	b := body(e.get(t, loc))
	if !strings.Contains(b, "Importación de proyecto") || !strings.Contains(b, "En cola") || !strings.Contains(b, `hx-get="`+loc+`/estado"`) || !strings.Contains(b, "Cancelar la importación") {
		t.Fatalf("página de la importación en cola: %s", b[:min(len(b), 600)])
	}
	if strings.Contains(b, "ghp_secreto") {
		t.Error("el token no debía salir en la página")
	}
	// El panel que se pide solo trae lo mismo y sigue pidiéndose mientras la importación vive.
	if st := body(e.get(t, loc+"/estado")); !strings.Contains(st, `id="imp-panel"`) || !strings.Contains(st, "every 1s") || strings.Contains(st, "<html") {
		t.Errorf("fragmento: %s", st[:min(len(st), 300)])
	}
	// Aparece en la lista de proyectos, y otra cuenta no la ve.
	if !strings.Contains(body(e.get(t, "/proyectos")), "/importaciones/") {
		t.Error("la importación en curso debía salir en /proyectos")
	}
	cancel := e.cpost(t, loc+"/cancelar", url.Values{})
	if cancel.Code != 303 {
		t.Fatalf("cancelar: %d", cancel.Code)
	}
	if st := body(e.get(t, loc+"/estado")); !strings.Contains(st, "Cancelada") || strings.Contains(st, "every 1s") {
		t.Errorf("tras cancelar el panel debía dejar de sondear: %s", st[:min(len(st), 300)])
	}
	other, _ := e.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "otra", DisplayName: "Otra"})
	e.sessionFor(t, other.ID)
	if w := e.get(t, loc); w.Code != 404 {
		t.Errorf("otra cuenta no ve la importación: %d", w.Code)
	}
}

// Con importar cerrado las pantallas no ofrecen lo que respondería 403, y migrar a un proyecto que ya existe sigue a la vista.
func TestPantallasConImportarCerrado(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.withOnboarding(t)
	e.srv.SetMigrations(&migrate.Service{})
	w := e.cpost(t, "/importar", url.Values{"org": {"equipo"}, "url": {"http://127.0.0.1:9/x/proyecto.git"}, "visibilidad": {"private"}, "historia": {"1"}})
	loc := w.Header().Get("Location")
	id, err := uuid.Parse(strings.TrimPrefix(loc, "/importaciones/"))
	if err != nil {
		t.Fatalf("importar: %d %q", w.Code, loc)
	}
	// onboarding.New deja el interruptor para todas las páginas: se repone al terminar.
	az, dir, reopened := authz.New(e.q.(*store.Queries)), t.TempDir(), t.TempDir()
	closed, err := onboarding.New(e.pl, &memJigd{}, az, make([]byte, 32), onboarding.Settings{WorkDir: dir, GitImportOff: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = onboarding.New(e.pl, &memJigd{}, az, make([]byte, 32), onboarding.Settings{WorkDir: reopened})
	})
	if err := closed.Run(context.Background(), id, true); err != nil { // lo que estaba en la cola se cierra como fallido
		t.Fatal(err)
	}
	e.srv.SetOnboarding(closed)
	b := body(e.get(t, loc))
	if !strings.Contains(b, "Por ahora no se puede continuar") || strings.Contains(b, loc+"/reanudar") || strings.Contains(b, `href="/importar"`) {
		t.Errorf("importación fallida con importar cerrado: %s", b[:min(len(b), 600)])
	}
	m := body(e.get(t, "/migrar/github"))
	if !strings.Contains(m, `name="destino" value="existing"`) || strings.Contains(m, `value="new"`) || strings.Contains(m, "pieza-code") {
		t.Error("migrar con importar cerrado no ofrece un proyecto nuevo ni el código")
	}
	if !strings.Contains(body(e.get(t, "/nuevo")), `href="/migrar/github"`) {
		t.Error("con migrar encendido, el proyecto nuevo dice cómo traer los issues")
	}
}

// Por ssh la pantalla enseña la clave pública y solo importa cuando se pide; el espejo enseña la de despliegue del proyecto.
func TestImportScreensSSH(t *testing.T) {
	if !onboarding.SSHAvailable() {
		t.Skip("sin ssh")
	}
	e := newEnv(t)
	e.login(t)
	svc, queued := e.withOnboarding(t)
	svc.EnqueueMirror = func(context.Context, pgx.Tx, uuid.UUID, bool) error { return nil }

	w := e.cpost(t, "/importar", url.Values{"org": {"equipo"}, "url": {"ssh://git:clave-secreta@127.0.0.1/a/b.git"}, "visibilidad": {"private"}})
	if b := body(w); w.Code != 422 || strings.Contains(b, "clave-secreta") || !strings.Contains(b, `value="ssh://git@127.0.0.1/a/b.git"`) {
		t.Fatalf("ssh con contraseña: %d", w.Code)
	}
	ask := func(name string) string {
		t.Helper()
		w := e.cpost(t, "/importar", url.Values{"org": {"equipo"}, "url": {"git@127.0.0.1:equipo/" + name + ".git"}, "visibilidad": {"private"}})
		if w.Code != 303 || !strings.HasPrefix(w.Header().Get("Location"), "/importaciones/") {
			t.Fatalf("importar por ssh: %d %s", w.Code, body(w))
		}
		return w.Header().Get("Location")
	}
	loc := ask("privado")
	b := body(e.get(t, loc))
	for _, want := range []string{"Falta la llave", "Clave pública para el repositorio", "ssh-ed25519 ", "Ya la añadí: importar", "Descartar la importación"} {
		if !strings.Contains(b, want) {
			t.Errorf("esperando la llave: falta %q", want)
		}
	}
	if strings.Contains(b, "PRIVATE KEY") || strings.Contains(b, `hx-get="`+loc) || len(*queued) != 0 {
		t.Fatalf("no debía salir la privada ni sondear ni encolar (cola %d)", len(*queued))
	}
	if !strings.Contains(body(e.get(t, "/proyectos")), loc) {
		t.Error("la que espera la llave debía salir en /proyectos")
	}
	if w := e.cpost(t, loc+"/lanzar", url.Values{}); w.Code != 303 || len(*queued) != 1 {
		t.Fatalf("lanzar: %d, cola %d", w.Code, len(*queued))
	}
	if b := body(e.get(t, loc)); !strings.Contains(b, "En cola") || strings.Contains(b, "Clave pública para el repositorio") {
		t.Error("ya en cola no se vuelve a pedir la clave")
	}

	other := ask("descartable")
	if w := e.cpost(t, other+"/cancelar", url.Values{}); w.Code != 303 {
		t.Fatalf("descartar: %d", w.Code)
	}
	if b := body(e.get(t, other)); !strings.Contains(b, "Cancelada") || strings.Contains(b, "ssh-ed25519 ") {
		t.Error("descartada: no debía seguir enseñando la clave")
	}

	if w := e.cpost(t, "/nuevo", url.Values{"org": {"equipo"}, "nombre": {"espejado"}, "visibilidad": {"private"}}); w.Code != 303 {
		t.Fatalf("crear: %d", w.Code)
	}
	if w := e.cpost(t, "/equipo/espejado/ajustes/espejo", url.Values{"url": {"git@127.0.0.1:a/b.git"}, "rama": {"main"}, "intervalo": {"15"}}); w.Code != 303 {
		t.Fatalf("activar espejo: %d", w.Code)
	}
	b = body(e.get(t, "/equipo/espejado/ajustes/espejo"))
	for _, want := range []string{"Clave de despliegue", "ssh-ed25519 ", "Falta un paso", "git@127.0.0.1:a/b.git"} {
		if !strings.Contains(b, want) {
			t.Errorf("espejo por ssh: falta %q", want)
		}
	}
	if strings.Contains(b, "PRIVATE KEY") || strings.Contains(b, `name="token"`) {
		t.Error("por ssh no sale la privada ni se pide token")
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
