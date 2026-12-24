package terminal

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestEscribirMandaUnSoloCambio(t *testing.T) {
	var cuerpo []byte
	var ruta, clave string
	llamadas := 0
	estado, respuesta := http.StatusCreated, `{"base_tx":3,"files":3,"tx":4,"url":"https://j/c/4","warnings":["ojo\u001b[2J"]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		llamadas++
		ruta, clave = r.Method+" "+r.URL.Path, r.Header.Get("Idempotency-Key")
		cuerpo, _ = io.ReadAll(r.Body)
		w.WriteHeader(estado)
		_, _ = io.WriteString(w, respuesta)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	t.Chdir(t.TempDir())
	for nombre, contenido := range map[string]string{"a.md": "hola\n", "vacio": "", "otro.bin": "\x00\x01", "robado": "x " + tokenAgente} {
		if err := os.WriteFile(nombre, []byte(contenido), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	code, out, errs := correr(dir, "escribir", "o/p", "--base", "@3", "--motivo", "cambia", "--id", "envio-1",
		"--poner", "a.md,vacio,d/b.bin=otro.bin", "--borrar", "viejo.md")
	if code != 0 || !strings.Contains(out, "Entró @4") {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	sinOrdenes(t, "escribir", out)
	if !strings.Contains(errs, "sube d/b.bin") || !strings.Contains(errs, "borra viejo.md") {
		t.Errorf("no dijo qué sale: %q", errs)
	}
	if ruta != "POST /api/v1/projects/o/p/commits" || clave != "envio-1" {
		t.Errorf("petición: %s %s", ruta, clave)
	}
	var in struct {
		BaseTx uint64           `json:"base_tx"`
		Motive string           `json:"motive"`
		Files  []map[string]any `json:"files"`
	}
	if err := json.Unmarshal(cuerpo, &in); err != nil {
		t.Fatal(err)
	}
	if in.BaseTx != 3 || in.Motive != "cambia" || len(in.Files) != 4 {
		t.Fatalf("cuerpo: %s", cuerpo)
	}
	if in.Files[0]["content"] != "hola\n" || in.Files[2]["content_base64"] != "AAE=" || in.Files[2]["path"] != "d/b.bin" || in.Files[3]["delete"] != true {
		t.Errorf("archivos: %s", cuerpo)
	}
	if v, hay := in.Files[1]["content"]; !hay || v != "" {
		t.Errorf("un archivo vacío lleva content vacío: %s", cuerpo)
	}

	// Un nombre con «=» o con «,» no se parte.
	for _, nombre := range []string{"año=2024.csv", "a,b.txt"} {
		if err := os.WriteFile(nombre, []byte("x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		code, _, errs = correr(dir, "escribir", "o/p", "--base", "3", "--motivo", "m", "--poner", nombre)
		if code != 0 || !strings.Contains(string(cuerpo), `"path":"`+nombre+`"`) {
			t.Errorf("%s: %d %q %s", nombre, code, errs, cuerpo)
		}
	}

	// Borrar un nombre con «,» que ya no está en la máquina: lo dice el proyecto.
	if code, _, errs = correr(dir, "escribir", "o/p", "--base", "3", "--motivo", "m", "--borrar", "ya,no.txt"); code != 0 || !strings.Contains(string(cuerpo), `"path":"ya,no.txt"`) {
		t.Errorf("borrar con coma: %d %q %s", code, errs, cuerpo)
	}

	antes := llamadas
	for _, args := range [][]string{
		{"--poner", "robado"},          // lleva el token de la sesión
		{"--poner", "../a.md"},         // fuera del proyecto
		{"--poner", "/etc/hosts"},      // absoluta
		{"--poner", "x=no-existe"},     // sin archivo
		{"--borrar", "a/../b"},         // con «..»
		{"--id", "á", "--borrar", "a"}, // cabecera rara
		{},                             // nada que escribir
	} {
		code, out, errs := correr(dir, append([]string{"escribir", "o/p", "--base", "3", "--motivo", "m"}, args...)...)
		if code != salidaUso || strings.Contains(out+errs, tokenAgente) {
			t.Errorf("%v: %d %q %q", args, code, out, errs)
		}
	}
	if code, _, _ = correr(dir, "escribir", "o/p", "--motivo", "m", "--borrar", "a"); code != salidaUso {
		t.Errorf("sin --base: %d", code)
	}
	if llamadas != antes {
		t.Fatalf("algo llegó al servidor: %d", llamadas-antes)
	}

	// Por qué entró sin comprobar se dice en palabras, no con el nombre interno.
	estado, respuesta = http.StatusCreated, `{"base_tx":3,"files":1,"tx":5,"check_skipped":"no_check_declared","url":"https://j/c/5"}`
	if code, out, errs = correr(dir, "escribir", "o/p", "--base", "3", "--motivo", "m", "--borrar", "a"); code != 0 || !strings.Contains(out, "no declara ningún check") || strings.Contains(out, "no_check_declared") {
		t.Errorf("sin comprobación: %d %q %q", code, out, errs)
	}

	estado, respuesta = http.StatusCreated, `{"base_tx":3,"files":1,"proposal":8,"url":"https://j/propuestas/8"}`
	if code, out, errs = correr(dir, "escribir", "o/p", "--base", "3", "--motivo", "m", "--borrar", "a"); code != 0 || !strings.Contains(out, "propuesta #8") || !strings.Contains(out, "propuesta version o/p 8 --de 1") {
		t.Errorf("propuesta: %d %q %q", code, out, errs)
	}
	estado, respuesta = http.StatusConflict, `{"error":{"code":"conflict","message":"Cambió.","details":{"base_tx":3,"tip":9,"conflicts":[{"path":"a\u001b]52;c;x","why":"cambiado"}]}}}`
	code, _, errs = correr(dir, "escribir", "o/p", "--base", "3", "--motivo", "m", "--borrar", "a")
	if code != salidaChoque || !strings.Contains(errs, "cambiado") || !strings.Contains(errs, "@9") {
		t.Errorf("choque: %d %q", code, errs)
	}
	sinOrdenes(t, "choque", errs)

	// Una ruta imposible trae la punta, pero releer no la arregla: no se manda.
	estado, respuesta = http.StatusUnprocessableEntity, `{"error":{"code":"invalid_paths","message":"Rutas.","details":{"tip":9,"problems":[{"path":"a","why":"no hay nada que borrar"}]}}}`
	if code, _, errs = correr(dir, "escribir", "o/p", "--base", "9", "--motivo", "m", "--borrar", "a"); code == 0 || !strings.Contains(errs, "no hay nada que borrar") || strings.Contains(errs, "lee otra vez") {
		t.Errorf("ruta imposible: %d %q", code, errs)
	}
}

func TestEscribirAplicaUnParche(t *testing.T) {
	var cuerpo []byte
	respuesta := `{"dry_run":true,"base_tx":7,"via":"land","preview":[{"path":"a.go","op":"modify","added":1,"removed":1}],"zones":["infra"]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cuerpo, _ = io.ReadAll(r.Body)
		_, _ = io.WriteString(w, respuesta)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	t.Chdir(t.TempDir())
	for nombre, contenido := range map[string]string{"c.patch": "--- a/a.go\n+++ b/a.go\n@@ -1 +1 @@\n-uno\n+dos\n", "robado.patch": "+" + tokenAgente} {
		if err := os.WriteFile(nombre, []byte(contenido), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	code, out, errs := correr(dir, "escribir", "o/p", "--parche", "c.patch", "--ver")
	if code != 0 || !strings.Contains(out, "No se escribió nada") || !strings.Contains(out, "a.go (+1 -1)") || !strings.Contains(out, "--base 7") {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	var in map[string]any
	if err := json.Unmarshal(cuerpo, &in); err != nil || in["dry_run"] != true || in["files"] != nil || in["patch"] == "" {
		t.Errorf("cuerpo: %s", cuerpo)
	}
	cuerpo = nil
	if code, _, _ := correr(dir, "escribir", "o/p", "--parche", "robado.patch", "--motivo", "x"); code != salidaUso || cuerpo != nil {
		t.Errorf("mandó el token: %d", code)
	}
	if code, _, _ := correr(dir, "escribir", "o/p", "--parche", "c.patch", "--motivo", "x", "--borrar", "a"); code != salidaUso {
		t.Errorf("parche y borrar: %d", code)
	}
}
