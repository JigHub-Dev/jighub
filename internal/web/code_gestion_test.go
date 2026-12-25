package web_test

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"jighub/internal/store"
)

// Renombrar, mover y eliminar archivos y carpetas, y «Nueva carpeta» (internal/web/code_gestion.go), contra el jigd de juguete de
// code_edicion_test.go.

// poner entra de una vez varios archivos (un solo @N).
func (j *edToy) poner(files map[string]string) int {
	j.mu.Lock()
	defer j.mu.Unlock()
	next := edClone(j.trees[j.tip()])
	for p, c := range files {
		next[p] = c
	}
	return j.push("ana", "prepara", next)
}

// marcar da a una ruta el bit de ejecución o la vuelve un enlace simbólico.
func (j *edToy) marcar(exec, link string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if exec != "" {
		j.exec = map[string]bool{exec: true}
	}
	if link != "" {
		j.links = map[string]bool{link: true}
	}
}

func (j *edToy) frenar(n int) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.brake = n
}

// landFile es la entrada de `files` del último `land` para una ruta que se escribió (no la borrada).
func (j *edToy) landFile(path string) map[string]any {
	j.mu.Lock()
	defer j.mu.Unlock()
	if len(j.sent) == 0 {
		return nil
	}
	files, _ := j.sent[len(j.sent)-1]["files"].([]any)
	for _, one := range files {
		f := one.(map[string]any)
		if f["path"] == path && f["delete"] != true {
			return f
		}
	}
	return nil
}

var reHuella = regexp.MustCompile(`name="huella" value="([0-9a-f]{64})"`)

// gesAbrir abre la página de gestión y devuelve la huella que trae su formulario.
func gesAbrir(t *testing.T, e *env, url string, wants ...string) string {
	t.Helper()
	b := expect(t, e.get(t, url), 200, wants...)
	m := reHuella.FindStringSubmatch(b)
	if m == nil {
		t.Fatalf("%s no trae huella: %.400s", url, b)
	}
	return m[1]
}

func gesForm(base int, huella, orig, ruta, motivo string) url.Values {
	return url.Values{"base": {strconv.Itoa(base)}, "huella": {huella}, "ruta_orig": {orig}, "ruta": {ruta}, "motivo": {motivo}}
}

// gesQuedan comprueba que en @tx estén exactamente las rutas de si y ninguna de las de no.
func gesQuedan(t *testing.T, toy *edToy, tx int, si, no []string) {
	t.Helper()
	for _, p := range si {
		if _, ok := toy.file(tx, p); !ok {
			t.Errorf("@%d debía tener %s", tx, p)
		}
	}
	for _, p := range no {
		if _, ok := toy.file(tx, p); ok {
			t.Errorf("@%d no debía tener %s", tx, p)
		}
	}
}

func TestGestionMueveUnBinarioSinAbrirlo(t *testing.T) {
	e, toy := newEdEnv(t)
	toy.marcar("logo.png", "")
	h := gesAbrir(t, e, "/equipo/jig/mover/logo.png", "Renombrar o mover logo.png", `value="logo.png"`, `name="base" value="2"`)
	b := expect(t, e.get(t, "/equipo/jig/mover/logo.png"), 200)
	if strings.Contains(b, `name="contenido"`) {
		t.Error("mover no abre el contenido en un cuadro de texto")
	}

	edRedirect(t, e.postForm(t, "/equipo/jig/mover", gesForm(2, h, "logo.png", "img/marca.png", "el logo va con las imágenes")), "/equipo/jig/cambio/3")
	gesQuedan(t, toy, 3, []string{"img/marca.png", "a.go"}, []string{"logo.png"})
	if got, _ := toy.file(3, "img/marca.png"); got != edPN {
		t.Errorf("los bytes deben llegar iguales: %q", got)
	}
	if toy.lands() != 1 || toy.landArg(0, "base") != "@2" || toy.landArg(0, "if_unchanged_since") != "@2" {
		t.Errorf("un solo land sobre @2: %d %q %q", toy.lands(), toy.landArg(0, "base"), toy.landArg(0, "if_unchanged_since"))
	}
	if f := toy.landFile("img/marca.png"); f == nil || f["executable"] != true {
		t.Errorf("conserva el bit de ejecución: %v", f)
	}
	if got := toy.landArg(0, "task"); got != "Mover logo.png a img/marca.png desde la web" {
		t.Errorf("tarea: %q", got)
	}
	if got := toy.landArg(0, "motive"); got != "el logo va con las imágenes" {
		t.Errorf("motivo: %q", got)
	}
}

func TestGestionEliminaUnBinario(t *testing.T) {
	e, toy := newEdEnv(t)
	h := gesAbrir(t, e, "/equipo/jig/eliminar/logo.png", "Eliminar logo.png", "Vas a eliminar", "Eliminar el archivo")
	expect(t, e.postForm(t, "/equipo/jig/eliminar", edDelForm(2, h, "logo.png", "")), 422, "Escribe el motivo del cambio")
	expect(t, e.postForm(t, "/equipo/jig/eliminar", url.Values{"base": {"2"}, "motivo": {"x"}}), 400, "Falta el archivo")
	if toy.lands() != 0 {
		t.Fatalf("un borrado rechazado no llega a jig: %d", toy.lands())
	}
	edRedirect(t, e.postForm(t, "/equipo/jig/eliminar", edDelForm(2, h, "logo.png", "ya no se usa")), "/equipo/jig/cambio/3")
	gesQuedan(t, toy, 3, []string{"a.go", "README.md"}, []string{"logo.png"})
	gesQuedan(t, toy, 2, []string{"logo.png"}, nil)
	if got := toy.landArg(0, "task"); got != "Eliminar logo.png desde la web" {
		t.Errorf("tarea: %q", got)
	}
}

func TestGestionMueveUnaCarpetaEnUnSoloLand(t *testing.T) {
	e, toy := newEdEnv(t)
	toy.poner(map[string]string{"docs/a.md": "a\n", "docs/b/c.md": "c\n", "docs/b/logo.png": edPN}) // @3
	h := gesAbrir(t, e, "/equipo/jig/mover/docs", "Renombrar o mover la carpeta docs", "Toca 3 archivos", "docs/b/c.md")

	// «viejo/» la mete en viejo sin cambiarle el nombre.
	edRedirect(t, e.postForm(t, "/equipo/jig/mover", gesForm(3, h, "docs", "viejo/", "ordena")), "/equipo/jig/cambio/4")
	gesQuedan(t, toy, 4, []string{"viejo/docs/a.md", "viejo/docs/b/c.md", "viejo/docs/b/logo.png", "a.go"},
		[]string{"docs/a.md", "docs/b/c.md", "docs/b/logo.png"})
	if toy.lands() != 1 {
		t.Errorf("un solo land: %d", toy.lands())
	}
	if got := toy.landArg(0, "task"); got != "Mover la carpeta docs a viejo/docs desde la web" {
		t.Errorf("tarea: %q", got)
	}
}

func TestGestionRenombraSoloMayusculas(t *testing.T) {
	e, toy := newEdEnv(t)
	h := gesAbrir(t, e, "/equipo/jig/mover/README.md")
	edRedirect(t, e.postForm(t, "/equipo/jig/mover", gesForm(2, h, "README.md", "Readme.md", "mayúsculas")), "/equipo/jig/cambio/3")
	gesQuedan(t, toy, 3, []string{"Readme.md"}, []string{"README.md"})
}

func TestGestionNoEliminaLoQueNoSeVio(t *testing.T) {
	e, toy := newEdEnv(t)
	toy.poner(map[string]string{"docs/a.md": "a\n", "docs/b.md": "b\n"}) // @3
	h := gesAbrir(t, e, "/equipo/jig/eliminar/docs", "Eliminar la carpeta docs", "Toca 2 archivos", "Eliminar la carpeta")

	// Mientras tanto: aparece un archivo, cambia otro.
	toy.externo("bea", "añade c", "docs/c.md", "c\n", false) // @4
	toy.externo("bea", "toca a", "docs/a.md", "a2\n", false) // @5
	b := expect(t, e.postForm(t, "/equipo/jig/eliminar", edDelForm(3, h, "docs", "sobra la carpeta")), 409,
		"El tronco cambió mientras tanto", "No se hizo nada", "Archivos nuevos", "docs/c.md", "Archivos que cambiaron", "Toca 3 archivos",
		`name="base" value="5"`, `value="sobra la carpeta"`)
	if toy.lands() != 0 {
		t.Fatalf("no llega a jig: %d", toy.lands())
	}
	gesQuedan(t, toy, 5, []string{"docs/a.md", "docs/b.md", "docs/c.md"}, nil)

	// Ya visto lo nuevo, la segunda confirmación sí elimina las tres.
	nueva := reHuella.FindStringSubmatch(b)[1]
	edRedirect(t, e.postForm(t, "/equipo/jig/eliminar", edDelForm(5, nueva, "docs", "sobra la carpeta")), "/equipo/jig/cambio/6")
	gesQuedan(t, toy, 6, []string{"a.go"}, []string{"docs/a.md", "docs/b.md", "docs/c.md"})
}

func TestGestionConflictoJustoAlEntrar(t *testing.T) {
	e, toy := newEdEnv(t)
	toy.poner(map[string]string{"docs/a.md": "a\n"}) // @3
	h := gesAbrir(t, e, "/equipo/jig/mover/docs")
	toy.alAunir(func() { toy.cambio("bea", "toca a", "docs/a.md", "a2\n", false) })
	expect(t, e.postForm(t, "/equipo/jig/mover", gesForm(3, h, "docs", "guias", "renombra")), 409,
		"El tronco cambió mientras tanto", "Archivos que cambiaron", `value="guias"`, `value="renombra"`)
	gesQuedan(t, toy, toy.tipN(), []string{"docs/a.md"}, []string{"guias/a.md"})
}

func TestGestionLoQueSeAbrioYaNoEsta(t *testing.T) {
	e, toy := newEdEnv(t)
	h := gesAbrir(t, e, "/equipo/jig/mover/README.md")
	toy.externo("bea", "quita", "README.md", "", true)
	expect(t, e.postForm(t, "/equipo/jig/mover", gesForm(2, h, "README.md", "docs/LEEME.md", "mueve")), 409,
		"Ya no está en el tronco", `value="docs/LEEME.md"`, `value="mueve"`)
	if toy.lands() != 0 {
		t.Errorf("no llega a jig: %d", toy.lands())
	}
}

func TestGestionDestinosQueNoValen(t *testing.T) {
	e, toy := newEdEnv(t)
	toy.poner(map[string]string{"docs/a.md": "a\n", "guias/x.md": "x\n"}) // @3
	file := gesAbrir(t, e, "/equipo/jig/mover/README.md")
	dir := gesAbrir(t, e, "/equipo/jig/mover/docs")
	for _, c := range []struct {
		orig, huella, dest, want string
		code                     int
	}{
		{"README.md", file, "README.md", "es la misma", 422},
		{"README.md", file, "../fuera.md", "«..»", 422},
		{"README.md", file, "/abs.md", "relativa al proyecto", 422},
		{"README.md", file, `a\b.md`, "Usa «/»", 422},
		{"README.md", file, "a\x01.md", "caracteres de control", 422},
		{"README.md", file, ".git/config", "reservada", 422},
		{"README.md", file, ".jig/x", "reservada", 422},
		{"README.md", file, "a.go", "Ya existe a.go", 409},
		{"README.md", file, "A.GO", "mayúsculas", 409},
		{"README.md", file, "Docs/n.md", "mayúsculas", 409},
		{"README.md", file, "docs", "Ya hay una carpeta", 409},
		{"README.md", file, "a.go/n.md", "es un archivo, no una carpeta", 409},
		{"docs", dir, "docs/dentro", "dentro de sí mismo", 409},
		{"docs", dir, "DOCS/dentro", "dentro de sí mismo", 409},
		{"docs", dir, "guias", "Ya hay una carpeta", 409},
		{"docs", dir, "a.go", "Ya existe a.go", 409},
		{"docs", dir, strings.Repeat("n", 300), "demasiado largo", 422},
	} {
		expect(t, e.postForm(t, "/equipo/jig/mover", gesForm(3, c.huella, c.orig, c.dest, "m")), c.code, c.want)
	}
	if toy.lands() != 0 {
		t.Errorf("ninguno llega a jig: %d", toy.lands())
	}
	// La raíz no se mueve ni se elimina, y un formulario inventado no pasa.
	expect(t, e.get(t, "/equipo/jig/eliminar/"), 404, "La raíz del proyecto")
	expect(t, e.postForm(t, "/equipo/jig/eliminar", edDelForm(3, strings.Repeat("0", 64), "docs", "m")), 422, "no corresponde")
	expect(t, e.postForm(t, "/equipo/jig/eliminar", edDelForm(99, dir, "docs", "m")), 422, "vuelve a abrirla")
}

func TestGestionRechazaEnlacesSimbolicos(t *testing.T) {
	e, toy := newEdEnv(t)
	toy.poner(map[string]string{"docs/a.md": "a\n", "docs/enlace": "../a.go"}) // @3
	toy.marcar("", "docs/enlace")
	expect(t, e.get(t, "/equipo/jig/eliminar/docs"), 200, "enlace simbólico")
	b := expect(t, e.get(t, "/equipo/jig/mover/docs/enlace"), 200, "enlace simbólico")
	if strings.Contains(b, `name="huella"`) {
		t.Error("sin formulario: la web no toca enlaces")
	}
	if toy.lands() != 0 {
		t.Errorf("no llega a jig: %d", toy.lands())
	}
}

func TestGestionDiceLosTopesAntes(t *testing.T) {
	e, toy := newEdEnv(t)
	files := map[string]string{}
	for i := range 501 {
		files[fmt.Sprintf("muchos/%03d.txt", i)] = "x\n"
	}
	toy.poner(files)                                                           // @3
	toy.poner(map[string]string{"pesado/a.bin": strings.Repeat("x", 3<<20+1)}) // @4

	b := expect(t, e.get(t, "/equipo/jig/mover/muchos"), 200, "501 archivos", "hasta 500")
	if strings.Contains(b, `name="huella"`) {
		t.Error("pasado el tope no hay formulario")
	}
	expect(t, e.get(t, "/equipo/jig/mover/pesado"), 200, "hasta 3 MiB")
	// Eliminar no lleva contenido: 501 archivos y 3 MiB sí se pueden.
	gesAbrir(t, e, "/equipo/jig/eliminar/muchos", "Toca 501 archivos")
	gesAbrir(t, e, "/equipo/jig/eliminar/pesado")

	for i := range 500 {
		files[fmt.Sprintf("muchos/y%03d.txt", i)] = "y\n"
	}
	toy.poner(files) // @5
	expect(t, e.get(t, "/equipo/jig/eliminar/muchos"), 200, "1001 archivos", "hasta 1000")
}

func TestGestionFrenoDeBorradoMasivo(t *testing.T) {
	e, toy := newEdEnv(t)
	toy.poner(map[string]string{"docs/a.md": "a\n", "docs/b.md": "b\n"}) // @3
	toy.frenar(1)
	h := gesAbrir(t, e, "/equipo/jig/eliminar/docs")
	expect(t, e.postForm(t, "/equipo/jig/eliminar", edDelForm(3, h, "docs", "fuera")), 409,
		"jig frena los borrados grandes", "2 de los 5 archivos", `name="masivo"`, `value="fuera"`)
	gesQuedan(t, toy, toy.tipN(), []string{"docs/a.md", "docs/b.md"}, nil)

	f := edDelForm(3, h, "docs", "fuera")
	f.Set("masivo", "1")
	edRedirect(t, e.postForm(t, "/equipo/jig/eliminar", f), "/equipo/jig/cambio/4")
	gesQuedan(t, toy, 4, []string{"a.go"}, []string{"docs/a.md", "docs/b.md"})
}

func TestGestionZonaProtegidaRetiene(t *testing.T) {
	e, toy := newEdEnv(t)
	h := gesAbrir(t, e, "/equipo/jig/eliminar/a.go")
	toy.retener()
	expect(t, e.postForm(t, "/equipo/jig/eliminar", edDelForm(2, h, "a.go", "fuera")), 200,
		"El cambio espera una aprobación", "Eliminar a.go", "(A1)")
	edNoCambio(t, toy, 2)
}

func TestGestionSinPermisoPropone(t *testing.T) {
	e, toy := newEdEnv(t)
	toy.poner(map[string]string{"docs/a.md": "a\n", "docs/b.md": "b\n"}) // @3
	ctx := context.Background()
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: p.ID, Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	fuera := e.addUser(t, "fuera", "", false)
	e.sessionFor(t, fuera.ID)

	h := gesAbrir(t, e, "/equipo/jig/mover/docs", "Proponer el cambio", "Título de la propuesta", "se crea una propuesta")
	edRedirect(t, e.postForm(t, "/equipo/jig/mover", gesForm(3, h, "docs", "guias", "mueve las guías")), "/equipo/jig/propuestas/1")
	edNoCambio(t, toy, 3)
	if toy.lands() != 0 {
		t.Errorf("una propuesta no llama a land: %d", toy.lands())
	}
}

func TestGestionSinSesionNoHaceNada(t *testing.T) {
	e, toy := newEdEnv(t)
	h := gesAbrir(t, e, "/equipo/jig/eliminar/a.go")
	e.cookie = nil
	for _, p := range []string{"/equipo/jig/mover/a.go", "/equipo/jig/eliminar/a.go", "/equipo/jig/nueva-carpeta/"} {
		if w := e.get(t, p); w.Code == 200 {
			t.Errorf("GET %s sin sesión: %d", p, w.Code)
		}
	}
	e.postForm(t, "/equipo/jig/eliminar", edDelForm(2, h, "a.go", "m"))
	e.postForm(t, "/equipo/jig/mover", gesForm(2, h, "a.go", "b.go", "m"))
	edNoCambio(t, toy, 2)
	if toy.lands() != 0 {
		t.Errorf("sin sesión no llega nada a jig: %d", toy.lands())
	}
}

func TestGestionNuevaCarpeta(t *testing.T) {
	e, toy := newEdEnv(t)
	expect(t, e.get(t, "/equipo/jig/nueva-carpeta/"), 200, "Nueva carpeta", "jig no guarda carpetas vacías", `value="README.md"`)
	w := e.get(t, "/equipo/jig/nueva-carpeta/?carpeta=guias%2Fapi&archivo=intro.md")
	edRedirect(t, w, "/equipo/jig/crear/?archivo=guias%2Fapi%2Fintro.md")
	expect(t, e.get(t, "/equipo/jig/crear/?archivo=guias%2Fapi%2Fintro.md"), 200, `value="guias/api/intro.md"`)

	for q, want := range map[string]string{
		"carpeta=&archivo=a.md":        "Escribe el nombre de la carpeta",
		"carpeta=x&archivo=":           "primer archivo",
		"carpeta=x&archivo=y%2Fz":      "primer archivo",
		"carpeta=..%2Ffuera&archivo=a": "«..»",
		"carpeta=.git&archivo=a":       "reservada",
		"carpeta=a.go&archivo=a":       "Ya existe a.go",
		"carpeta=readme.md&archivo=a":  "mayúsculas",
	} {
		b := body(e.get(t, "/equipo/jig/nueva-carpeta/?"+q))
		if !strings.Contains(b, want) {
			t.Errorf("?%s debía decir %q", q, want)
		}
	}
	if toy.lands() != 0 {
		t.Errorf("elegir nombre no escribe nada: %d", toy.lands())
	}
}

func TestGestionBotonesEnLaVistaDeCodigo(t *testing.T) {
	e, toy := newEdEnv(t)
	toy.poner(map[string]string{"docs/a.md": "a\n"}) // @3

	// También en un binario, que no se edita.
	expect(t, e.get(t, "/equipo/jig/archivo/logo.png"), 200, `href="/equipo/jig/mover/logo.png"`, `href="/equipo/jig/eliminar/logo.png"`)
	expect(t, e.get(t, "/equipo/jig/arbol/docs"), 200, `href="/equipo/jig/crear/docs"`, `href="/equipo/jig/nueva-carpeta/docs"`,
		`href="/equipo/jig/mover/docs"`, `href="/equipo/jig/eliminar/docs"`)
	// La raíz no se mueve ni se elimina.
	b := expect(t, e.get(t, "/equipo/jig/arbol/"), 200, `href="/equipo/jig/nueva-carpeta/"`)
	if strings.Contains(b, `href="/equipo/jig/mover/"`) || strings.Contains(b, `href="/equipo/jig/eliminar/"`) {
		t.Error("la raíz no lleva mover ni eliminar")
	}
}

func TestGestionVerQueCambiaNoEscribe(t *testing.T) {
	e, toy := newEdEnv(t)
	base := toy.poner(map[string]string{"doc/a.md": "uno\n", "doc/sub/b.md": "dos\n"})
	h := gesAbrir(t, e, "/equipo/jig/mover/doc", "Ver qué cambia")
	f := gesForm(base, h, "doc", "guias", "") // sin motivo: mirar no lo pide
	f.Set("accion", "ver")
	expect(t, e.postForm(t, "/equipo/jig/mover", f), 200, "Así quedaría", "doc/sub/b.md", "guias/sub/b.md", "guias/a.md")
	f.Set("ruta", "a.go") // los mismos topes y choques que al hacerlo
	expect(t, e.postForm(t, "/equipo/jig/mover", f), 409, "a.go")
	if toy.lands() != 0 {
		t.Fatalf("mirar no llega a jig: %d", toy.lands())
	}
}

func TestGestionDuplicaUnaCarpetaSinTocarElOriginal(t *testing.T) {
	e, toy := newEdEnv(t)
	toy.conReglas()
	base := toy.poner(map[string]string{"doc/a.md": "uno\n", "doc/sub/b.md": "dos\n"})
	h := gesAbrir(t, e, "/equipo/jig/duplicar/doc", "Duplicar la carpeta doc", `value="doc-copia"`)
	f := gesForm(base, h, "doc", "guias", "una copia para la versión nueva")
	edRedirect(t, e.postForm(t, "/equipo/jig/duplicar", f), "/equipo/jig/cambio/"+strconv.Itoa(base+1))
	gesQuedan(t, toy, base+1, []string{"doc/a.md", "doc/sub/b.md", "guias/a.md", "guias/sub/b.md"}, nil)
	if got := toy.landArg(0, "task"); got != "Duplicar la carpeta doc en guias desde la web" {
		t.Errorf("tarea: %q", got)
	}
	// Ni encima de lo que hay ni con un nombre de claves.
	h = gesAbrir(t, e, "/equipo/jig/duplicar/a.go", `value="a-copia.go"`)
	f = gesForm(base+1, h, "a.go", "guias/a.md", "m")
	expect(t, e.postForm(t, "/equipo/jig/duplicar", f), 409, "Ya existe")
	f.Set("ruta", ".env")
	expect(t, e.postForm(t, "/equipo/jig/duplicar", f), 422, "no puede quedar en")
	if toy.lands() != 1 {
		t.Fatalf("lo rechazado no llega a jig: %d", toy.lands())
	}
}

func TestGestionCambiaElPermisoDeEjecucion(t *testing.T) {
	e, toy := newEdEnv(t)
	toy.marcar("a.go", "")
	h := gesAbrir(t, e, "/equipo/jig/permiso/a.go", "Permiso de ejecución de a.go", "Quitar el permiso")
	edRedirect(t, e.postForm(t, "/equipo/jig/permiso", gesForm(2, h, "a.go", "", "ya no se ejecuta")), "/equipo/jig/cambio/3")
	f := toy.landFile("a.go")
	if f == nil || f["executable"] != false {
		t.Errorf("manda el permiso quitado: %v", f)
	}
	if got := toy.landArg(0, "task"); got != "Quitar el permiso de ejecución a a.go desde la web" {
		t.Errorf("tarea: %q", got)
	}
	expect(t, e.get(t, "/equipo/jig/archivo/a.go"), 200, `href="/equipo/jig/permiso/a.go"`, `href="/equipo/jig/duplicar/a.go"`)
}
