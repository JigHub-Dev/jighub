package web_test

import (
	"net/http"
	"net/url"
	"testing"
)

// Restaurar una carpeta entera (code_restaurar_carpeta.go): el GET dice qué cambia y no escribe; confirmar entra todo en un
// solo cambio (o nada).

const restaurarDocs = "/equipo/jig/restaurar/docs"

// carpetaEnv deja docs/ en @3 (uno.md, dos.md) y lo cambia en @4: cambia uno, borra dos y añade tres.
func carpetaEnv(t *testing.T) (*env, *edToy) {
	t.Helper()
	e, toy := newEdEnv(t)
	toy.poner(map[string]string{"docs/uno.md": "uno\n", "docs/dos.md": "dos\n"}) // @3
	toy.externo("luis", "cambia uno", "docs/uno.md", "uno cambiado\n", false)    // @4
	toy.externo("luis", "borra dos", "docs/dos.md", "", true)                    // @5
	toy.externo("luis", "añade tres", "docs/tres.md", "tres\n", false)           // @6
	return e, toy
}

func TestRestaurarCarpetaEnUnSoloCambio(t *testing.T) {
	e, toy := carpetaEnv(t)

	expect(t, e.get(t, restaurarDocs+"?de=3"), 200, "Restaurar la carpeta docs", `name="de" value="@3"`, `name="visto" value="6"`,
		"3 archivos cambian", "docs/uno.md", "docs/dos.md", "docs/tres.md", "Vuelve", "Se borra", "Restaurar en el tronco")
	if n := toy.lands(); n != 0 {
		t.Fatalf("mirar no escribe: %d land", n)
	}

	edRedirect(t, e.postForm(t, restaurarDocs, url.Values{"de": {"3"}, "visto": {"6"}, "motivo": {"vuelve docs"}}), "/equipo/jig/cambio/7")
	gesQuedan(t, toy, 7, []string{"docs/uno.md", "docs/dos.md", "a.go"}, []string{"docs/tres.md"})
	if got, _ := toy.file(7, "docs/uno.md"); got != "uno\n" {
		t.Errorf("uno en @7: %q", got)
	}
	if n := toy.lands(); n != 1 {
		t.Fatalf("un solo cambio: %d land", n)
	}
	if toy.landArg(0, "task") != "Restaurar docs desde la web" || toy.landArg(0, "base") != "@6" {
		t.Errorf("land: %q %q", toy.landArg(0, "task"), toy.landArg(0, "base"))
	}
	expect(t, e.get(t, restaurarDocs+"?de=3"), http.StatusConflict, "Ya está como en @3")
}

// Si algo entra en la carpeta entre mirar y confirmar, no se escribe nada; lo de fuera de la carpeta no estorba.
func TestRestaurarCarpetaNoPisaLoNuevo(t *testing.T) {
	e, toy := carpetaEnv(t)
	toy.externo("bea", "otra cosa", "a.go", "package a\n", false) // @7, fuera
	expect(t, e.postForm(t, restaurarDocs, url.Values{"de": {"3"}, "visto": {"5"}, "motivo": {"vuelve"}}), http.StatusConflict, "La carpeta cambió")
	if n := toy.lands(); n != 0 {
		t.Fatalf("no debe llegar a jig: %d land", n)
	}
	edRedirect(t, e.postForm(t, restaurarDocs, url.Values{"de": {"3"}, "visto": {"6"}, "motivo": {"vuelve"}}), "/equipo/jig/cambio/8")
}

// Un archivo que parece guardar secretos pide confirmarlo por su ruta; sin eso no entra nada de la carpeta.
func TestRestaurarCarpetaPideConfirmarSecretos(t *testing.T) {
	e, toy := newEdEnv(t)
	toy.conReglas()
	toy.poner(map[string]string{"conf/secrets.yaml": "a: 1\n", "conf/b.txt": "b\n"}) // @3
	toy.externo("luis", "quita secretos", "conf/secrets.yaml", "", true)             // @4
	form := url.Values{"de": {"3"}, "visto": {"4"}, "motivo": {"vuelve conf"}}
	expect(t, e.postForm(t, "/equipo/jig/restaurar/conf", form), http.StatusUnprocessableEntity, `name="secreto" value="conf/secrets.yaml"`)
	if n := toy.lands(); n != 0 {
		t.Fatalf("no debe llegar a jig: %d land", n)
	}
	form.Set("secreto", "conf/secrets.yaml")
	edRedirect(t, e.postForm(t, "/equipo/jig/restaurar/conf", form), "/equipo/jig/cambio/5")
}

func TestRestaurarCarpetaSeOfreceEnElArbolYLaHistoria(t *testing.T) {
	e, _ := carpetaEnv(t)
	expect(t, e.get(t, "/equipo/jig/arbol/@3/docs"), 200, restaurarDocs+"?de=3", "Restaurar esta carpeta")
	expect(t, e.get(t, "/equipo/jig/historia/docs"), 200, restaurarDocs+"?de=", "Restaurar la carpeta como en @")
}

// Lo mismo en una carpeta: se marcan las rutas que jig nombra.
func TestRestaurarCarpetaPisadaPideConfirmar(t *testing.T) {
	e, toy := carpetaEnv(t)
	toy.clobber = true
	form := url.Values{"de": {"3"}, "visto": {"6"}, "motivo": {"vuelve docs"}}
	expect(t, e.postForm(t, restaurarDocs, form), http.StatusConflict, `name="reemplazar" value="docs/uno.md"`)
	if _, ok := toy.file(7, "docs/uno.md"); ok {
		t.Fatal("sin confirmar no entra nada")
	}
	form.Add("reemplazar", "docs/uno.md")
	edRedirect(t, e.postForm(t, restaurarDocs, form), "/equipo/jig/cambio/7")
}
