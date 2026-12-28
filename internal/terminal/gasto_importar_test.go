package terminal

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Se cuenta una vez por respuesta, solo lo de las carpetas pedidas y también lo de los subagentes.
func TestLeerGastoClaude(t *testing.T) {
	dir, mia := t.TempDir(), filepath.Join(t.TempDir(), "proyecto")
	linea := func(cwd, id, out string) string {
		return `{"type":"assistant","timestamp":"2026-12-01T12:00:00.000Z","cwd":"` + cwd + `","requestId":"r-` + id + `","message":{"id":"` + id +
			`","model":"claude-x","usage":{"input_tokens":1,"output_tokens":` + out + `,"cache_creation_input_tokens":3,"cache_read_input_tokens":4}}}` + "\n"
	}
	sub := filepath.Join(dir, "p", "sesion", "subagents")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	escribe := func(ruta, texto string) {
		if err := os.WriteFile(ruta, []byte(texto), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	escribe(filepath.Join(dir, "p", "sesion.jsonl"), linea(mia, "a", "2")+linea(mia, "a", "5")+linea(mia+"-otra", "b", "100")+"{roto\n")
	escribe(filepath.Join(sub, "agente.jsonl"), linea(filepath.Join(mia, "dentro"), "c", "7")+linea(mia, "a", "5"))
	got, sinLeer, err := leerGastoClaude(dir, []string{mia})
	if err != nil || sinLeer != 0 || len(got) != 1 {
		t.Fatalf("%v %d %+v", err, sinLeer, got)
	}
	if e := got[0]; e.Model != "claude-x" || e.InputTokens != 2 || e.OutputTokens != 12 || e.CacheWriteTokens != 6 || e.CacheReadTokens != 8 {
		t.Fatalf("sumas: %+v", e)
	}
}

// Lleva @N lo gastado entre `jig start` y el `jig land` que entró en ese proyecto; no lo llevan lo de fuera de la tarea, un @N
// que no coincide con el del proyecto (es de otro) ni lo de dos tareas a la vez.
func TestImportarGastoPoneElCambioSoloSiSeSabe(t *testing.T) {
	claude, mia := t.TempDir(), filepath.Join(t.TempDir(), "proyecto")
	const hora = "2026-12-01T12:00:00Z"
	json1 := func(v any) string {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return string(b) + "\n"
	}
	pide := func(id string, salida int, orden string) string {
		var contenido []any
		if orden != "" {
			contenido = []any{map[string]any{"type": "tool_use", "id": "u-" + id, "name": "Bash", "input": map[string]any{"command": orden}}}
		}
		return json1(map[string]any{"type": "assistant", "timestamp": hora, "cwd": mia, "requestId": "r-" + id,
			"message": map[string]any{"id": id, "model": "claude-x", "usage": map[string]any{"output_tokens": salida}, "content": contenido}})
	}
	contesta := func(id, texto string) string {
		return json1(map[string]any{"type": "user", "timestamp": hora, "cwd": mia,
			"message": map[string]any{"content": []any{map[string]any{"type": "tool_result", "tool_use_id": "u-" + id, "content": texto}}}})
	}
	entro := func(n string) string { return "Entró @" + n + " (1 archivo: 1 modificado).\n" }
	if err := os.MkdirAll(filepath.Join(claude, "projects", "p"), 0o700); err != nil {
		t.Fatal(err)
	}
	for nombre, texto := range map[string]string{
		"a.jsonl": pide("m1", 1, `export JIG_AGENT=x; jig start "una" --project p`) + contesta("m1", "/w") +
			pide("m2", 10, `cd /w && $HOME/.jig/bin/jig land "por qué"`) + contesta("m2", entro("5")) +
			pide("m3", 100, `jig release`) + contesta("m3", "suelta") + pide("m4", 1000, ""),
		"b.jsonl": pide("m5", 1, `jig start "otra"`) + contesta("m5", "/w") + pide("m6", 20, `jig land "x"`) + contesta("m6", entro("6")),
		"c.jsonl": pide("m7", 1, `jig start "a"`) + contesta("m7", "/w") + pide("m8", 1, `jig start "b"`) + contesta("m8", "/w2") +
			pide("m9", 30, `jig land "x"`) + contesta("m9", "Landed @7  x\n  3 files: 3 modified\n"),
	} {
		if err := os.WriteFile(filepath.Join(claude, "projects", "p", nombre), []byte(texto), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var mandado struct {
		Entries []gastoEntrada `json:"entries"`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, `{"data":[{"tx":7,"kind":"land","created_at":"2026-12-01T12:00:00Z"},`+
				`{"tx":6,"kind":"land","created_at":"2026-11-01T09:00:00Z"},{"tx":5,"kind":"land","created_at":"2026-12-01T12:00:30Z"}],"next_cursor":null}`)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&mandado); err != nil {
			t.Error(err)
		}
		_, _ = io.WriteString(w, `{"accepted":1}`)
	}))
	defer srv.Close()
	cfg := conSesion(t, srv.URL)
	var out, errs bytes.Buffer
	code := Ejecutar(context.Background(), Entorno{Args: []string{"gasto", "importar", "o/p", "--carpeta", mia, "--enviar"},
		Entrada: strings.NewReader(""), Salida: &out, Errores: &errs, Maquina: "prueba", Sistema: "prueba",
		Var: func(k string) string {
			switch k {
			case variableConfig:
				return cfg
			case "CLAUDE_CONFIG_DIR":
				return claude
			}
			return ""
		}})
	if code != 0 {
		t.Fatalf("%d %s %s", code, out.String(), errs.String())
	}
	var total, conCambio int64
	for _, e := range mandado.Entries {
		total += e.OutputTokens
		switch e.Change {
		case 0:
		case 5:
			conCambio += e.OutputTokens
		default:
			t.Errorf("no se sabía que fuera de @%d: %+v", e.Change, e)
		}
	}
	if total != 1164 || conCambio != 10 {
		t.Fatalf("total %d, con @5 %d: %+v", total, conCambio, mandado.Entries)
	}
	if !strings.Contains(out.String(), "Con @N: 10 tokens en 1 cambios (@5). Sin @N: 1154.") || !strings.Contains(errs.String(), "no coinciden") {
		t.Errorf("lo que dice: %q %q", out.String(), errs.String())
	}
}
