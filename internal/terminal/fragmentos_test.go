package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFragmentosDesdeLaTerminal(t *testing.T) {
	const key = "abcdefghijklmnopqrstuv"
	var pedido []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		pedido = append(pedido, r.Method+" "+r.URL.RequestURI()+" "+string(b))
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		_, _ = io.WriteString(w, `{"key":"`+key+`","url":"https://x/fragmentos/`+key+`","visibility":"secreto","revision":3,"owner":"ana","files":[{"name":"a.md","content":"uno"},{"name":"b.txt","content":"dos"}]}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	ultimo := func(quiero ...string) {
		t.Helper()
		for _, q := range quiero {
			if !strings.Contains(pedido[len(pedido)-1], q) {
				t.Errorf("falta %q en %s", q, pedido[len(pedido)-1])
			}
		}
	}

	if code, _, errs := correrCon(dir, "de la entrada", false, "fragmento", "crear", "--poner", "c.log=-", "--descripcion", "informe"); code != 0 {
		t.Fatalf("crear: %d %s", code, errs)
	}
	ultimo("POST /api/v1/fragments ", `"name":"c.log"`, `"content":"de la entrada"`, `"description":"informe"`)

	// Editar parte de la lista de ahora: se quita uno, se añade otro y se dice de qué versión salió.
	nuevo := filepath.Join(t.TempDir(), "c.txt")
	if err := os.WriteFile(nuevo, []byte("tres"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, errs := correr(dir, "fragmento", "editar", "https://x/fragmentos/"+key, "--poner", nuevo, "--quitar", "b.txt"); code != 0 {
		t.Fatalf("editar: %d %s", code, errs)
	}
	ultimo("PATCH /api/v1/fragments/"+key, `"base_revision":3`, `"name":"a.md"`, `"name":"c.txt"`)
	if strings.Contains(pedido[len(pedido)-1], "b.txt") {
		t.Errorf("no quitó b.txt: %s", pedido[len(pedido)-1])
	}

	// Borrar desde la terminal es siempre a la papelera.
	if code, _, errs := correr(dir, "fragmento", "borrar", key); code != 0 {
		t.Fatalf("borrar: %d %s", code, errs)
	}
	ultimo("DELETE /api/v1/fragments/" + key + "?trash=true")
	if code, _, errs := correr(dir, "fragmento", "restaurar", key); code != 0 {
		t.Fatalf("restaurar: %d %s", code, errs)
	}
	ultimo("POST /api/v1/fragments/" + key + "/restore")
	if code, _, errs := correr(dir, "fragmentos", "--papelera"); code != 0 {
		t.Fatalf("papelera: %d %s", code, errs)
	}
	ultimo("GET /api/v1/fragments?trashed=true")
	if code, _, errs := correr(dir, "fragmentos", "--buscar", "error 500"); code != 0 {
		t.Fatalf("buscar: %d %s", code, errs)
	}
	ultimo("GET /api/v1/fragments?q=error+500")

	// Con varios archivos, --a pide cuál y no pisa lo que ya existe.
	destino := filepath.Join(t.TempDir(), "a.md")
	if code, _, _ := correr(dir, "fragmento", "ver", key, "--a", destino); code != salidaUso {
		t.Errorf("sin --archivo: %d", code)
	}
	if code, _, errs := correr(dir, "fragmento", "ver", key, "--archivo", "a.md", "--a", destino); code != 0 {
		t.Fatalf("guardar: %d %s", code, errs)
	}
	if got, err := os.ReadFile(destino); err != nil || string(got) != "uno" {
		t.Fatalf("guardado: %q %v", got, err)
	}
	if code, _, _ := correr(dir, "fragmento", "ver", key, "--archivo", "a.md", "--a", destino); code == 0 {
		t.Error("pisó el archivo")
	}
	antes := len(pedido)
	if code, _, _ := correr(dir, "fragmento", "ver", "../../otra"); code != salidaUso || len(pedido) != antes {
		t.Errorf("una dirección que no lo es no sale: %d", code)
	}
}

// Un agente sin permiso, o sobre lo de otro dueño, recibe el no del servidor tal cual.
func TestFragmentosSinPermiso(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"error":{"code":"forbidden","message":"no puedes cambiar este fragmento"}}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	for _, args := range [][]string{{"fragmento", "borrar", "abcdefghijklmnopqrstuv"}, {"fragmento", "restaurar", "abcdefghijklmnopqrstuv"}} {
		if code, _, errs := correr(dir, args...); code != salidaPermiso || !strings.Contains(errs, "no puedes") {
			t.Errorf("%v: %d %s", args, code, errs)
		}
	}
}
