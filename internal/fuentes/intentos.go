package fuentes

import (
	"context"
	"time"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// Intentos dice qué se intentó y no funcionó: lo revertido, lo retenido, lo rechazado y lo soltado sin terminar.
type Intentos interface {
	En(ctx context.Context, c ConsultaIntentos) ([]Intento, error)
}

// ConsultaIntentos pregunta por unos archivos, por un tema o por las dos cosas.
type ConsultaIntentos struct {
	Project store.Project
	Viewer  authz.Actor // la implementación filtra lo que no puede leer
	Trunk   string
	Paths   []string // el archivo y sus nombres de antes; vacío es solo por tema
	Tema    string   // "" es sin filtro
	Limit   int
}

// Intento es algo que no entró o que se deshizo, con su motivo.
type Intento struct {
	Clase  string // "revertido", "retenido", "rechazado" o "soltado"
	Ref    string // «@N», o la referencia que tenga lo retenido
	Titulo string
	Motivo string
	Autor  string
	Fecha  time.Time
	Paths  []string
	URL    string
}

const maxAttempts = 10

// DeIntentos es el proveedor de lo intentado en el archivo por el que se pregunta.
func DeIntentos(i Intentos) Proveedor {
	return Proveedor{Nombre: "attempts", Buscar: func(ctx context.Context, c Consulta, _ []Fuente) ([]Fuente, error) {
		list, err := i.En(ctx, ConsultaIntentos{Project: c.Project, Viewer: c.Viewer, Trunk: c.Objetivo.Trunk, Paths: c.Paths(), Limit: maxAttempts})
		out := make([]Fuente, 0, len(list))
		for _, a := range list {
			out = append(out, Fuente{Clase: Intentado, Relacion: TocoArchivo, Ref: a.Ref, Titulo: a.Titulo, Texto: a.Motivo,
				Autor: a.Autor, Fecha: a.Fecha, URL: a.URL})
		}
		return out, err
	}}
}
