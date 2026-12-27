package terminal

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// Las propuestas abiertas y los marcadores del zip se piden con los @N de aquí; lo que no se puede traer entero, y lo que no
// viaja, se dice por su nombre.
func TestMudanzaPropuestasYMarcadores(t *testing.T) {
	var mu sync.Mutex
	var vistas []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cuerpo, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		vistas = append(vistas, r.Method+" "+r.URL.Path+" "+string(cuerpo))
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/proposals/import") {
			_, _ = w.Write([]byte(`{"number":12}`))
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	abierta := func(n, resto string) string {
		return `{"numero":` + n + `,"titulo":"T","estado":"open","tronco":"principal","autor":"ana",` + resto + `}`
	}
	datos := mudanzaZipPrueba(t, map[string]string{
		"indice.json":                 `{"proyecto":"acme/uno"}`,
		"propuestas/3/propuesta.json": abierta("3", `"base":4,"etiquetas":["mejora"],"archivos":[{"ruta":"a.txt","cambio":"add"}]`),
		"propuestas/3/cambios.diff":   "diff --git a/a.txt b/a.txt\nnew file mode 100644\n--- /dev/null\n+++ b/a.txt\n@@ -0,0 +1 @@\n+a\n",
		"propuestas/3/comentarios.jsonl": `{"papel":"description","autor":"ana","texto":"Cuerpo"}` + "\n" +
			`{"papel":"comment","autor":"beto","texto":"Ojo","archivo":"a.txt","linea":1,"creado":"2025-01-02T10:00:00Z"}` + "\n" +
			`{"papel":"comment","autor":"beto","texto":"borrado","borrado":true}` + "\n",
		"propuestas/3/revisiones.jsonl": `{"que":"proposal_verdict","autor":"beto","fecha":"2025-01-03T10:00:00Z","datos":{"verdict":"approve","version":1}}` + "\n",
		"propuestas/4/propuesta.json":   abierta("4", `"base":4,"archivos":[{"ruta":"b.png","binario":true}]`),
		"propuestas/4/cambios.diff":     "diff --git a/b.png b/b.png\n",
		"propuestas/5/propuesta.json":   abierta("5", `"base":2,"archivos":[{"ruta":"a.txt"}]`),
		"propuestas/5/cambios.diff":     "diff --git a/a.txt b/a.txt\n",
		"propuestas/6/propuesta.json":   `{"numero":6,"titulo":"U","estado":"merged","base":4,"unida_en":4,"unida_por":"ana","unida":"2025-01-04T10:00:00Z","archivos":[{"ruta":"a.txt"}]}`,
		"propuestas/6/cambios.diff":     "diff --git a/a.txt b/a.txt\n",
		"marcadores.jsonl": `{"nombre":"estable","tipo":"moving","cambio":4,"motivo":"la buena"}` + "\n" +
			`{"nombre":"v1","tipo":"fixed","cambio":4,"motivo":"Versión v1"}` + "\n",
		"versiones/v1.json": `{"etiqueta":"v1","cambio":4}`,
		"cambios/4/comentarios.jsonl": `{"autor":"ana","texto":"Mirado","archivo":"a.txt","linea":3,"creado":"2025-01-02T10:00:00Z"}` + "\n" +
			`{"autor":"ana","texto":"borrado","borrado":true}` + "\n",
		"cambios/revisiones.jsonl": `{"cambio":4,"veredicto":"concern","autor":"beto","texto":"Ojo","creada":"2025-01-03T10:00:00Z"}` + "\n",
		"despliegues.json":         `{"entornos":[]}`,
		"portada.png":              "x",
	})
	z, err := zip.NewReader(bytes.NewReader(datos), int64(len(datos)))
	if err != nil {
		t.Fatal(err)
	}
	var salida bytes.Buffer
	m := &mudanza{p: &peticion{ctx: context.Background(), out: &salida, err: &salida, ocultos: &secretos{}, marcas: map[string]bool{}, valores: map[string]string{},
		e:    &Entorno{Salida: &salida, Errores: &salida, Var: func(string) string { return "" }, Ahora: time.Now, Dormir: func(context.Context, time.Duration) error { return nil }},
		fija: &sesion{Servidor: srv.URL, Clase: claseToken, Token: tokenAgente}},
		destino: "nueva", numerosVistos: map[string]mudanzaNumeros{"uno": {de: map[uint64]uint64{4: 9}}}}
	m.marcadores("uno", "/api/v1/projects/nueva/uno", z)
	m.propuestas("uno", "/api/v1/projects/nueva/uno", z)
	m.noViaja("uno", z)

	m.cambios("uno", "/api/v1/projects/nueva/uno", z)
	if !slices.ContainsFunc(vistas, func(v string) bool {
		return strings.HasPrefix(v, "POST /api/v1/projects/nueva/uno/changes/9/import-comments ") && strings.Contains(v, "Mirado") && strings.Contains(v, "con reparos") &&
			strings.Contains(v, "a.txt:3") && !strings.Contains(v, "borrado")
	}) {
		t.Errorf("lo hablado del cambio: %q", vistas)
	}

	var importadas []string
	for _, v := range vistas {
		if c, ok := strings.CutPrefix(v, "POST /api/v1/projects/nueva/uno/proposals/import "); ok {
			importadas = append(importadas, c)
		}
	}
	if len(importadas) != 2 || !strings.Contains(importadas[1], `"state":"merged"`) || !strings.Contains(importadas[1], `"merged_tx":9`) {
		t.Fatalf("importadas: %q (%s)", vistas, salida.String())
	}
	var enviado struct {
		Origin   string `json:"origin"`
		Number   int    `json:"number"`
		Body     string `json:"body"`
		BaseTx   uint64 `json:"base_tx"`
		Comments []struct {
			Author string `json:"author"`
			Body   string `json:"body"`
		} `json:"comments"`
	}
	if err := json.Unmarshal([]byte(importadas[0]), &enviado); err != nil {
		t.Fatal(err)
	}
	if enviado.Origin != "acme/uno" || enviado.Number != 3 || enviado.Body != "Cuerpo" || enviado.BaseTx != 9 || len(enviado.Comments) != 2 {
		t.Errorf("enviado: %+v", enviado)
	} else if enviado.Comments[0].Body != "`a.txt:1`\n\nOjo" || !strings.Contains(enviado.Comments[1].Body, "no cuenta") {
		t.Errorf("comentarios: %+v", enviado.Comments)
	}
	if !slices.Contains(vistas, "PUT /api/v1/projects/nueva/uno/proposals/12/labels/mejora ") {
		t.Errorf("la etiqueta: %q", vistas)
	}
	marcadores := slices.DeleteFunc(slices.Clone(vistas), func(v string) bool { return !strings.Contains(v, "/markers ") })
	if len(marcadores) != 1 || !strings.Contains(marcadores[0], `"name":"estable"`) || !strings.Contains(marcadores[0], `"tx":9`) {
		t.Errorf("marcadores: %q", marcadores)
	}
	dicho := salida.String() + strings.Join(m.informe.AMano, "\n")
	for _, quiero := range []string{"#4", "binarios", "#5", "no está igual", "la imagen del proyecto"} {
		if !strings.Contains(dicho, quiero) {
			t.Errorf("falta %q en %q", quiero, dicho)
		}
	}
	if strings.Contains(dicho, "despliegues") {
		t.Errorf("sin despliegues no se nombran: %q", dicho)
	}
}

// Aquí la historia queda encima del «proyecto creado» propio, con otros identificadores: los @N se emparejan por lo que dice
// cada confirmación.
func TestMudanzaEmparejarPorContenido(t *testing.T) {
	c := func(sha, arbol, fecha, mensaje string) confirmacion {
		return confirmacion{sha: sha, arbol: arbol, fecha: fecha, mensaje: mensaje}
	}
	got := mudanzaEmparejar(
		[]confirmacion{c("a", "v", "1", "proyecto creado"), c("b", "x", "2", "arranca"), c("c", "y", "3", "sigue")},
		[]confirmacion{c("z", "v", "9", "proyecto creado"), c("d", "v", "1", "proyecto creado"), c("e", "x", "2", "arranca"), c("f", "otro", "3", "sigue")})
	if len(got) != 2 || got[1] != 2 || got[2] != 3 {
		t.Errorf("emparejados: %v", got)
	}
}
