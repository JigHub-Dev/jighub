package web_test

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
	"jighub/internal/onboarding"
	"jighub/internal/store"
	"jighub/internal/web"
)

// «Traer un repositorio que tienes en tu computadora» solo sale con jig abierto por red, en un proyecto sin ningún archivo y a
// quien puede entrar cambios en él.
func TestTraerRepositorioSoloEnProyectoVacioYConJigPorRed(t *testing.T) {
	const remote = "https://jigd.ejemplo.dev"
	const title = "Traer un repositorio que tienes en tu computadora"
	for _, c := range []struct {
		name, public string
		offered      bool
	}{
		{"abierto", remote, true},
		{"cerrado", "", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			jd := jigdtest.Start(t)
			jd.Create("demo", map[string]string{"README.md": "# Demo\n"})
			jd.Create("vacio", map[string]string{})
			pool := dbtest.Pool(t)
			ctx := context.Background()
			cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", JigdPublicURL: c.public, OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true, DataDir: t.TempDir()}
			srv, err := web.New(ctx, cfg, pool, jigd.New(jd.Socket))
			if err != nil {
				t.Fatal(err)
			}
			srv.Bootstrap(ctx)
			q := store.New(pool)
			svc, _ := auth.New(pool, q, cfg.BaseURL, false)
			e := &env{srv: srv, h: srv.Handler(), service: svc, q: q, pl: pool}
			e.login(t)
			if _, err := pool.Exec(ctx, `UPDATE projects SET visibility = 'public'`); err != nil {
				t.Fatal(err)
			}

			b := expect(t, e.get(t, "/equipo/vacio/"), 200, "Primeros pasos en vacio")
			command := "jig --server " + remote + " git upload . --project vacio"
			if got := strings.Contains(b, title) && strings.Contains(b, command); got != c.offered {
				t.Errorf("proyecto vacío: ofrecido=%v", got)
			}
			if b := expect(t, e.get(t, "/equipo/demo/primeros-pasos"), 200, "Primeros pasos en demo"); strings.Contains(b, title) {
				t.Error("con un README no se ofrece")
			}
			e.cookie = nil
			if b := expect(t, e.get(t, "/equipo/vacio/"), 200, "Primeros pasos en vacio"); strings.Contains(b, title) {
				t.Error("sin cuenta no se ofrece")
			}
		})
	}
}

// jigdFiles guarda los archivos con los que se pidió nacer cada proyecto.
type jigdFiles struct {
	memJigd
	files map[string]int
}

func (j *jigdFiles) ProjectCreate(ctx context.Context, project string, files map[string]string, key, by string) (jigd.Created, error) {
	j.files[project] = len(files)
	return j.memJigd.ProjectCreate(ctx, project, files, key, by)
}

// «Voy a subir un repositorio que ya tengo» crea el proyecto sin archivos aunque el formulario traiga algunos marcados, y lleva a la
// orden. Con jig cerrado por red la opción no existe.
func TestCrearProyectoParaSubirUnRepositorio(t *testing.T) {
	for _, c := range []struct {
		name, public, location string
		files                  bool
	}{
		{"abierto", "https://jigd.ejemplo.dev", "/equipo/traido/primeros-pasos?nuevo=1&subir=1#traer-repo", false},
		{"cerrado", "", "/equipo/traido/primeros-pasos?nuevo=1", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t, func(cfg *config.Config) { cfg.JigdPublicURL = c.public })
			e.login(t)
			jd := &jigdFiles{files: map[string]int{}}
			svc, err := onboarding.New(e.pl, jd, authz.New(e.q.(*store.Queries)), make([]byte, 32), onboarding.Settings{WorkDir: t.TempDir()})
			if err != nil {
				t.Fatal(err)
			}
			e.srv.SetOnboarding(svc)
			if b := body(e.get(t, "/nuevo")); strings.Contains(b, `name="subir_repo"`) != (c.public != "") {
				t.Errorf("la opción en el formulario no sigue a jig por red")
			}
			w := e.cpost(t, "/nuevo", url.Values{"org": {"equipo"}, "nombre": {"traido"}, "visibilidad": {"private"}, "subir_repo": {"1"},
				"readme": {"1"}, "gitignore": {"1"}, "jigtoml": {"1"}, "plantilla": {"go"}, "licencia": {"mit"}})
			if w.Code != 303 || w.Header().Get("Location") != c.location {
				t.Fatalf("crear: %d %q", w.Code, w.Header().Get("Location"))
			}
			if got := jd.files["traido"] > 0; got != c.files {
				t.Errorf("archivos iniciales: %d", jd.files["traido"])
			}
		})
	}
}
