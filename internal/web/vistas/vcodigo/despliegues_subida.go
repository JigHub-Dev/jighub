package vcodigo

import (
	"jighub/internal/antesdesubir"
	"jighub/internal/deployments"
	"jighub/internal/web/vistas/vbase"
)

// EnvShipVM es la página de una subida.
type EnvShipVM struct {
	vbase.Page
	Base, Env        string
	FromText, ToText string // lo que queda escrito en el formulario
	Back             bool   // va de un @N nuevo a uno más viejo: lo que se cuenta es lo que se retira
	Heading          string
	Sh               deployments.Shipment
	Text             string
	Others           int // cambios que cuentan pero no se listan
	Prev             string
	PrevTx           uint64
	Alert            string
	Warning          string // lo que sube no está verificado
	Ready            bool   // hay algo que enseñar
	Before           antesdesubir.Notes
}
