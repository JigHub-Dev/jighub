package jigd

import (
	"encoding/json"
	"testing"
)

// La fila de `presence` tal como la da jig: sin carpeta, sin estado y sin `active_ms`. Tiene que contar como un agente
// trabajando, no como una carpeta libre.
func TestFilaDePresenciaSinActiveMsCuentaComoOcupada(t *testing.T) {
	raw := `{"id":"P-39be76696b8b","agent":"remoto","agent_parent":null,"parent":null,"task":"t","base":7,
		"paths":["a.txt"],"omitted_paths":2,"since_ms":1000,"seen_ms":2000,"expires_ms":902000}`
	var f Folder
	if err := json.Unmarshal([]byte(raw), &f); err != nil {
		t.Fatal(err)
	}
	f.fromPresence()
	if f.State != "busy" || f.Folder != f.ID || f.BaseTx != 7 || f.BusySinceMs != 1000 {
		t.Fatalf("la fila de presencia no quedó ocupada: estado %q carpeta %q base %d desde %d", f.State, f.Folder, f.BaseTx, f.BusySinceMs)
	}
	if f.DraftTotal != 3 {
		t.Fatalf("el borrador son las rutas anunciadas y las omitidas: %d", f.DraftTotal)
	}
	if !f.Reported() || f.ActiveMs != 2000 {
		t.Fatalf("sin active_ms la última señal es el latido: %d", f.ActiveMs)
	}
}
