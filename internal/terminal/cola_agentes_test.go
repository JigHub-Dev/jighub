package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// «cola …» va a las rutas de la API con lo que se declaró; el encargo sale sin órdenes para la terminal y lo que niega el
// servidor (sin acceso) sale como fallo.
func TestColaDeAgentes(t *testing.T) {
	var vistas []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cuerpo, _ := io.ReadAll(r.Body)
		vistas = append(vistas, r.Method+" "+r.URL.RequestURI()+" "+string(cuerpo))
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(r.URL.Path, "/o/ajeno/"):
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"code":"not_found","message":"No existe."}}`))
		case strings.HasSuffix(r.URL.Path, "/queue/next"):
			_, _ = w.Write([]byte(`{"taken":true,"number":4,"agent":"bot","expires_at":"2026-12-22T10:00:00Z","brief":"Encargo\u001b[2J","holding":1,"limit":2}`))
		case strings.HasSuffix(r.URL.Path, "/queue/attempts"):
			_, _ = w.Write([]byte(`{"data":[{"attempt":1,"agent":"bot","by":"ana","outcome":"soltado","tried":"reiniciar\u001b[2J","why":"sigue igual","ended_at":"2026-12-22T09:00:00Z"}],"next_cursor":null,"reverted":[{"tx":3,"revert_tx":4,"agent":"bot","why":"rompe\u001b[2J la salida","tests":["TestSalida"]}],"reverted_total":1}`))
		case strings.HasSuffix(r.URL.Path, "/queue/limits"):
			_, _ = w.Write([]byte(`{"lease_hours":8,"per_agent":2,"per_owner":10,"per_project":30,"max_queued":500,"max_tries":3}`))
		case r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"data":[{"number":4,"title":"Uno","priority":"alta","needs":["go"]}],"next_cursor":null}`))
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	code, out, errs := correr(dir, "cola", "tomar", "o/p", "--sabe", "go, css", "--max", "2")
	if code != salidaBien || !strings.Contains(out, "Tomaste #4 como bot (llevas 1 de 2)") || !strings.Contains(out, "Encargo") {
		t.Fatalf("tomar: %d %q %s", code, out, errs)
	}
	sinOrdenes(t, "cola tomar", out)
	// Sin carpeta de jig el encargo no basta: salen las órdenes, con el proyecto y el número ya puestos, antes del texto de otros.
	if i := strings.Index(out, `escribir o/p --base @N --motivo "qué hiciste, fixes #4"`); i < 0 || i > strings.Index(out, "Encargo") ||
		!strings.Contains(out, "cola soltar o/p 4") {
		t.Fatalf("tomar sin los pasos para quien no tiene jig: %q", out)
	}
	// Qué hacer con un encargo que no se puede cumplir también va antes del texto de otros.
	if i := strings.Index(out, "preguntar o/p --issue 4 --parado"); i < 0 || i > strings.Index(out, "Encargo") {
		t.Fatalf("tomar no dice cómo devolver una tarea mal descrita: %q", out)
	}
	if code, out, errs = correr(dir, "cola", "ver", "o/p"); code != salidaBien || !strings.Contains(out, "Pide: go") {
		t.Fatalf("ver: %d %q %s", code, out, errs)
	}
	if code, _, errs = correr(dir, "cola", "soltar", "o/p", "4", "--motivo", "no sale", "--intentado", "reiniciar"); code != salidaBien {
		t.Fatalf("soltar: %d %s", code, errs)
	}
	code, out, errs = correr(dir, "cola", "intentos", "o/p", "4")
	if code != salidaBien || !strings.Contains(out, "Intento 1, de bot (escrito por ana)") || !strings.Contains(out, "Por qué no salió: sigue igual") {
		t.Fatalf("intentos: %d %q %s", code, out, errs)
	}
	if !strings.Contains(out, "@3 de bot, revertido en @4") || !strings.Contains(out, "Pruebas que fallaron: TestSalida") {
		t.Fatalf("intentos sin la reversión: %q", out)
	}
	sinOrdenes(t, "cola intentos", out)
	if code, _, errs = correr(dir, "cola", "poner", "o/p", "4", "--necesita", "go"); code != salidaBien {
		t.Fatalf("poner: %d %s", code, errs)
	}
	// Sin --prioridad no se manda: la que tenía el issue se queda.
	if puesto := vistas[len(vistas)-1]; !strings.Contains(puesto, "needs") || strings.Contains(puesto, "priority") {
		t.Fatalf("poner: %q", puesto)
	}
	if code, _, errs = correr(dir, "cola", "sacar", "o/p", "#4"); code != salidaBien {
		t.Fatalf("sacar: %d %s", code, errs)
	}
	if code, out, errs = correr(dir, "cola", "limites", "o/p"); code != salidaBien || !strings.Contains(out, "Plazo: 8 horas") {
		t.Fatalf("limites: %d %q %s", code, out, errs)
	}
	if code, _, errs = correr(dir, "cola", "mover", "o/p", "4", "primero"); code != salidaBien {
		t.Fatalf("mover: %d %s", code, errs)
	}
	if code, _, _ = correr(dir, "cola", "mover", "o/p", "4", "lejos"); code != salidaUso {
		t.Fatalf("mover sin decir adónde: %d", code)
	}
	if code, out, errs = correr(dir, "cola", "todas", "--agente", "bot"); code != salidaBien || !strings.Contains(out, "#4") {
		t.Fatalf("todas: %d %q %s", code, out, errs)
	}
	if code, out, errs = correr(dir, "cola", "siguiente", "--agente", "bot"); code != salidaBien || !strings.Contains(out, "Tomaste #4") {
		t.Fatalf("siguiente: %d %q %s", code, out, errs)
	}
	if code, _, _ = correr(dir, "cola", "tomar", "o/ajeno"); code == salidaBien {
		t.Fatal("sin acceso no puede salir bien")
	}
	want := []string{
		`POST /api/v1/projects/o/p/queue/next {"agent":"","can":["go","css"],"max":2}`,
		`GET /api/v1/projects/o/p/queue `,
		`POST /api/v1/projects/o/p/issues/4/queue/release {"agent":"","reason":"no sale","tried":"reiniciar"}`,
		`GET /api/v1/projects/o/p/issues/4/queue/attempts `,
		`PUT /api/v1/projects/o/p/issues/4/queue {"needs":["go"]}`,
		`DELETE /api/v1/projects/o/p/issues/4/queue `,
		`GET /api/v1/projects/o/p/queue/limits `,
		`POST /api/v1/projects/o/p/issues/4/queue/move {"to":"primero"}`,
		`GET /api/v1/user/queue?agent=bot `,
		`POST /api/v1/user/queue/next {"agent":"bot"}`,
		`POST /api/v1/projects/o/ajeno/queue/next {"agent":""}`,
	}
	if got := strings.Join(vistas, "\n"); got != strings.Join(want, "\n") {
		t.Errorf("pidió:\n%s", got)
	}
}
