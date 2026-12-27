package vcodigo

import (
	"context"
	"strconv"
	"time"

	"jighub/internal/textos"
)

// Los datos de «¿Por qué esto es así?»: lo que reúne internal/fuentes, ya tapado y en el orden en que se lee.

// PorqueFuente es algo que explica el archivo, unas líneas o una función.
type PorqueFuente struct {
	Clase    string // cambio | nota | issue | propuesta | discusion | hilo | doc | wiki | intento
	Ref      string
	Titulo   string
	Texto    string // recorte, ya tapado
	Autor    string
	Fecha    time.Time
	From, To int    // líneas del archivo que explica; 0 si no aplica
	URL      string // ruta del sitio; vacía si no hay página
	Tramos   string // «L3-L5, L9»
	Buscaba  string // de un intento, para qué era el cambio que no quedó
	Notas    string // las notas puestas en el cambio
	Entero   bool   // el texto va a la vista, sin plegar
}

// PorqueGrupo son las fuentes que salen por la misma relación, en el orden en que se leen.
type PorqueGrupo struct {
	Titulo  string
	Fuentes []PorqueFuente
}

// PorqueSimbolo es una función o un tipo del archivo que se puede elegir.
type PorqueSimbolo struct{ Value, Label string }

// PorqueVM es el panel.
type PorqueVM struct {
	URL      string // del propio panel, con su @N
	LineBase string // delante de #L: vacío si la página ya enseña las líneas
	Fuente   bool   // la página enseña el código de un documento (?fuente=1)
	Lineas   string // lo escrito en el campo
	Simbolo  string
	Simbolos []PorqueSimbolo
	HayLines bool
	Objetivo string // de qué son las fuentes
	Error    string
	Espera   string // dirección que se vuelve a pedir mientras se calcula la autoría
	Grupos   []PorqueGrupo
	Parcial  []string
	Copia    string // el texto para el agente
}

// PorqueTramos dice qué líneas explica una fuente.
func PorqueTramos(ctx context.Context, f PorqueFuente) string {
	if f.To > f.From {
		return textos.PorqueLineasEn.T(ctx, f.Tramos)
	}
	return textos.PorqueLineaEn.T(ctx, f.Tramos)
}

// porqueAncla es el ancla del primer tramo seguido que explica la fuente.
func porqueAncla(f PorqueFuente) string {
	a := "#L" + strconv.Itoa(f.From)
	if f.To > f.From {
		a += "-L" + strconv.Itoa(f.To)
	}
	return a
}
