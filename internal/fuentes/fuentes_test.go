package fuentes

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/jigd"
	"jighub/internal/tapado"
)

func give(name string, list []Fuente, err error) Proveedor {
	return Proveedor{Nombre: name, Buscar: func(context.Context, Consulta, []Fuente) ([]Fuente, error) { return list, err }}
}

func TestReunirOrdenaYNoRepite(t *testing.T) {
	old, new := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	res, err := Reunir(context.Background(), Consulta{},
		give("changes", []Fuente{{Clase: Cambio, Ref: "@1", Relacion: TocoArchivo, Fecha: new}, {Clase: Cambio, Ref: "@2", Relacion: TocoArchivo, Fecha: old}}, nil),
		give("lines", []Fuente{{Clase: Cambio, Ref: "@2", Relacion: EscribioLineas, Fecha: old}}, ErrParcial),
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Fuentes) != 2 || res.Fuentes[0].Ref != "@2" || res.Fuentes[0].Relacion != EscribioLineas || res.Fuentes[1].Ref != "@1" {
		t.Fatalf("orden o repetidos: %+v", res.Fuentes)
	}
	if len(res.Parcial) != 1 || res.Parcial[0] != "lines" {
		t.Fatalf("parcial: %v", res.Parcial)
	}
}

func TestReunirTapaAQuienNoEsMiembroAntesDeRecortar(t *testing.T) {
	tapado.Registrar(func(s string) string { return strings.ReplaceAll(s, "CLAVE-ENTERA", "[tapada]") })
	project := uuid.New()
	c := Consulta{}
	c.Project.ID = project
	text := strings.Repeat("a", maxText-6) + "CLAVE-ENTERA"
	outsider := tapado.ConFuera(context.Background(), func(context.Context, uuid.UUID) bool { return true })
	res, err := Reunir(outsider, c, give("x", []Fuente{{Ref: "@1", Titulo: "CLAVE-ENTERA", Texto: text}}, nil))
	if err != nil {
		t.Fatal(err)
	}
	f := res.Fuentes[0]
	if f.Titulo != "[tapada]" || strings.Contains(f.Texto, "CLAVE") || len(f.Texto) > maxText {
		t.Fatalf("sin tapar o sin recortar: %q %q", f.Titulo, f.Texto[len(f.Texto)-12:])
	}
}

func TestReunirTopeYFallo(t *testing.T) {
	var many []Fuente
	for i := range Max + 3 {
		many = append(many, Fuente{Clase: Cambio, Ref: strings.Repeat("x", i+1)})
	}
	res, err := Reunir(context.Background(), Consulta{}, give("x", many, nil))
	if err != nil || len(res.Fuentes) != Max || len(res.Parcial) != 1 {
		t.Fatalf("tope: %d fuentes, parcial %v, %v", len(res.Fuentes), res.Parcial, err)
	}
	refused, err := Reunir(context.Background(), Consulta{}, give("x", nil, &jigd.Error{Code: "InvalidArgument"}),
		give("y", []Fuente{{Clase: Cambio, Ref: "@1"}}, nil))
	if err != nil || len(refused.Fuentes) != 1 || len(refused.Parcial) != 1 || refused.Parcial[0] != "x" {
		t.Fatalf("una negativa de jig tumbó las demás: %+v %v", refused, err)
	}
	broken := errors.New("roto")
	if _, err := Reunir(context.Background(), Consulta{}, give("x", nil, broken)); !errors.Is(err, broken) {
		t.Fatalf("un fallo se tragó: %v", err)
	}
}
