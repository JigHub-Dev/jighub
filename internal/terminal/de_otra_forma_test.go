package terminal

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
)

// Lo escrito de memoria dice cuál es la orden de aquí, sin sesión ni servidor, y no la que más se le parece en letras
// («propuesta listar» no es «propuesta listo», ni «issue listar» es «issue vistas»).
func TestLoEscritoDeMemoriaDiceLaOrden(t *testing.T) {
	for _, c := range []struct{ escrito, quiero string }{
		{"issue listar o/p", "«jh issues»"},
		{"issue lista o/p", "«jh issues»"},
		{"propuesta listar o/p", "«jh propuestas»"},
		{"cola listar o/p", "«jh cola ver»"},
		{"issue crear o/p --titulo T", "«jh issue abrir»"},
		{"issue show o/p 1", "«jh issue ver»"},
		{"propuesta merge o/p 2", "«jh propuesta unir»"},
		{"propuesta aprobar o/p 2", "--visto-bueno"},
		{"propuesta rechazar o/p 2", "--pide-cambios"},
		{"issue buscar o/p x", "«jh buscar-issues»"},
		{"aviso leer 3", "«jh aviso visto»"},
		{"crear proyecto o/p", "«jh proyecto crear»"},
		{"ver issue o/p 1", "«jh issue ver»"},
		{"abrir issue o/p", "«jh issue abrir»"},
		{"Issue ver o/p 1", "en minúsculas"},
		{"notificaciones", "«jh avisos»"},
		{"login", "«jh entrar»"},
		{"cerrar o/p 1", "jh issue cerrar, jh propuesta cerrar"},
		{"ayuda issue listar", "«jh issues»"},
		{"ayuda revisar propuesta", "«jh propuesta revisar»"},
		// Lo que ya hacía el parecido por letras sigue igual.
		{"isues o/p", "¿Querías «jh issues»?"},
	} {
		code, _, errs := correr(t.TempDir(), strings.Fields(c.escrito)...)
		if code != salidaUso || !strings.Contains(errs, c.quiero) {
			t.Errorf("%q: %d, quería %q en %s", c.escrito, code, c.quiero, errs)
		}
	}
	// «ayuda» de una orden seguida de algo que no es nada enseña esa orden, no una lista vacía.
	if code, _, errs := correr(t.TempDir(), "ayuda", "revisar", "cosas"); code != salidaUso || !strings.Contains(errs, "Uso: jh revisar <org/proyecto>") {
		t.Errorf("ayuda revisar cosas: %d %s", code, errs)
	}
}

// Las tablas solo nombran órdenes y opciones que existen: una que cambie de nombre no puede quedarse aquí.
func TestLasOtrasFormasApuntanALoQueHay(t *testing.T) {
	todas := ordenes()
	for escrito, f := range frasesDeOtraForma {
		if _, ok := buscarOrden(todas, f.ruta); !ok {
			t.Errorf("%q apunta a %q, que no existe", escrito, f.ruta)
		}
		if _, ok := buscarOrden(todas, escrito); ok {
			t.Errorf("%q ya es una orden: su frase no se diría nunca", escrito)
		}
	}
	for escrito, ruta := range sueltasDeOtraForma {
		if _, ok := buscarOrden(todas, ruta); !ok {
			t.Errorf("%q apunta a %q, que no existe", escrito, ruta)
		}
	}
	opciones := map[string]bool{}
	for _, o := range todas {
		for _, x := range append(append([]string{}, o.marcas...), o.valores...) {
			opciones[x] = true
		}
	}
	for escrita, aqui := range otrasOpciones {
		for _, x := range aqui {
			if !opciones[x] {
				t.Errorf("--%s apunta a --%s, que ninguna orden tiene", escrita, x)
			}
		}
	}
}

// Lo que sobra y las opciones de memoria dicen dónde va lo escrito.
func TestLoQueSobraDiceDondeVa(t *testing.T) {
	for _, c := range []struct {
		args   []string
		quiero string
	}{
		{[]string{"issue", "abrir", "o/p", "El", "login"}, "El título va en --titulo"},
		{[]string{"issue", "comentar", "o/p", "1", "hola"}, "va en --texto"},
		{[]string{"issues", "listar", "o/p"}, "ya lista"},
		{[]string{"buscar", "o/p", "hola"}, "--proyecto org/proyecto"},
		{[]string{"buscar", "login", "falla"}, "entre comillas"},
		{[]string{"buscar-issues", "o/p", "login"}, "proyecto:org/nombre"},
		{[]string{"buscar-simbolos", "o/p", "x"}, "--en org/proyecto"},
		{[]string{"issue", "cerrar", "o/p", "1", "--comentario", "hecho"}, "¿Querías «--texto»?"},
		{[]string{"propuesta", "revisar", "o/p", "2", "--aprobar"}, "¿Querías «--visto-bueno»?"},
		{[]string{"esperar", "propuesta", "o/p", "2", "--timeout", "30s"}, "¿Querías «--max»?"},
	} {
		code, _, errs := correr(t.TempDir(), c.args...)
		if code != salidaUso || !strings.Contains(errs, c.quiero) {
			t.Errorf("%v: %d, quería %q en %s", c.args, code, c.quiero, errs)
		}
	}
}

// «retomar» también trae tus propuestas sin unir, que /user/resume no manda, y marca las de cambios pedidos; sin permiso para
// leerlas, lo demás sale.
func TestRetomarTraeTusPropuestasSinUnir(t *testing.T) {
	estado := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/user/resume":
			_, _ = io.WriteString(w, `{"agent":"bot"}`)
		case "/api/v1/proposals":
			if estado != http.StatusOK {
				w.WriteHeader(estado)
				_, _ = io.WriteString(w, `{"error":{"code":"forbidden","message":"no"}}`)
				return
			}
			_, _ = io.WriteString(w, `{"data":[{"org":"o","project":"p","number":2,"title":"Por rehacer","review":"request_changes"},
				{"org":"o","project":"p","number":3,"title":"Aprobada","review":"approve"}]}`)
		}
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	code, out, errs := correr(dir, "retomar")
	if code != salidaBien || !strings.Contains(out, "o/p#2  Por rehacer  (cambios pedidos)") || !strings.Contains(out, "o/p#3  Aprobada\n") ||
		strings.Contains(out, "nada a medias") {
		t.Errorf("con dos sin unir: %d %q %s", code, out, errs)
	}
	code, out, errs = correr(dir, "retomar", "--campos", "proposals_to_redo.number")
	if code != salidaBien || !strings.Contains(out, `"number": 2`) || strings.Contains(out, `"number": 3`) {
		t.Errorf("como datos: %d %q %s", code, out, errs)
	}
	estado = http.StatusForbidden
	code, out, errs = correr(dir, "retomar")
	if code != salidaBien || !strings.Contains(out, "No tenías nada a medias") {
		t.Errorf("sin permiso de leer propuestas: %d %q %s", code, out, errs)
	}
}

// Sin haberlo mirado todo, «retomar» no afirma que no hubiera nada a medias.
func TestRetomarNoAfirmaVacioSiNoLoMiroTodo(t *testing.T) {
	respuesta := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1/proposals" {
			_, _ = io.WriteString(w, `{"data":[]}`)
			return
		}
		_, _ = io.WriteString(w, respuesta)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	for _, c := range []string{`{"agent":"bot","incomplete":["queue"]}`, `{"agent":"bot","truncated":true}`} {
		respuesta = c
		code, out, errs := correr(dir, "retomar")
		if code != salidaBien || strings.Contains(out, "No tenías nada a medias") || !strings.Contains(out, "no se miró todo") {
			t.Errorf("%s: %d %q %s", c, code, out, errs)
		}
	}
}

// Revisar con el número de una propuesta dice con qué orden va; con un @N, no.
func TestRevisarUnNumeroDePropuestaDiceComo(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"error":{"code":"not_found","message":"No existe ese cambio."}}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	const pista = "jh propuesta revisar o/p 2 --version V --visto-bueno"
	if code, _, errs := correr(dir, "revisar", "o/p", "2", "--ok"); code != salidaNoExiste || !strings.Contains(errs, pista) {
		t.Errorf("con un número: %d %s", code, errs)
	}
	if code, _, errs := correr(dir, "revisar", "o/p", "@2", "--ok"); code != salidaNoExiste || strings.Contains(errs, pista) {
		t.Errorf("con un @N: %d %s", code, errs)
	}
}

// Sin jig en la máquina, --carpeta lo dice y da la otra vía.
func TestProponerDeCarpetaSinJigLoDice(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	cfg := conSesion(t, srv.URL)
	var out, errb bytes.Buffer
	code := Ejecutar(context.Background(), Entorno{Args: []string{"propuesta", "abrir", "o/p", "--titulo", "T", "--carpeta", "."},
		Entrada: strings.NewReader(""), EntradaEsTerminal: true, Salida: &out, Errores: &errb,
		Var: func(k string) string {
			if k == variableConfig {
				return cfg
			}
			return ""
		}, Maquina: "prueba", Sistema: "prueba",
		Jig: func(context.Context, string, ...string) ([]byte, error) {
			return nil, &exec.Error{Name: "jig", Err: exec.ErrNotFound}
		}})
	if code == salidaBien || !strings.Contains(errb.String(), "No encuentro jig") || !strings.Contains(errb.String(), "--poner") {
		t.Errorf("sin jig: %d %s", code, errb.String())
	}
}
