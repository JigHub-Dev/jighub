package web_test

import (
	"context"
	"net/url"
	"testing"

	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/onboarding"
	"jighub/internal/store"
	"jighub/internal/web"
)

// En un proyecto enlazado (`jig push`) tampoco se ofrece restaurar, ni entra en el reemplazo en varios proyectos.
func TestEnlazadoNoOfreceRestaurarNiReemplazarEnLote(t *testing.T) {
	e, toy := newEdEnv(t)
	toy.externo("luis", "borra a.go", "a.go", "", true) // @3
	toy.mu.Lock()
	toy.linked = true
	toy.mu.Unlock()

	expect(t, e.get(t, "/equipo/jig/borrados"), 200, "borra a.go", authz.ReceiveOnlyPhrase)
	for _, p := range []string{"/equipo/jig/borrados", "/equipo/jig/historia/a.go"} {
		notContain(t, p, body(e.get(t, p)), "/equipo/jig/restaurar/")
	}
	notContain(t, "reemplazo en varios", body(e.get(t, "/orgs/equipo/reemplazar")), `name="p" value="jig"`)
	// Primeros pasos no enseña un ciclo que ahí se rechaza.
	expect(t, e.get(t, "/equipo/jig/primeros-pasos"), 200, "Este proyecto solo recibe")
	notContain(t, "primeros pasos", body(e.get(t, "/equipo/jig/primeros-pasos")), "Trabajar con jig")
	// Dice cómo entran los cambios en la máquina de origen, y «Cómo contribuir» no manda a unos pasos que aquí no están.
	expect(t, e.get(t, "/equipo/jig/primeros-pasos"), 200, "jig start")
	notContain(t, "cómo contribuir", body(e.get(t, "/equipo/jig/contribuir")), "Para traerlo a tu máquina")
}

// Desde jig 308 la dueña desenlaza el proyecto escribiendo su nombre, y vuelve a admitir cambios. Con un jigd anterior no se
// ofrece.
func TestDesenlazarDesdeAjustes(t *testing.T) {
	pool := dbtest.Pool(t)
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true, DataDir: t.TempDir()}
	toy := newEdToy(t)
	toy.linked = true
	jd := toy.client(t) // el mismo para el servidor y el servicio, como en producción
	srv, err := web.New(context.Background(), cfg, pool, jd)
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(context.Background())
	q := store.New(pool)
	svc, _ := auth.New(pool, q, cfg.BaseURL, false)
	e := &env{srv: srv, h: srv.Handler(), service: svc, q: q, pl: pool}
	onb, err := onboarding.New(pool, jd, authz.New(q), make([]byte, 32), onboarding.Settings{WorkDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	srv.SetOnboarding(onb)
	e.login(t)

	const page, post = "/equipo/jig/ajustes/avanzado", "/equipo/jig/ajustes/desenlazar"
	notContain(t, "jigd anterior", body(e.get(t, page)), "ajustes/desenlazar")

	// Otro servidor: la misma instalación tras actualizar jig (lo visto de antes aún vale, así que es un cliente nuevo).
	toy.v308 = true
	jd = toy.client(t)
	if srv, err = web.New(context.Background(), cfg, pool, jd); err != nil {
		t.Fatal(err)
	}
	if onb, err = onboarding.New(pool, jd, authz.New(q), make([]byte, 32), onboarding.Settings{WorkDir: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	srv.SetOnboarding(onb)
	e.srv, e.h = srv, srv.Handler()
	expect(t, e.get(t, page), 200, "Desenlazar del origen", "ajustes/desenlazar")

	e.cpost(t, post, url.Values{"confirmar": {"otro"}})
	if toy.unlinked {
		t.Fatal("se desenlazó sin escribir el nombre")
	}
	expect(t, e.cpost(t, post, url.Values{"confirmar": {"jig"}}), 303)
	if !toy.unlinked {
		t.Fatal("no llegó a jig")
	}
	notContain(t, "ya desenlazado", body(e.get(t, page)), "ajustes/desenlazar")
	notContain(t, "ya desenlazado", body(e.get(t, "/equipo/jig/historia/a.go")), authz.ReceiveOnlyPhrase)
	var audited int
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM audit_events WHERE action = $1`, onboarding.ActProjectPushUnlinked).Scan(&audited); err != nil || audited != 1 {
		t.Errorf("auditoría: %d %v", audited, err)
	}
}

// En un proyecto enlazado no se abren propuestas: ni botón ni formulario, y el envío se rechaza. Las abiertas se leen.
func TestEnlazadoNoOfreceNiAceptaPropuestas(t *testing.T) {
	pool := dbtest.Pool(t)
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true, DataDir: t.TempDir()}
	toy := newEdToy(t)
	srv, err := web.New(context.Background(), cfg, pool, toy.client(t))
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(context.Background())
	q := store.New(pool)
	svc, _ := auth.New(pool, q, cfg.BaseURL, false)
	e := &env{srv: srv, h: srv.Handler(), service: svc, q: q, pl: pool}
	e.login(t)
	form := url.Values{"titulo": {"Una guía"}, "modo": {"archivo"}, "ruta": {"docs/guia.md", "", ""}, "contenido": {"# Guía\n", "", ""}}
	expect(t, e.postForm(t, "/equipo/jig/propuestas", form), 303)

	toy.mu.Lock()
	toy.linked = true
	toy.mu.Unlock()
	// Otro cliente: lo que se vio antes de enlazar aún vale un rato.
	if srv, err = web.New(context.Background(), cfg, pool, toy.client(t)); err != nil {
		t.Fatal(err)
	}
	e.srv, e.h = srv, srv.Handler()

	form2 := expect(t, e.get(t, "/equipo/jig/propuestas/nueva"), 200, authz.ReceiveOnlyProposalPhrase)
	notContain(t, "propuesta nueva", form2, `name="titulo"`)
	expect(t, e.postForm(t, "/equipo/jig/propuestas", form), 409, authz.ReceiveOnlyProposalPhrase)
	list := expect(t, e.get(t, "/equipo/jig/propuestas"), 200, authz.ReceiveOnlyProposalPhrase, "Una guía")
	notContain(t, "lista", list, "/propuestas/nueva")
	notContain(t, "cómo contribuir", body(e.get(t, "/equipo/jig/contribuir")), "/propuestas/nueva")
	page := expect(t, e.get(t, "/equipo/jig/propuestas/1"), 200, "Una guía")
	notContain(t, "la abierta", page, "/propuestas/nueva", "/propuestas/1/repartir", "/propuestas/1/actualizar")
	// Tampoco se le sube otra versión: ni el editor ni el envío.
	edit := expect(t, e.get(t, "/equipo/jig/propuestas/1/actualizar"), 200, authz.ReceiveOnlyProposalPhrase)
	notContain(t, "editor de la versión", edit, `name="titulo"`)
	expect(t, e.postForm(t, "/equipo/jig/propuestas/1/actualizar", form), 409, authz.ReceiveOnlyProposalPhrase)
}
