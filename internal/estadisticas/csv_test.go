package estadisticas

import (
	"encoding/csv"
	"strings"
	"testing"
	"time"
)

// Sin ser miembro no hay personas ni choques en el archivo, aunque la estructura los trajera.
func TestCSVNoDaMasQueLaPagina(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	c := Cifras{Desde: Desde(now, 7), PorDia: []DiaFila{{Dia: Dia00(now), Lands: 1}}}
	c.Total = Fila{Entraron: 1, Choques: 9}
	c.Agentes.Filas = []Fila{{Nombre: "=cmd", Entraron: 1, Choques: 9}}
	c.Personas.Filas = []Fila{{Nombre: "carla", Entraron: 1}}
	var b strings.Builder
	if err := EscribirCSV(&b, c, now); err != nil {
		t.Fatal(err)
	}
	filas, err := csv.NewReader(strings.NewReader(b.String())).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range filas[1:] {
		if f[0] == "persona" || f[7] != "" {
			t.Errorf("no miembro: %v", f)
		}
	}
	if !strings.Contains(b.String(), "agente,'=cmd,1,") {
		t.Errorf("falta la fila del agente neutralizada:\n%s", b.String())
	}
}
