package filtro_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"jighub/internal/filtro"
	"jighub/internal/jigd"
)

func TestRechazosConPalabras(t *testing.T) {
	refused := func(code, message, details string) string {
		t.Helper()
		msg, ok := filtro.Refusal(&jigd.Error{Op: "land", Code: code, Message: message, Details: json.RawMessage(details)})
		if !ok {
			t.Fatalf("%s %s no se reconoció", code, details)
		}
		return msg
	}
	got := refused("InvalidArgument", "x", `{"reason":"not_source","files":[
		{"path":"web/node_modules/a.js","why":"está en node_modules/, que se regenera","fix":"añade node_modules/ a .jigignore"},
		{"path":"video.mp4","why":"ocupa 20971520 bytes y el tope es 10485760 ([land] max_file_bytes)","fix":"sácalo del proyecto"},
		{"path":"a","why":"es un binario compilado (ELF)","fix":"bórralo"},{"path":"b","why":"w","fix":"f"}]}`)
	for _, want := range []string{"solo se versiona código fuente", "web/node_modules/a.js está en node_modules/", "video.mp4 ocupa 20 MB y el máximo por archivo es 10 MB", "Arreglo: bórralo.", "Y 1 más."} {
		if !strings.Contains(got, want) {
			t.Errorf("falta %q en %q", want, got)
		}
	}
	if got := refused("InvalidArgument", "x", `{"reason":"land_too_large","new_bytes":314572800,"max_bytes":268435456}`); !strings.Contains(got, "300 MB") || !strings.Contains(got, "256 MB") {
		t.Error(got)
	}
	if got := refused("QuotaExceeded", "x", `{"used_bytes":1,"quota_bytes":1}`); !strings.Contains(got, "Ajustes → Espacio") {
		t.Error(got)
	}
	for _, err := range []error{errors.New("otro"), &jigd.Error{Code: "InvalidArgument", Message: "falta motive"}, &jigd.Error{Code: "Conflict", Details: json.RawMessage(`{"paths":["a"]}`)}} {
		if msg, ok := filtro.Refusal(err); ok {
			t.Errorf("%v no es del filtro: %q", err, msg)
		}
	}
}

func TestAvisosYExcluidos(t *testing.T) {
	w := filtro.Warnings(json.RawMessage(`[{"code":"doubtful_file","path":"dist/a.js","message":"dist/a.js: está en dist/, que suele ser generado","next":"x"},
		{"code":"allowed_path","path":"b.bin","message":"b.bin: es un binario compilado (ELF)","next":"entra por [land] allow"}]`))
	if len(w) != 2 || !strings.Contains(w[0], "añádelo a .jigignore") || !strings.Contains(w[1], "[land] allow") {
		t.Errorf("avisos: %q", w)
	}
	ficha := filtro.Warnings(json.RawMessage(`["doubtful_file: dist/a.js","allowed_path: vendor/x.exe","task_mismatch"]`))
	if len(ficha) != 2 || !strings.HasPrefix(ficha[0], "dist/a.js parece contenido generado. ") || !strings.Contains(ficha[1], "vendor/x.exe no es código fuente. Entró por la excepción") {
		t.Errorf("avisos de la ficha: %q", ficha)
	}
	if filtro.Warnings(nil) != nil || filtro.Warnings(json.RawMessage("null")) != nil {
		t.Error("sin avisos no hay nada")
	}
}

// Los avisos y rechazos de `[scan]` dicen la ruta y la clase, y no repiten lo que diga jig (podría llevar el valor).
func TestAvisosYRechazosDeScan(t *testing.T) {
	w := filtro.Warnings(json.RawMessage(`[{"code":"public_secret","path":"web/.env","type":"env","line":null,"message":"VALOR","next":"VALOR"},
		{"code":"scan_warn","path":null,"field":"motive","type":"email","line":null,"message":"VALOR"},"public_secret: k/a.pem","scan_warn: campo:notas"]`))
	if len(w) != 4 || !strings.Contains(w[3], "«notas»") || !strings.Contains(w[0], "web/.env: .env") || !strings.Contains(w[1], "«motive»: correo") || !strings.Contains(w[2], "k/a.pem: clave") ||
		strings.Contains(strings.Join(w, " "), "VALOR") {
		t.Errorf("avisos: %q", w)
	}
	msg, ok := filtro.Refusal(&jigd.Error{Op: "land", Code: "BlockedPath", Message: "VALOR",
		Details: json.RawMessage(`{"reason":"scan","findings":[{"path":"a.txt","field":null,"type":"key","line":3}]}`)})
	if !ok || !strings.Contains(msg, "a.txt: clave en la línea 3") || strings.Contains(msg, "VALOR") {
		t.Errorf("rechazo: %v %q", ok, msg)
	}
}

// Lo hallado en los textos no trae ruta, y de un nombre o de una palabra privada solo se dice la clase.
func TestScanEnTextos(t *testing.T) {
	err := &jigd.Error{Op: "land", Code: "BlockedPath", Message: "VALOR",
		Details: json.RawMessage(`{"reason":"scan","findings":[{"path":null,"field":"motivo","type":"people","line":2},{"path":null,"field":"notas","type":"private","line":1}]}`)}
	found := filtro.Findings(err)
	msg, ok := filtro.Refusal(err)
	if len(found) != 2 || found[0].Path != "" || !ok || !strings.Contains(msg, "nombre de persona en el texto «motivo», línea 2") ||
		!strings.Contains(msg, "palabra privada en el texto «notas»") || strings.Contains(msg, "scan.allow") || strings.Contains(msg, "VALOR") {
		t.Errorf("rechazo: %v %q", ok, msg)
	}
	w := filtro.Warnings(json.RawMessage(`[{"code":"scan_warn","path":null,"field":"tarea","type":"home","line":4,"message":"VALOR"},
		{"code":"scan_warn","path":"a.txt","field":null,"type":"private","line":7,"message":"VALOR"}]`))
	if len(w) != 2 || !strings.Contains(w[0], "«tarea», línea 4: ruta de una cuenta") || !strings.Contains(w[1], "a.txt:7: palabra privada") ||
		strings.Contains(strings.Join(w, " "), "VALOR") {
		t.Errorf("avisos: %q", w)
	}
}
