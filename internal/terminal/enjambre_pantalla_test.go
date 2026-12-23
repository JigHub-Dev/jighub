package terminal

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	enjambreRojo = `{"tip":43,"status":"red","agents_working":1,
		"stuck":[{"kind":"alert","label":"Atasco","id":"7","title":"No entra nada"}],
		"needs_person":[{"kind":"question","label":"Pregunta","id":"6f1c","agent":"bot","title":"¿Borro?","url":"https://j/o/p/preguntas"}],
		"folders":[{"agent":"bot","state":"busy","task":"arreglar el cobro","no_signal":true}]}`
	enjambreVerificacion = `{"status":"red","unverified":3,"incident":{"opened_at":"2026-12-23T03:00:00Z","last_green":40}}`
	enjambreCola         = `{"data":[{"number":1,"title":"Uno","agent":"bot"},{"number":2,"title":"Dos"},
		{"number":3,"title":"Tres","waiting":"bloqueado por otro issue abierto"},
		{"number":4,"title":"Cuatro","waiting":"nadie sabe rust","unmatched":true},
		{"number":5,"title":"Cinco","deferred":true,"clashes":[{"agent":"otro","via":"cola","number":1,"folders":["internal/api"]}]}]}`
)

func TestEnjambreDeUnVistazo(t *testing.T) {
	respuestas := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if s, ok := respuestas[r.URL.Path]; ok {
			_, _ = io.WriteString(w, s)
			return
		}
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"error":{"code":"forbidden","message":"Es de los miembros."}}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	const base = "/api/v1/projects/o/p"
	respuestas[base+"/swarm"] = enjambreRojo
	respuestas[base+"/verification"] = enjambreVerificacion
	respuestas[base+"/queue"] = enjambreCola

	code, out, errs := correr(dir, "enjambre", "o/p")
	if code != salidaBien {
		t.Fatalf("%d %s%s", code, out, errs)
	}
	for _, quiero := range []string{"@43, rojo desde ", "(último verde @40)", "Atasco  7", "jh pregunta ver o/p 6f1c  (se contesta en la web)",
		"Trabajando (1)", "@bot  arreglar el cobro  sin latido", "1 tomadas, 1 libres, 1 en espera, 1 sin agente, 1 por choque",
		"#4  nadie sabe rust  Cuatro", "#5  otro tiene #1 en internal/api  Cinco", "jh enjambre parar o/p", "jh cola poner o/p <número>"} {
		if !strings.Contains(out, quiero) {
			t.Errorf("falta %q:\n%s", quiero, out)
		}
	}

	code, out, errs = correr(dir, "enjambre", "o/p", "--json")
	if code != salidaBien || !strings.Contains(out, `"needs_person"`) || !strings.Contains(out, `"verification"`) || !strings.Contains(out, `"queue"`) {
		t.Errorf("--json: %d %s%s", code, out, errs)
	}

	// Quien no es miembro no ve la cola ni las órdenes, y lo demás sale igual.
	delete(respuestas, base+"/queue")
	respuestas[base+"/swarm"] = `{"tip":43,"status":"green","agents_working":2,"folders":[]}`
	respuestas[base+"/verification"] = `{"status":"green","green":{"tx":43,"at":"2026-12-23T03:00:00Z"}}`
	code, out, errs = correr(dir, "enjambre", "o/p")
	if code != salidaBien || !strings.Contains(out, "verde (comprobado @43 ") || !strings.Contains(out, "de los miembros") ||
		strings.Contains(out, "Cola de tareas") || strings.Contains(out, "cola poner") {
		t.Errorf("sin ser miembro: %d %s%s", code, out, errs)
	}

	// Lo que escribieron otros no lleva órdenes a la terminal.
	respuestas[base+"/swarm"] = `{"tip":1,"status":"x\u001b[2J","halted":true,"halt_reason":"a\u001b]52;c;aGk=\u0007",
		"stuck":[{"label":"b\r","title":"c\u009b31m","agent":"d\u202e"}],"folders":[{"agent":"e\u001b","state":"busy","task":"f\nfalso"}]}`
	respuestas[base+"/queue"] = `{"data":[{"number":1,"title":"g\u001b[31m","agent":"h\r"}]}`
	code, out, errs = correr(dir, "enjambre", "o/p")
	if code != salidaBien {
		t.Fatalf("%d %s%s", code, out, errs)
	}
	sinOrdenes(t, "enjambre", out)

	if code, _, _ = correr(dir, "enjambre", "o/p", "--max", "1m"); code != salidaUso {
		t.Errorf("--max sin --seguir: %d", code)
	}
}

func TestEnjambreSeguir(t *testing.T) {
	var esperas []string
	lecturas := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/projects/o/p/events":
			esperas = append(esperas, r.URL.RawQuery)
			_, _ = io.WriteString(w, `{"data":[],"next_cursor":"c1"}`)
		case "/api/v1/projects/o/p/swarm":
			if lecturas++; lecturas == 1 {
				_, _ = io.WriteString(w, `{"tip":1,"status":"green"}`)
				return
			}
			_, _ = io.WriteString(w, `{"tip":2,"status":"green"}`)
		case "/api/v1/projects/o/p/verification":
			_, _ = io.WriteString(w, `{"status":"green"}`)
		default:
			_, _ = io.WriteString(w, `{"data":[]}`)
		}
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	reloj := time.Date(2026, 12, 23, 3, 0, 0, 0, time.UTC)
	var out, errs bytes.Buffer
	code := Ejecutar(context.Background(), Entorno{Args: []string{"enjambre", "o/p", "--seguir", "--max", "25s"}, Entrada: strings.NewReader(""), EntradaEsTerminal: true,
		Salida: &out, Errores: &errs, Maquina: "prueba", Sistema: "prueba",
		Var: func(k string) string {
			if k == variableConfig {
				return dir
			}
			return ""
		},
		Ahora:  func() time.Time { return reloj },
		Dormir: func(_ context.Context, d time.Duration) error { reloj = reloj.Add(d); return nil },
	})
	// La tercera lectura es igual que la segunda: no se vuelve a escribir.
	if code != salidaBien || lecturas != 3 || strings.Count(out.String(), "o/p  @1") != 1 || strings.Count(out.String(), "o/p  @2") != 1 {
		t.Fatalf("%d, %d lecturas\n%s%s", code, lecturas, out.String(), errs.String())
	}
	if want := []string{"start=now", "cursor=c1&wait=25", "cursor=c1&wait=15", "cursor=c1&wait=5"}; !slices.Equal(esperas, want) {
		t.Errorf("peticiones: %q", esperas)
	}
}
