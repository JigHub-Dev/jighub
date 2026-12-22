package estadisticas

import (
	"fmt"
	"testing"
	"time"
)

func TestDesglosar(t *testing.T) {
	cambios := []Cambio{
		{Tx: 1, Agente: "zoe", En: hace(100 * time.Hour), Rutas: []string{"internal/web/"}},          // antes de medir: en verde, sin tiempo
		{Tx: 2, Agente: "bea/sub", En: hace(10 * time.Hour), Rutas: []string{"docs/"}},               // 1 h
		{Tx: 3, Agente: "bea", En: hace(9 * time.Hour), Revertido: true},                             // revertido: ni verde ni tiempo
		{Tx: 4, Agente: "ana", Persona: "@carla", En: hace(8 * time.Hour), Rutas: []string{"docs/"}}, // 3 h
		{Tx: 6, Agente: "ana", En: hace(time.Hour)},                                                  // sin probar
	}
	verdes := []Verificada{{Fin: hace(5 * time.Hour), Tip: 5}, {Fin: hace(9 * time.Hour), Tip: 2}, {Fin: hace(2 * time.Hour), Tip: 5}}
	choques := []Choque{{Agente: "nil/sub", Rutas: []string{"docs/"}}}
	d := Desglosar(cambios, verdes, hace(50*time.Hour), choques)

	if tt := d.Total; tt.Entraron != 5 || tt.EnVerde != 3 || tt.Revertidos != 1 || tt.SinProbar != 1 || tt.Medidos != 2 || tt.Mediana != 2*time.Hour || tt.Choques != 1 {
		t.Errorf("total: %+v", tt)
	}
	var nombres []string
	for _, f := range d.Agentes.Filas {
		nombres = append(nombres, f.Nombre)
	}
	if got := fmt.Sprint(nombres); got != "[ana bea nil zoe]" {
		t.Errorf("agentes en orden alfabético y sin subagentes: %s", got)
	}
	if p := d.Personas.Filas; len(p) != 2 || p[0].Nombre != SinPersona || p[0].Entraron != 4 || p[1].Nombre != "@carla" || p[1].Choques != 0 {
		t.Errorf("personas: %+v", p)
	}
	if r := d.Ruta.Filas; len(r) != 2 || r[0].Nombre != "docs/" || r[0].Entraron != 2 || r[0].Choques != 1 || r[0].Mediana != 2*time.Hour {
		t.Errorf("carpetas: %+v", r)
	}
}

func TestDesglosarSinCorridas(t *testing.T) {
	d := Desglosar([]Cambio{{Tx: 1, Agente: "ana", En: hace(time.Hour)}}, nil, time.Time{}, nil)
	if d.Total.EnVerde != 0 || d.Total.SinProbar != 1 || d.Total.Medidos != 0 {
		t.Errorf("sin corridas no hay verde ni tiempo: %+v", d.Total)
	}
}

func TestTablaConTope(t *testing.T) {
	var cambios []Cambio
	for i := range TopeFilas + 3 {
		cambios = append(cambios, Cambio{Tx: int64(i + 1), Agente: fmt.Sprintf("a%03d", i)})
	}
	got := Desglosar(cambios, nil, time.Time{}, nil).Agentes
	if len(got.Filas) != TopeFilas || got.Mas != 3 || got.Filas[0].Nombre != "a003" {
		t.Errorf("quedan las de actividad más reciente, por nombre: %d filas, %d más, primera %q", len(got.Filas), got.Mas, got.Filas[0].Nombre)
	}
}

func TestPrefijo(t *testing.T) {
	for in, want := range map[string]string{"a.go": "(raíz)", "docs/a.md": "docs/", "internal/web/x/y.go": "internal/web/"} {
		if got := Prefijo(in); got != want {
			t.Errorf("Prefijo(%q) = %q, quería %q", in, got, want)
		}
	}
}
