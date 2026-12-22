package estadisticas

import (
	"testing"
	"time"
)

var ahora = time.Date(2026, 12, 21, 15, 0, 0, 0, time.UTC)

func hace(d time.Duration) time.Time { return ahora.Add(-d) }

func TestRango(t *testing.T) {
	for in, want := range map[int]int{7: 7, 30: 30, 90: 90, 0: 30, 15: 30, -3: 30} {
		if got := Rango(in); got != want {
			t.Errorf("Rango(%d) = %d, quería %d", in, got, want)
		}
	}
}

func TestDesdeCuentaHoyYLosAnteriores(t *testing.T) {
	if got, want := Desde(ahora, 7), time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Errorf("Desde = %v, quería %v", got, want)
	}
	if got := len(LandsPorDia(Desde(ahora, 7), ahora, nil)); got != 7 {
		t.Errorf("7 días dan %d barras", got)
	}
}

func TestTiempoRotoNoDuplicaSolapados(t *testing.T) {
	ivs := []Intervalo{
		{Inicio: hace(10 * time.Hour), Fin: hace(8 * time.Hour), Cerrado: true},
		{Inicio: hace(9 * time.Hour), Fin: hace(7 * time.Hour), Cerrado: true}, // solapa con el anterior: 3 h en total
		{Inicio: hace(1 * time.Hour)},                                          // abierto: 1 h
	}
	if got, want := TiempoRoto(hace(24*time.Hour), ahora, ivs), 4*time.Hour; got != want {
		t.Errorf("roto = %v, quería %v", got, want)
	}
}

func TestTiempoRotoRecortaAlRango(t *testing.T) {
	ivs := []Intervalo{{Inicio: hace(30 * time.Hour), Fin: hace(20 * time.Hour), Cerrado: true}}
	if got, want := TiempoRoto(hace(24*time.Hour), ahora, ivs), 4*time.Hour; got != want {
		t.Errorf("roto = %v, quería %v", got, want)
	}
	if got := TiempoRoto(hace(10*time.Hour), ahora, ivs); got != 0 {
		t.Errorf("fuera del rango debe dar 0, dio %v", got)
	}
}

func TestTiempoEnVerde(t *testing.T) {
	desde := hace(100 * time.Hour)
	ivs := []Intervalo{{Inicio: hace(30 * time.Hour), Fin: hace(5 * time.Hour), Cerrado: true}}
	v := TiempoEnVerde(desde, ahora, hace(200*time.Hour), ivs)
	if !v.Hay || v.Total != 100*time.Hour || v.Roto != 25*time.Hour || v.Pct != 75 || v.Abierto {
		t.Errorf("verde: %+v", v)
	}
}

func TestTiempoEnVerdeEmpiezaEnElPrimerLand(t *testing.T) {
	v := TiempoEnVerde(hace(90*24*time.Hour), ahora, hace(10*time.Hour), []Intervalo{{Inicio: hace(5 * time.Hour)}})
	if v.Total != 10*time.Hour || v.Roto != 5*time.Hour || v.Pct != 50 || !v.Abierto {
		t.Errorf("proyecto joven: %+v", v)
	}
}

func TestTiempoEnVerdeSinTroncoNoInventaCien(t *testing.T) {
	if v := TiempoEnVerde(hace(24*time.Hour), ahora, time.Time{}, nil); v.Hay {
		t.Errorf("sin tronco no hay porcentaje: %+v", v)
	}
	if v := TiempoEnVerde(hace(24*time.Hour), ahora, ahora, nil); v.Hay {
		t.Errorf("un tronco de cero segundos no da porcentaje: %+v", v)
	}
}

func TestTiempoDeRecuperacion(t *testing.T) {
	ivs := []Intervalo{
		{Inicio: hace(50 * time.Hour), Fin: hace(49 * time.Hour), Cerrado: true},  // 1 h
		{Inicio: hace(20 * time.Hour), Fin: hace(17 * time.Hour), Cerrado: true},  // 3 h
		{Inicio: hace(100 * time.Hour), Fin: hace(99 * time.Hour), Cerrado: true}, // cerró antes del rango
		{Inicio: hace(time.Hour)}, // abierto
	}
	r := TiempoDeRecuperacion(hace(72*time.Hour), ivs)
	if r.N != 2 || r.Media != 2*time.Hour || r.Maximo != 3*time.Hour || r.Abiertos != 1 {
		t.Errorf("recuperación: %+v", r)
	}
	if r := TiempoDeRecuperacion(hace(72*time.Hour), nil); r.N != 0 || r.Media != 0 {
		t.Errorf("sin incidentes: %+v", r)
	}
}

func dia(d, h int) time.Time { return time.Date(2026, 12, d, h, 0, 0, 0, time.UTC) }

func TestLandsPorDiaRellenaCeros(t *testing.T) {
	filas := []DiaFila{{Dia: dia(21, 0), Lands: 3}, {Dia: dia(19, 0), Lands: 2}}
	got := LandsPorDia(Desde(ahora, 4), ahora, filas)
	want := []int{0, 2, 0, 3}
	if len(got) != 4 {
		t.Fatalf("días: %d", len(got))
	}
	for i, d := range got {
		if d.Lands != want[i] {
			t.Errorf("día %d: %d lands, quería %d", i, d.Lands, want[i])
		}
	}
}

func TestResumirCorridasYTendencia(t *testing.T) {
	desde := hace(10 * 24 * time.Hour)
	cs := []Corrida{
		{Fin: hace(2 * 24 * time.Hour), OK: true},
		{Fin: hace(9 * 24 * time.Hour), OK: false, Fail: 2, Flaky: 1},
		{Fin: hace(8 * 24 * time.Hour), OK: true, Flaky: 2},
		{Fin: hace(1 * 24 * time.Hour), OK: true},
		{Fin: hace(40 * 24 * time.Hour), OK: false}, // fuera del rango
	}
	r := ResumirCorridas(desde, ahora, cs)
	if r.Total != 4 || r.Rojas != 1 || r.ConFlaky != 2 {
		t.Fatalf("resumen: %+v", r)
	}
	if !r.TendenciaOK || r.Mitad1 != 100 || r.Mitad2 != 0 {
		t.Errorf("tendencia: %+v", r)
	}
	if !r.Puntos[0].Fin.Before(r.Puntos[3].Fin) {
		t.Error("los puntos van de la corrida más antigua a la más nueva")
	}
	if got := ResumirCorridas(desde, ahora, nil); got.Hay {
		t.Errorf("sin corridas no hay resumen: %+v", got)
	}
}

func TestPruebasQueFallan(t *testing.T) {
	desde := hace(10 * 24 * time.Hour)
	ps := []Prueba{
		{Nombre: "b", Fallos: 5, Ultima: hace(time.Hour)},
		{Nombre: "a", Fallos: 1, Inestable: true, Pasadas: 2, Ultima: hace(time.Hour)},
		{Nombre: "vieja", Fallos: 50, Ultima: hace(30 * 24 * time.Hour)},
		{Nombre: "c", Fallos: 5, Ultima: hace(2 * time.Hour)},
	}
	got := PruebasQueFallan(desde, ps, 3)
	names := ""
	for _, p := range got {
		names += p.Nombre
	}
	if names != "abc" {
		t.Errorf("orden: %q (inestables primero, luego por fallos y nombre; sin las viejas)", names)
	}
	if got := PruebasQueFallan(desde, ps, 1); len(got) != 1 {
		t.Errorf("límite: %d", len(got))
	}
}

func TestPctYMax(t *testing.T) {
	if p, ok := Pct(1, 3); !ok || p != 33 {
		t.Errorf("Pct = %d %v", p, ok)
	}
	if _, ok := Pct(0, 0); ok {
		t.Error("0 de 0 no es un porcentaje")
	}
	if Max(nil) != 1 || Max([]int{3, 9, 2}) != 9 {
		t.Error("Max")
	}
}
