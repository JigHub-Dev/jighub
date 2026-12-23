package estadisticas

import (
	"strings"
	"testing"
)

// La mediana es por cambio entrado, un @N repartido entre modelos cuenta una vez en el total, y lo sin @N o con un @N que no
// entró va aparte.
func TestRendir(t *testing.T) {
	r := Rendir([]GastoDeCambio{
		{Cuenta: "bot", Agente: true, Modelo: "a", Cambio: 1, Tokens: 100, Entro: true},
		{Cuenta: "ana", Modelo: "b", Cambio: 1, Tokens: 50, Entro: true},
		{Cuenta: "bot", Agente: true, Modelo: "a", Cambio: 2, Tokens: 30, Entro: true, Revertido: true},
		{Cuenta: "bot", Agente: true, Modelo: "a", Cambio: 9, Tokens: 7},
		{Cuenta: "bot", Agente: true, Modelo: "a", Tokens: 13},
		{Cuenta: "ana", Modelo: "c", Cambio: 3, Entro: true}, // sin tokens: no cuenta
	})
	want := FilaRinde{Cambios: 2, Revertidos: 1, Tokens: 180, Mediana: 90, TokensRevertidos: 30, Otros: 7, SinCambio: 13}
	if r.Total != want || r.Total.Declarado() != 200 || r.Total.ParteSinCambio() != 6.5 {
		t.Fatalf("total: %+v", r.Total)
	}
	if len(r.Modelos) != 2 || r.Modelos[0].Nombre != "a" || r.Modelos[0].Mediana != 65 || r.Modelos[1].Cambios != 1 {
		t.Fatalf("modelos: %+v", r.Modelos)
	}
	if len(r.Envios) != 2 || r.Envios[0].Nombre != "ana" || r.Envios[0].Agente || !r.Envios[1].Agente || r.Envios[1].Tokens != 130 {
		t.Fatalf("envíos: %+v", r.Envios)
	}
	var b strings.Builder
	if err := EscribirRindeCSV(&b, r); err != nil {
		t.Fatal(err)
	}
	for _, linea := range []string{"total,,2,1,180,90,30,7,13\n", "modelo,a,2,1,130,65,30,7,13\n", "persona,ana,1,0,50,50,0,0,0\n", "agente,bot,2,1,130,65,30,7,13\n"} {
		if !strings.Contains(b.String(), linea) {
			t.Fatalf("falta %q en:\n%s", linea, b.String())
		}
	}
}
