package terminal

import (
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"jighub/internal/analysis"
)

func TestLosTopesDelInformeSonLosDelServidor(t *testing.T) {
	if maxInforme != analysis.MaxRaw || maxInformeViaja != analysis.MaxBody {
		t.Errorf("topes distintos: %d %d", maxInforme, maxInformeViaja)
	}
}

type llegada struct {
	metodo, ruta, consulta, tipo, codificacion string
	cuerpo                                     []byte
	n                                          int
}

// servidorDeInformes apunta lo que llega, ya descomprimido, y contesta `respuesta`.
func servidorDeInformes(t *testing.T, estado int, respuesta string) (*httptest.Server, *llegada) {
	t.Helper()
	l := &llegada{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		l.n++
		l.metodo, l.ruta, l.consulta = r.Method, r.URL.EscapedPath(), r.URL.RawQuery
		l.tipo, l.codificacion = r.Header.Get("Content-Type"), r.Header.Get("Content-Encoding")
		var cuerpo io.Reader = r.Body
		if l.codificacion == "gzip" {
			zr, err := gzip.NewReader(r.Body)
			if err != nil {
				t.Error(err)
				return
			}
			cuerpo = zr
		}
		l.cuerpo, _ = io.ReadAll(cuerpo)
		w.WriteHeader(estado)
		_, _ = io.WriteString(w, respuesta)
	}))
	t.Cleanup(srv.Close)
	return srv, l
}

func TestEnviarInformes(t *testing.T) {
	srv, l := servidorDeInformes(t, http.StatusCreated, `{"reports":[{"id":"r1","tx":7,"kind":"sarif","tool":"lint","results":2,"current":true,"omitted":1}]}`)
	dir := conSesion(t, srv.URL)
	t.Chdir(t.TempDir())
	if err := os.WriteFile("res.sarif", []byte(`{"version":"2.1.0"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	code, out, errs := correr(dir, "analisis", "sarif", "o/p", "@7", "res.sarif", "--categoria", "linux")
	if code != 0 || !strings.Contains(out, "lint") || !strings.Contains(out, "2 resultados") || !strings.Contains(out, "1 fuera") {
		t.Fatalf("sarif: %d %q %q", code, out, errs)
	}
	if l.metodo != http.MethodPost || l.ruta != "/api/v1/projects/o/p/changes/7/analysis/sarif" || l.consulta != "category=linux" ||
		l.codificacion != "gzip" || string(l.cuerpo) != `{"version":"2.1.0"}` {
		t.Fatalf("petición: %+v", l)
	}

	// La cobertura llega con su formato, también desde una tubería.
	srvC, lc := servidorDeInformes(t, http.StatusCreated, `{"id":"r2","tx":7,"kind":"coverage","tool":"go","results":3,"lines_total":8,"lines_covered":7}`)
	code, out, errs = correrCon(conSesion(t, srvC.URL), "mode: set\n", false, "analisis", "cobertura", "o/p", "7", "-", "--formato", "go", "--quitar-prefijo", "ci/")
	if code != 0 || !strings.Contains(out, "87.5 %") {
		t.Fatalf("cobertura: %d %q %q", code, out, errs)
	}
	if lc.ruta != "/api/v1/projects/o/p/changes/7/analysis/coverage" || !strings.Contains(lc.consulta, "format=go") ||
		!strings.Contains(lc.consulta, "strip_prefix=ci%2F") || string(lc.cuerpo) != "mode: set\n" {
		t.Fatalf("petición: %+v", lc)
	}

	srvX, lx := servidorDeInformes(t, http.StatusCreated, `{"id":"r3","tx":7,"kind":"coverage","tool":"jacoco"}`)
	if code, _, errs = correr(conSesion(t, srvX.URL), "analisis", "cobertura", "o/p", "7", "res.sarif", "--formato", "jacoco", "--carpeta-fuentes", "modulo"); code != 0 {
		t.Fatalf("jacoco: %d %q", code, errs)
	}
	if !strings.Contains(lx.consulta, "format=jacoco") || !strings.Contains(lx.consulta, "source_root=modulo") {
		t.Fatalf("petición: %+v", lx)
	}

	antes := l.n
	for _, args := range [][]string{
		{"analisis", "cobertura", "o/p", "7", "res.sarif"},         // sin --formato
		{"analisis", "sarif", "o/p", "cero", "res.sarif"},          // @N mal
		{"analisis", "sarif", "o/p", "7", "no-existe.sarif"},       // sin archivo
		{"analisis", "sarif", "o/p", "7", "."},                     // una carpeta
		{"analisis", "sarif", "o/p", "7", "-"},                     // la entrada es una terminal
		{"analisis", "sarif", "o/p/q", "7", "res.sarif"},           // proyecto mal
		{"analisis", "descartar", "o/p", "../x", "--motivo", "no"}, // id mal
		{"analisis", "descartar", "o/p", "abc"},                    // sin motivo
		{"analisis", "resultados", "o/p", "--cambio", "@0"},        // @0
		{"analisis", "resultados", "o/p", "--limite", "1000"},      // página
	} {
		if code, _, errs := correr(dir, args...); code != salidaUso {
			t.Errorf("%v: %d %s", args, code, errs)
		}
	}
	if l.n != antes {
		t.Errorf("algo de lo mal escrito llegó al servidor: %d", l.n-antes)
	}
}

func TestUnInformeGrandeNoSeEnvia(t *testing.T) {
	srv, l := servidorDeInformes(t, http.StatusCreated, `{}`)
	dir := conSesion(t, srv.URL)
	t.Chdir(t.TempDir())
	f, err := os.Create("grande.sarif")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(maxInforme + 1); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	if code, _, errs := correr(dir, "analisis", "sarif", "o/p", "7", "grande.sarif"); code != salidaUso || l.n != 0 {
		t.Fatalf("%d %d %s", code, l.n, errs)
	}
}

func TestUnEnlaceNoSacaOtroArchivo(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("los enlaces piden permisos aparte")
	}
	srv, l := servidorDeInformes(t, http.StatusCreated, `{"reports":[]}`)
	dir := conSesion(t, srv.URL)
	fuera := t.TempDir()
	secreto := filepath.Join(fuera, "secreto")
	if err := os.WriteFile(secreto, []byte("no sale"), 0o600); err != nil {
		t.Fatal(err)
	}
	trabajo := t.TempDir()
	t.Chdir(trabajo)
	if err := os.Symlink(secreto, "informe.sarif"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(fuera, "informes"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(fuera, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	// Fuera de la carpeta de trabajo, el archivo nombrado tampoco puede ser un enlace.
	ajeno := filepath.Join(fuera, "sub", "enlace")
	if err := os.Symlink(secreto, ajeno); err != nil {
		t.Fatal(err)
	}
	for _, ruta := range []string{"informe.sarif", "informes/secreto", "./informes/secreto", ajeno} {
		if code, _, errs := correr(dir, "analisis", "sarif", "o/p", "7", ruta); code != salidaUso {
			t.Errorf("%s: %d %s", ruta, code, errs)
		}
	}
	if code, _, errs := correr(dir, "escribir", "o/p", "--base", "3", "--motivo", "x", "--poner", "informes/secreto"); code != salidaUso {
		t.Errorf("escribir por una carpeta enlazada: %d %s", code, errs)
	}
	if code, _, errs := correr(dir, "escribir", "o/p", "--base", "3", "--motivo", "x", "--notas-de", "informe.sarif", "--borrar", "a"); code != salidaUso {
		t.Errorf("notas por un enlace: %d %s", code, errs)
	}
	if l.n != 0 {
		t.Fatalf("salió algo: %+v", l)
	}
}

func TestVerYDescartarResultados(t *testing.T) {
	h := hostil
	var pedidos []string
	var cuerpo map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pedidos = append(pedidos, r.Method+" "+r.URL.RequestURI())
		list := func(x map[string]any) {
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{x}, "next_cursor": h})
		}
		switch {
		case r.Method == http.MethodPost:
			_ = json.NewDecoder(r.Body).Decode(&cuerpo)
			w.WriteHeader(http.StatusNoContent)
		case strings.HasSuffix(r.URL.Path, "/findings"):
			list(map[string]any{"id": h, "tx": 4, "tool": h, "rule_id": h, "level": h, "severity": h, "path": h, "line": 9, "message": h,
				"dismissed": map[string]any{"by": h, "reason": h}})
		case strings.HasSuffix(r.URL.Path, "/reports"):
			list(map[string]any{"id": h, "tx": 4, "kind": h, "tool": h, "category": h})
		default:
			list(map[string]any{"tx": 4, "path": h, "format": h, "category": h, "lines_total": 1000, "lines_covered": 999, "uncovered": [][2]int{{3, 5}, {9, 9}}})
		}
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	for _, args := range [][]string{
		{"analisis", "resultados", "o/p", "--estado", "all", "--cambio", "@4", "--seguridad", "--gravedad", "high"},
		{"analisis", "informes", "o/p"}, {"analisis", "cubierto", "o/p", "--ruta", "a.go"},
	} {
		code, out, errs := correr(dir, args...)
		if code != 0 || out == "" {
			t.Errorf("%v: %d %s", args, code, errs)
		}
		sinOrdenes(t, strings.Join(args, " "), out)
		_, out, _ = correr(dir, append(args, "--json")...)
		sinOrdenes(t, strings.Join(args, " ")+" --json", out)
	}
	if q := pedidos[0]; !strings.Contains(q, "state=all") || !strings.Contains(q, "tx=4") || !strings.Contains(q, "security=true") || !strings.Contains(q, "severity=high") {
		t.Errorf("consulta: %s", q)
	}
	if _, out, _ := correr(dir, "analisis", "cubierto", "o/p", "--ruta", "a.go"); !strings.Contains(out, "99.9 %") || !strings.Contains(out, "Sin cubrir: 3-5, 9") {
		t.Errorf("cobertura: %q", out)
	}
	pedidos = nil
	if code, _, errs := correr(dir, "analisis", "cubierto", "o/p", "--cambio", "@4", "--cambiadas"); code != 0 || !strings.Contains(pedidos[0], "changed=true") || !strings.Contains(pedidos[0], "tx=4") {
		t.Errorf("lo cambiado: %d %s %v", code, errs, pedidos)
	}
	if code, _, _ := correr(dir, "analisis", "cubierto", "o/p", "--cambiadas"); code == 0 {
		t.Error("--cambiadas sin --cambio")
	}

	pedidos = nil
	code, out, errs := correr(dir, "analisis", "descartar", "o/p", "abc-1", "--motivo", "falso positivo")
	if code != 0 || !strings.Contains(out, "abc-1") || cuerpo["reason"] != "falso positivo" {
		t.Fatalf("descartar: %d %s %s %v", code, out, errs, cuerpo)
	}
	if code, _, errs = correr(dir, "analisis", "reabrir", "o/p", "abc-1"); code != 0 {
		t.Fatalf("reabrir: %d %s", code, errs)
	}
	if strings.Join(pedidos, ";") != "POST /api/v1/projects/o/p/analysis/findings/abc-1/dismiss;POST /api/v1/projects/o/p/analysis/findings/abc-1/reopen" {
		t.Errorf("pedidos: %v", pedidos)
	}
}

func TestSinPermisoNoSeDescarta(t *testing.T) {
	srv, _ := servidorDeInformes(t, http.StatusForbidden, `{"error":{"code":"forbidden","message":"No puedes."}}`)
	dir := conSesion(t, srv.URL)
	if code, out, errs := correr(dir, "analisis", "descartar", "o/p", "abc", "--motivo", "x"); code != salidaPermiso || out != "" || !strings.Contains(errs, "No puedes.") {
		t.Fatalf("%d %q %q", code, out, errs)
	}
}

func TestBuscarIssuesYPropuestas(t *testing.T) {
	var pedido string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pedido = r.URL.RequestURI()
		_ = json.NewEncoder(w).Encode(map[string]any{"next_cursor": "c2", "data": []any{
			map[string]any{"type": "issue", "org": "o", "project": "p", "issue": map[string]any{"number": 3, "state": "open", "title": "uno" + hostil, "author": map[string]any{"handle": "ana"}}},
			map[string]any{"type": "proposal", "org": "o", "project": "q", "proposal": map[string]any{"number": 4, "state": "merged", "title": "dos\nfalsa", "author": "leo"}},
		}})
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "buscar-issues", "is:open fallo", "--limite", "5")
	if code != 0 || !strings.Contains(out, "o/p#3  issue  abierto") || !strings.Contains(out, "o/q#4  propuesta  unida  dos falsa  @leo") || !strings.Contains(out, "--cursor c2") {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	sinOrdenes(t, "buscar-issues", out)
	if !strings.HasPrefix(pedido, "/api/v1/search/issues?") || !strings.Contains(pedido, "limit=5") || !strings.Contains(pedido, "q=is%3Aopen+fallo") {
		t.Errorf("pedido: %s", pedido)
	}
}

func TestBorrarUnInforme(t *testing.T) {
	var metodo, ruta string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		metodo, ruta = r.Method, r.URL.Path
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	id := "7c9e6679-7425-40de-944b-e07fc1f90ae7"
	code, out, errs := correr(conSesion(t, srv.URL), "analisis", "borrar", "o/p", id)
	if code != 0 || metodo != http.MethodDelete || ruta != "/api/v1/projects/o/p/analysis/reports/"+id || !strings.Contains(out, id) {
		t.Fatalf("%d %s %s %q %q", code, metodo, ruta, out, errs)
	}
}
