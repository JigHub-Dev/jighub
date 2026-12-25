package web_test

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// GET /api/v1/projects/{org}/{project}/archive/{archive}: los bytes del botón Descargar, con token. Quien no ve el proyecto
// recibe lo mismo que ante uno que no existe, y los puestos de descarga son los de la web.
func TestArchivoDelCodigoPorLaAPI(t *testing.T) {
	e, d := newDlEnv(t)
	ctx := context.Background()
	ana := mustUser(t, e, "ana")
	eva, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "eva", DisplayName: "Eva"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: orgID(t, e), Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: p.ID, Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	tk := tokens.New(e.pl, authz.New(e.q))
	token := func(u store.User, perm authz.Action) string {
		t.Helper()
		raw, _, err := tk.Create(ctx, accounts.Caller{Actor: authz.ActorOf(u), IP: "203.0.113.1"},
			tokens.CreateInput{Owner: u, Name: "archivo-" + u.Handle + "-" + string(perm), Permissions: []authz.Action{perm}})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	pide := func(method, path, raw string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "http://localhost:8080/api/v1/projects/"+path, nil)
		if raw != "" {
			r.Header.Set("Authorization", "Bearer "+raw)
		}
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		return w
	}
	lee := token(ana, authz.ProjectRead)

	// HEAD, antes de que nada haya listado el árbol, contesta con la raíz.
	arboles, tandas, cats := d.arboles.Load(), d.tandas.Load(), d.cats.Load()
	if w := pide(http.MethodHead, "equipo/jig/archive/@2.zip", lee); w.Code != http.StatusOK || w.Body.Len() != 0 {
		t.Errorf("HEAD: %d con %d bytes", w.Code, w.Body.Len())
	}
	if arboles, tandas, cats = d.arboles.Load()-arboles, d.tandas.Load()-tandas, d.cats.Load()-cats; arboles != 1 || tandas != 0 || cats != 0 {
		t.Errorf("HEAD: %d tree, %d trunk_blobs y %d cat; quería solo el tree de la raíz", arboles, tandas, cats)
	}

	for _, name := range []string{"@2.tar.gz", "punta.zip"} {
		web := e.get(t, "/equipo/jig/descargar/"+name)
		api := pide(http.MethodGet, "equipo/jig/archive/"+name, lee)
		if web.Code != http.StatusOK || api.Code != http.StatusOK {
			t.Fatalf("%s: web %d, api %d %s", name, web.Code, api.Code, api.Body)
		}
		if !bytes.Equal(web.Body.Bytes(), api.Body.Bytes()) {
			t.Errorf("%s: la API no da los bytes de la web", name)
		}
		for _, h := range []string{"Content-Type", "Content-Disposition"} {
			if web.Header().Get(h) != api.Header().Get(h) {
				t.Errorf("%s: %s %q, en la web %q", name, h, api.Header().Get(h), web.Header().Get(h))
			}
		}
	}

	// Sin token, con un token que no lee proyectos y con el de una cuenta ajena: como un proyecto que no existe.
	for que, raw := range map[string]string{"sin token": "", "sin project.read": token(ana, authz.UserRead), "cuenta ajena": token(eva, authz.ProjectRead)} {
		oculto, falta := pide(http.MethodGet, "equipo/jig/archive/@2.tar.gz", raw), pide(http.MethodGet, "equipo/no-existe/archive/@2.tar.gz", raw)
		if oculto.Code != http.StatusNotFound || falta.Code != http.StatusNotFound || oculto.Header().Get("Content-Disposition") != "" {
			t.Errorf("%s: %d y %d, quería 404 en los dos", que, oculto.Code, falta.Code)
		}
	}
	for name, code := range map[string]int{"@9.zip": http.StatusNotFound, "@2.rar": http.StatusNotFound, "@2.zip?trunk=v1": http.StatusNotFound} { // v1 no existe (@3457: se baja de cualquier tronco)
		if w := pide(http.MethodGet, "equipo/jig/archive/"+name, lee); w.Code != code {
			t.Errorf("%s: %d, quería %d", name, w.Code, code)
		}
	}

	// Los topes y la puerta son los de la web.
	e.srv.SetDescargaTopes(0, 5, 1)
	if w := pide(http.MethodGet, "equipo/jig/archive/@2.zip", lee); w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("tope de archivos: %d", w.Code)
	}
	if !e.srv.OcuparDescarga(p.ID) {
		t.Fatal("el puesto debía estar libre")
	}
	defer e.srv.LiberarDescarga(p.ID)
	if w := pide(http.MethodGet, "equipo/jig/archive/@2.zip?path=bin", lee); w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" {
		t.Errorf("sin puesto: %d Retry-After=%q", w.Code, w.Header().Get("Retry-After"))
	}
}
