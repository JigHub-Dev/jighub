package terminal

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"
)

// hostil junta lo que una terminal obedecería: CSI, OSC 52 y 8, C1, retorno de carro, dirección de texto, separador de línea,
// etiquetas invisibles y DEL.
const hostil = "\x1b[2J\x1b]52;c;aGk=\x07\x1b]8;;http://malo\x1b\\\u009b31m\u009d0;t\u009c\r\b\x7f\u202e\u2066\u200b\u2028\U000e0041\x00fin"

const tokenAgente = "jh_agt_0123456789abcdefghijABCDEFGHIJ0123456789"

func correrCon(dir, entrada string, esTerminal bool, args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := Ejecutar(context.Background(), Entorno{Args: args, Entrada: strings.NewReader(entrada), EntradaEsTerminal: esTerminal, Salida: &out, Errores: &errb,
		Var: func(k string) string {
			if k == variableConfig {
				return dir
			}
			return ""
		}, Maquina: "prueba", Sistema: "prueba"})
	return code, out.String(), errb.String()
}

func correr(dir string, args ...string) (int, string, string) {
	return correrCon(dir, "", true, args...)
}

// conSesion deja guardada la sesión de un token contra ese servidor.
func conSesion(t *testing.T, base string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "cfg")
	if err := (almacen{dir}).de(base).guardar(sesion{Servidor: base, Clase: claseToken, Token: tokenAgente}); err != nil {
		t.Fatal(err)
	}
	return dir
}

func sinOrdenes(t *testing.T, que, s string) {
	t.Helper()
	if !utf8.ValidString(s) {
		t.Errorf("%s: no es UTF-8: %q", que, s)
	}
	for _, r := range s {
		if peligroso(r) {
			t.Errorf("%s: sale U+%04X: %q", que, r, s)
			return
		}
	}
}

func TestLimpiarQuitaLoQueLaTerminalObedece(t *testing.T) {
	for _, a := range []string{hostil, "a\x1b[31mb", "\x9b31m", "\xff\xfe", "a\rsobrescribe", "\u202eexe.txt", "\U000e0001\U000e007f", "\ufeffx"} {
		sinOrdenes(t, "limpiar", limpiar(a))
	}
	bueno := "línea\n\tsangrada 👩\u200d💻 می\u200cخواهم"
	if got := limpiar(bueno); got != bueno {
		t.Errorf("se perdió texto bueno: %q", got)
	}
	if got := linea("uno\ndos\t tres\x1b"); got != "uno dos tres" {
		t.Errorf("linea: %q", got)
	}
	if got := bloque("a\r\nb"); got != "  | a\n  | b\n" {
		t.Errorf("bloque: %q", got)
	}
}

// respuestasHostiles contesta cada ruta con el texto hostil en todos los campos que el programa enseña.
func respuestasHostiles() http.Handler {
	h := hostil
	quien := map[string]any{"handle": h, "kind": h}
	cm := map[string]any{"author": quien, "body": h, "anchor": map[string]any{"path": h, "line": 1}, "hidden_text": true}
	list := func(x map[string]any) any { return map[string]any{"data": []any{x}, "next_cursor": h} }
	b := "/api/v1/projects/o/p"
	routes := map[string]any{
		"/api/v1/user":               map[string]any{"handle": h, "kind": h, "token": map[string]any{"permissions": []string{h}}},
		"/api/v1/user/notifications": list(map[string]any{"title": h, "body": h, "url": h, "project": h, "urgency": h, "state": h}),
		b + "/issues":                list(map[string]any{"number": 1, "title": h, "state": h, "author": quien, "labels": []any{map[string]any{"name": h}}}),
		b + "/issues/1": map[string]any{"number": 1, "title": h, "state": h, "state_reason": h, "url": h, "body": h, "author": quien, "assignees": []any{quien},
			"thread": []any{cm}, "thread_next_cursor": h, "text_version": h},
		b + "/proposals": list(map[string]any{"number": 1, "title": h, "state": h, "author": h}),
		b + "/proposals/1": map[string]any{"number": 1, "title": h, "state": h, "author": h, "url": h, "body": h, "pending_approval": h,
			"text_version": h, "labels": []any{map[string]any{"name": h}},
			"changes": []any{map[string]any{"path": "x", "op": h, "diff": h, "note": h}}, "checks": []any{map[string]any{"name": h, "state": h, "detail": h}},
			"fixes": []any{map[string]any{"number": 2, "project": h, "title": h}}},
		b + "/proposals/1/diff":     map[string]any{"number": 1, "diff": h, "omitted": []string{h}},
		b + "/proposals/1/comments": list(map[string]any{"id": h, "comments": []any{cm}}),
		b + "/proposals/1/verdicts": map[string]any{"required": true, "approvals": 1, "blocking": []string{h}, "missing": h,
			"verdicts": []any{map[string]any{"id": h, "reviewer": quien, "version": 1, "verdict": h, "why": h}}},
		b + "/changes": list(map[string]any{"tx": 1, "agent": h, "motive": h, "review": h}),
		b + "/changes/1": map[string]any{"tx": 1, "kind": h, "agent_says": map[string]any{"motive": h, "task": h, "notes": h}, "server_saw": map[string]any{"agent": h},
			"changed_files": []any{map[string]any{"path": h, "op": h}}},
		b + "/changes/1/diff":    map[string]any{"files": []any{map[string]any{"path": h, "op": h, "note": h, "diff": h}}},
		b + "/changes/1/reviews": list(map[string]any{"id": h, "state": h, "reviewer": h, "body": h, "resolution": h, "open": true}),
		b + "/approvals":         list(map[string]any{"id": h, "state": h, "agent": h, "motive": h, "zones": []string{h}, "paths": []any{map[string]any{"path": h, "op": h}}}),
		b + "/releases":          list(map[string]any{"tag": h, "title": h, "state": h}),
		b + "/releases/v1": map[string]any{"tag": h, "title": h, "state": h, "url": h, "notes": h,
			"assets": []any{map[string]any{"name": h, "state": h, "download_url": h, "sha256": h}}},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch x, ok := routes[r.URL.Path]; {
		case ok:
			_ = json.NewEncoder(w).Encode(x)
		case r.URL.Path == b+"/issues/2":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, h)
		default:
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"code": h, "message": h, "request_id": h}})
		}
	})
}

func TestNingunTextoDelServidorMandaOrdenes(t *testing.T) {
	srv := httptest.NewServer(respuestasHostiles())
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	for _, args := range [][]string{
		{"quien"}, {"avisos"}, {"issues", "o/p"}, {"issue", "ver", "o/p", "1"}, {"issue", "ver", "o/p", "2"}, {"issue", "ver", "o/p", "3"},
		{"propuestas", "o/p"}, {"propuesta", "ver", "o/p", "1", "--diff", "x"}, {"propuesta", "comentarios", "o/p", "1"}, {"propuesta", "diff", "o/p", "1"},
		{"cambios", "o/p"}, {"cambio", "ver", "o/p", "@1"}, {"cambio", "ver", "o/p", "@1", "--diff"}, {"revisiones", "o/p", "@1"},
		{"aprobaciones", "o/p"}, {"versiones", "o/p"}, {"version", "ver", "o/p", "v1"}, {"version", "ver", "o/p", "v2"},
	} {
		name := strings.Join(args, " ")
		_, out, errs := correr(dir, args...)
		sinOrdenes(t, name, out)
		sinOrdenes(t, name+" (errores)", errs)
		if out+errs == "" {
			t.Errorf("%s: no salió nada", name)
		}
		_, out, errs = correr(dir, append(args, "--json")...)
		sinOrdenes(t, name+" --json", out)
		sinOrdenes(t, name+" --json (errores)", errs)
	}
}

func TestElJSONEscapaSinCambiarElValor(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]any{"number": 12345678901234567, "title": hostil + "\tx\ny"}}})
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "issues", "o/p", "--json")
	if code != 0 {
		t.Fatalf("%d %s", code, errs)
	}
	sinOrdenes(t, "json", out)
	var got struct {
		Data []struct {
			Number json.Number `json:"number"`
			Title  string      `json:"title"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	if got.Data[0].Title != hostil+"\tx\ny" || got.Data[0].Number != "12345678901234567" {
		t.Errorf("cambió el valor: %q %s", got.Data[0].Title, got.Data[0].Number)
	}
}

func TestElTokenNoSeImprimeAunqueElServidorLoRepita(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		eco := r.Header.Get("Authorization")
		if strings.HasSuffix(r.URL.Path, "/issues") {
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]any{"number": 1, "title": eco}}})
			return
		}
		w.WriteHeader(http.StatusForbidden)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"code": "forbidden", "message": eco}})
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	for _, args := range [][]string{{"issues", "o/p"}, {"issues", "o/p", "--json"}, {"propuestas", "o/p"}, {"propuestas", "o/p", "--json"}} {
		_, out, errs := correr(dir, args...)
		if strings.Contains(out+errs, tokenAgente) || !strings.Contains(out+errs, "[oculto]") {
			t.Errorf("%v: %s %s", args, out, errs)
		}
	}
}

func TestNoSigueRedirecciones(t *testing.T) {
	var llegadas atomic.Int32
	otro := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { llegadas.Add(1) }))
	defer otro.Close()
	for _, estado := range []int{301, 302, 303, 307, 308} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, otro.URL+r.URL.Path, estado) }))
		dir := conSesion(t, srv.URL)
		for _, args := range [][]string{{"issues", "o/p"}, {"issue", "comentar", "o/p", "1", "--texto", "x"}} {
			if code, _, errs := correr(dir, args...); code != salidaServidor || !strings.Contains(errs, "otra dirección") {
				t.Errorf("%d %v: %d %s", estado, args, code, errs)
			}
		}
		srv.Close()
	}
	if n := llegadas.Load(); n != 0 {
		t.Errorf("llegaron %d peticiones a otro servidor", n)
	}
}

func TestDireccionDelServidor(t *testing.T) {
	for raw, quiero := range map[string]string{
		"jighub.ejemplo.com": "https://jighub.ejemplo.com", "HTTPS://JigHub.Ejemplo.com:443/": "https://jighub.ejemplo.com",
		"https://j.test:8443": "https://j.test:8443", "http://localhost:8080/": "http://localhost:8080", "http://127.0.0.1:80": "http://127.0.0.1",
		"http://[::1]:9": "http://[::1]:9", "http://Prueba.localhost:9": "http://prueba.localhost:9",
	} {
		if got, err := servidor(raw); err != nil || got != quiero {
			t.Errorf("%s: %q %v", raw, got, err)
		}
	}
	for _, raw := range []string{"", "http://jighub.ejemplo.com", "http://localhost.malo.com", "http://prueba.localhost.malo.com", "http://malolocalhost", "http://127.0.0.2", "ftp://a.com", "https://u:p@a.com", "https://a.com@b.com",
		"https://a.com/ruta", "https://a.com?x=1", "https://a.com#f", tokenAgente, "https://" + tokenAgente} {
		got, err := servidor(raw)
		if err == nil {
			t.Errorf("%q: se aceptó como %q", raw, got)
		} else if raw != "" && strings.Contains(err.Error(), raw) {
			t.Errorf("el error repite lo escrito: %v", err)
		}
	}
}

// Un nombre bajo .localhost se marca contra esta máquina; los demás, tal cual.
func TestNombreBajoLocalhostVaAEstaMaquina(t *testing.T) {
	var marcadas []string
	marcar := marcarEnLocal(func(_ context.Context, _, dir string) (net.Conn, error) {
		marcadas = append(marcadas, dir)
		return nil, nil
	})
	for _, dir := range []string{"prueba.localhost:9", "localhost:9"} {
		if _, err := marcar(context.Background(), "tcp", dir); err != nil {
			t.Fatal(err)
		}
	}
	if strings.Join(marcadas, " ") != "127.0.0.1:9 localhost:9" {
		t.Errorf("marcadas: %v", marcadas)
	}
}

func TestSesionGuardadaSoloParaSuDueno(t *testing.T) {
	var pedidas atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		pedidas.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{"handle": "bot", "kind": "agent"})
	}))
	defer srv.Close()
	dir := filepath.Join(t.TempDir(), "cfg")
	code, out, errs := correrCon(dir, tokenAgente+"\n", false, "entrar", srv.URL, "--con-token")
	if code != 0 || strings.Contains(out+errs, tokenAgente) || !strings.Contains(out, "@bot") {
		t.Fatalf("entrar: %d %s %s", code, out, errs)
	}
	file := (almacen{dir}).de(srv.URL).archivo()
	if runtime.GOOS == "windows" {
		return
	}
	for ruta, modo := range map[string]os.FileMode{dir: 0o700, file: 0o600} {
		if info, err := os.Stat(ruta); err != nil || info.Mode().Perm() != modo {
			t.Errorf("%s: %v %v (se esperaba %v)", ruta, info, err, modo)
		}
	}
	rechaza := func(que string) {
		t.Helper()
		antes := pedidas.Load()
		if code, _, errs := correr(dir, "quien"); code != salidaSesion || pedidas.Load() != antes {
			t.Errorf("%s: %d %s", que, code, errs)
		}
	}
	if err := os.Chmod(file, 0o644); err != nil {
		t.Fatal(err)
	}
	rechaza("archivo abierto")
	_ = os.Chmod(file, 0o600)
	_ = os.Chmod(dir, 0o755)
	rechaza("carpeta abierta")
	_ = os.Chmod(dir, 0o700)
	aparte := filepath.Join(t.TempDir(), "s.json")
	if err := os.Rename(file, aparte); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(aparte, file); err != nil {
		t.Fatal(err)
	}
	rechaza("enlace simbólico")
	_ = os.Remove(file)
	if err := os.WriteFile(file, []byte(`{"servidor":"http://malo.example","clase":"token","token":"`+tokenAgente+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	rechaza("servidor cambiado a mano")
	if code, _, _ := correr(dir, "salir"); code != 0 {
		t.Errorf("salir con un archivo roto: %d", code)
	}
	if _, err := os.Lstat(file); !os.IsNotExist(err) {
		t.Errorf("salir no borró: %v", err)
	}
}

func TestElTokenNoVaComoArgumento(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "cfg")
	for _, args := range [][]string{
		{"entrar", "https://a.test", tokenAgente}, {"entrar", "https://a.test", "--token=" + tokenAgente}, {"entrar", "https://a.test", "--con-token=" + tokenAgente},
		{"entrar", tokenAgente}, {"quien", "--" + tokenAgente},
	} {
		if code, out, errs := correr(dir, args...); code != salidaUso || strings.Contains(out+errs, tokenAgente) {
			t.Errorf("%v: %d %s %s", args[:1], code, out, errs)
		}
	}
	if code, _, _ := correrCon(dir, tokenAgente, true, "entrar", "https://a.test", "--con-token"); code != salidaUso {
		t.Errorf("tecleado en la terminal: %d", code)
	}
}

func TestLaVersionDeLaQuePartesLaDicesTu(t *testing.T) {
	var pedidas atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { pedidas.Add(1) }))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	parche := filepath.Join(t.TempDir(), "p.diff")
	if err := os.WriteFile(parche, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"propuesta", "unir", "o/p", "1"}, {"propuesta", "version", "o/p", "1", "--base", "@1", "--parche", parche},
		{"revisar", "o/p", "@1"}, {"revisar", "o/p", "@1", "--reparo"}, {"issues", "../p"}, {"issues", "o/p/q"}} {
		if code, _, errs := correr(dir, args...); code != salidaUso {
			t.Errorf("%v: %d %s", args, code, errs)
		}
	}
	if n := pedidas.Load(); n != 0 {
		t.Errorf("se pidió algo: %d", n)
	}
}

// «editar» no rellena la marca por ti, y etiquetas y responsables van como altas y bajas: nunca la lista entera.
func TestEditarYListas(t *testing.T) {
	var mu sync.Mutex
	var pedidas []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		pedidas = append(pedidas, strings.TrimSpace(r.Method+" "+r.URL.EscapedPath()+" "+string(raw)))
		mu.Unlock()
		if strings.HasSuffix(r.URL.Path, "/issues/9") {
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"code": "text_changed", "message": "cambió"}})
			return
		}
		if strings.HasSuffix(r.URL.Path, "/labels") {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"number": 1, "title": "t", "state": "open"})
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	for _, args := range [][]string{{"issue", "editar", "o/p", "1", "--titulo", "x"}, {"propuesta", "editar", "o/p", "1", "--texto", "x"},
		{"issue", "editar", "o/p", "1", "--visto", "abc"}, {"issue", "etiquetas", "o/p", "1"}, {"propuesta", "etiquetas", "o/p", "1", "--poner", " , "}} {
		if code, _, errs := correr(dir, args...); code != salidaUso {
			t.Errorf("%v: %d %s", args, code, errs)
		}
	}
	if len(pedidas) != 0 {
		t.Fatalf("se pidió algo: %v", pedidas)
	}
	const p = "/api/v1/projects/o/p"
	for _, caso := range []struct {
		args   []string
		quiero []string
	}{
		{[]string{"issue", "editar", "o/p", "1", "--visto", "abc", "--texto", ""}, []string{"PATCH " + p + `/issues/1 {"body":"","text_version":"abc"}`}},
		{[]string{"propuesta", "editar", "o/p", "1", "--visto", "abc", "--titulo", "Nuevo"}, []string{"PATCH " + p + `/proposals/1 {"text_version":"abc","title":"Nuevo"}`}},
		{[]string{"issue", "etiquetas", "o/p", "1", "--poner", "a, b", "--quitar", "c"}, []string{"PATCH " + p + `/issues/1 {"add_labels":["a","b"],"remove_labels":["c"]}`}},
		{[]string{"issue", "responsables", "o/p", "1", "--poner", "ana"}, []string{"PATCH " + p + `/issues/1 {"add_assignees":["ana"]}`}},
		{[]string{"propuesta", "etiquetas", "o/p", "1", "--poner", "mal fallo", "--quitar", "a/b"},
			[]string{"PATCH " + p + `/proposals/1/labels {"add":["mal fallo"],"remove":["a/b"]}`, "GET " + p + "/proposals/1"}},
		{[]string{"propuesta", "borrador", "o/p", "1"}, []string{"POST " + p + "/proposals/1/draft"}},
		{[]string{"propuesta", "desencadenar", "o/p", "1", "--de", "2"}, []string{"POST " + p + `/proposals/1/unstack {"version":2}`}},
		{[]string{"propuesta", "aprobar-pruebas", "o/p", "1", "--version", "2"}, []string{"POST " + p + `/proposals/1/approve-run {"version":2}`}},
		{[]string{"propuesta", "repartir", "o/p", "1"}, []string{"GET " + p + "/proposals/1/split"}},
		{[]string{"propuesta", "repartir", "o/p", "1", "--de", "2", "--grupo", "Docs: docs/, a.md; Motor: b.go", "--encadenadas"},
			[]string{"POST " + p + `/proposals/1/split {"chained":true,"groups":[{"title":"Docs","paths":["docs/","a.md"]},{"title":"Motor","paths":["b.go"]}],"version":2}`}},
		{[]string{"propuesta", "listo", "o/p", "1"}, []string{"POST " + p + "/proposals/1/ready"}},
		{[]string{"propuesta", "seguir", "o/p", "1"}, []string{"PUT " + p + `/proposals/1/subscription {"state":"subscribed"}`}},
		{[]string{"propuesta", "silenciar", "o/p", "1", "--todo"}, []string{"PUT " + p + `/proposals/1/subscription {"state":"muted_all"}`}},
	} {
		pedidas = nil
		if code, _, errs := correr(dir, caso.args...); code != salidaBien {
			t.Errorf("%v: %d %s", caso.args, code, errs)
		}
		if strings.Join(pedidas, "\n") != strings.Join(caso.quiero, "\n") {
			t.Errorf("%v: pidió %q", caso.args, pedidas)
		}
	}
	if code, _, errs := correr(dir, "issue", "editar", "o/p", "9", "--visto", "abc", "--titulo", "x"); code != salidaChoque || !strings.Contains(errs, "--visto") {
		t.Errorf("texto cambiado: %d %s", code, errs)
	}
}

func TestRespuestaDemasiadoGrande(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(bytes.Repeat([]byte(" "), maxRespuesta+1))
	}))
	defer srv.Close()
	if code, _, errs := correr(conSesion(t, srv.URL), "issues", "o/p"); code != salidaServidor || !strings.Contains(errs, "16 MiB") {
		t.Errorf("%d %s", code, errs)
	}
}

// Varios procesos con el token vencido piden uno solo: el de refresco es de un solo uso.
func TestElRefrescoSeGastaUnaVez(t *testing.T) {
	var refrescos atomic.Int32
	nuevo, nuevoR := "jh_oat_"+strings.Repeat("n", 40), "jh_ort_"+strings.Repeat("n", 40)
	viejoR := "jh_ort_" + strings.Repeat("v", 40)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/oauth/token" {
			refrescos.Add(1)
			if r.Header.Get("DPoP") == "" || r.FormValue("refresh_token") != viejoR {
				t.Errorf("refresco sin prueba o con otro token")
			}
			time.Sleep(100 * time.Millisecond)
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": nuevo, "token_type": "Bearer", "expires_in": 3600, "refresh_token": nuevoR})
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+nuevo {
			t.Errorf("se usó el token vencido")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"handle": "ana", "kind": "person"})
	}))
	defer srv.Close()
	dir := filepath.Join(t.TempDir(), "cfg")
	seed := bytes.Repeat([]byte{7}, ed25519.SeedSize)
	if err := (almacen{dir}).de(srv.URL).guardar(sesion{Servidor: srv.URL, Clase: claseDispositivo, Token: "jh_oat_" + strings.Repeat("v", 40), Refresco: viejoR,
		Vence: time.Now().Add(-time.Minute), Clave: seed}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if code, out, errs := correr(dir, "quien"); code != 0 || strings.Contains(out+errs, "jh_o") {
				t.Errorf("%d %s %s", code, out, errs)
			}
		})
	}
	wg.Wait()
	if n := refrescos.Load(); n != 1 {
		t.Errorf("refrescos: %d", n)
	}
	s, err := (almacen{dir}).de(srv.URL).leer()
	if err != nil || s.Token != nuevo || s.Refresco != nuevoR {
		t.Errorf("no se guardó el par nuevo: %v %v", s.Servidor, err)
	}
}

func TestAyudaDelPrograma(t *testing.T) {
	code, out, _ := correr(t.TempDir(), "ayuda", "--todo")
	if code != 0 {
		t.Fatal(code)
	}
	vistas := map[string]bool{}
	for _, o := range ordenes() {
		if o.ayuda == "" || o.hacer == nil || vistas[o.ruta] {
			t.Errorf("orden incompleta o repetida: %q", o.ruta)
		}
		vistas[o.ruta] = true
		if !strings.Contains(out, usoDe(o)) {
			t.Errorf("la ayuda no lista %q", o.ruta)
		}
		if strings.ContainsAny(o.ayuda+o.args+o.opts, "—→⟶➜") {
			t.Errorf("%q: sin rayas largas ni flechas", o.ruta)
		}
	}
	// A secas, un grupo por línea: nombra todas las órdenes sin sus opciones y ocupa una fracción de la lista entera.
	for _, args := range [][]string{nil, {"ayuda"}, {"help"}, {"--help"}} {
		code, corta, errs := correr(t.TempDir(), args...)
		if code != 0 || len(corta)*4 > len(out) {
			t.Fatalf("%v: ayuda corta: %d, %d bytes de %d %s", args, code, len(corta), len(out), errs)
		}
		lineas := strings.Split(corta, "\n")
		for _, o := range ordenes() {
			grupo, resto, mas := strings.Cut(o.ruta, " ")
			prefijo, nombre := "Órdenes de una palabra: ", grupo
			if mas {
				prefijo, nombre = "  "+grupo+": ", resto
			}
			i := slices.IndexFunc(lineas, func(l string) bool { return strings.HasPrefix(l, prefijo) })
			if i < 0 || !slices.Contains(strings.Split(strings.TrimSuffix(strings.TrimPrefix(lineas[i], prefijo), "."), ", "), nombre) {
				t.Errorf("%v: la ayuda corta no nombra %q", args, o.ruta)
			}
		}
	}
	if code, larga, _ := correr(t.TempDir(), "help", "--todo"); code != 0 || larga != out {
		t.Errorf("help --todo no es ayuda --todo: %d", code)
	}
	if _, grupo, _ := correr(t.TempDir(), "ayuda", "--todo", "issue"); !strings.Contains(grupo, "jh issue ver") || strings.Contains(grupo, "jh salir") {
		t.Error("con un grupo, --todo no trae la lista entera")
	}
	var datos struct {
		Commands []ordenJSON `json:"commands"`
	}
	if code, crudo, _ := correr(t.TempDir(), "ayuda", "--todo", "--json"); code != 0 || json.Unmarshal([]byte(crudo), &datos) != nil || len(datos.Commands) != len(ordenes()) {
		t.Errorf("--todo --json: %d, %d órdenes", code, len(datos.Commands))
	}
	if code, out, _ := correr(t.TempDir(), "issue", "ver", "--help"); code != 0 || !strings.Contains(out, "issue ver <org/proyecto>") {
		t.Errorf("ayuda de una orden: %d %s", code, out)
	}
	if code, _, _ := correr(t.TempDir(), "borrar-todo"); code != salidaUso {
		t.Errorf("orden desconocida: %d", code)
	}
	if code, _, errs := correr(filepath.Join(t.TempDir(), "nada"), "issues", "o/p"); code != salidaSesion || !strings.Contains(errs, "entrar") {
		t.Errorf("sin sesión: %d %s", code, errs)
	}
}

// Al entrar, a una persona se le dice cómo subir lo que ya tiene; a un agente, cómo seguir con su trabajo.
func TestEntrarDiceComoSeguir(t *testing.T) {
	for kind, want := range map[string]string{"person": "jh subir .", "agent": "jh retomar"} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{"handle": "ana", "kind": kind})
		}))
		code, out, errs := correrCon(filepath.Join(t.TempDir(), "cfg"), tokenAgente+"\n", false, "entrar", srv.URL, "--con-token")
		srv.Close()
		if code != 0 || !strings.Contains(out+errs, want) {
			t.Errorf("%s: %d %s %s", kind, code, out, errs)
		}
		if kind == "person" && !strings.Contains(out+errs, "jh proyecto primeros-pasos") {
			t.Errorf("a quien llega invitado se le dice cómo traer el proyecto: %s %s", out, errs)
		}
		if kind == "agent" && strings.Contains(out, "jh subir .") {
			t.Errorf("a un agente no se le manda subir: %s", out)
		}
	}
}
