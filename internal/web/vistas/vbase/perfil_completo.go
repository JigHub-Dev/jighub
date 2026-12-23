package vbase

import (
	"jighub/internal/community"
)

// StatusVM es el estado de una cuenta listo para pintar. Declared rotula la disponibilidad de un agente: la dice él, jig no la comprueba.
type StatusVM struct {
	Message    string
	Avail      string
	AvailLabel string
	Declared   bool
	Until      string // «hasta el 5 ene 2027»; vacío si no vence
}

// Empty dice si no hay nada que mostrar.
func (v StatusVM) Empty() bool { return v.Message == "" && v.AvailLabel == "" }

// PillKind y Icon son el aspecto de la disponibilidad: color e icono van juntos con el texto, nunca solos.
func (v StatusVM) PillKind() string {
	switch v.Avail {
	case community.AvailAvailable:
		return "ok"
	case community.AvailBusy:
		return "aviso"
	}
	return "neutro"
}

func (v StatusVM) Icon() string {
	switch v.Avail {
	case community.AvailAvailable:
		return "circle-check"
	case community.AvailBusy:
		return "circle-dot"
	}
	return "circle-pause"
}

// PillText es el texto de la píldora: «Disponible», o «Disponible (declarada)» si la cuenta es un agente.
func (v StatusVM) PillText() string {
	if v.Declared {
		return v.AvailLabel + " (declarada)"
	}
	return v.AvailLabel
}

// LinkVM es un enlace propio del perfil. Host se muestra junto a la etiqueta para que se vea adónde lleva.
type LinkVM struct {
	Label string
	Href  string
	Host  string
}

// LinkSlot es un par etiqueta y dirección del editor.
type LinkSlot struct {
	Label string
	URL   string
}

// ListRowVM es una lista en el índice de listas y en el perfil de una organización.
type ListRowVM struct {
	Name        string
	Href        string
	Description string
	N           int // proyectos que quien mira puede ver
	Private     bool
}
