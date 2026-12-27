package vcodigo

import (
	"jighub/internal/web/vistas/vbase"
)

// FreezeVM es la página «Congelación» de un proyecto.
type FreezeVM struct {
	vbase.Page
	// Nav: las secciones de ajustes, solo para quien puede abrirlas.
	Nav    *vbase.ProjectSettingsVM
	Ref    vbase.ProjectRef
	Rows   []FreezeRow
	Manage bool
	// Trunks son los troncos abiertos además del principal, para elegir cuál congelar.
	Trunks []string
	// ByNetwork: jighub habla con jig por red, así que una ventana de todo el proyecto también frena a `jig`.
	ByNetwork bool
	// ByTrunk: además jig entiende el permiso por tronco, así que la de un solo tronco también le frena.
	ByTrunk bool
	// Enforced: jig aplica las ventanas, así que frena todo, también por su socket. NoPasses: y ahí un pase no sirve.
	Enforced, NoPasses bool
	// ProposalsOpen: la de todo el proyecto deja subir versiones de propuestas, porque jig las deja fuera.
	ProposalsOpen bool
	// Removing son las quitadas que jig aún puede estar aplicando.
	Removing []FreezeRow
	// Requests son los pases pedidos sin decidir: todos para quien administra; los suyos para los demás.
	Requests []FreezeRequestRow
	Form     FreezeForm
	Error    string
}

// FreezeForm es lo escrito al poner una ventana, para no perderlo si se rechaza.
type FreezeForm struct {
	Trunk, From, Until, Reason, Exempt string
	Weekly                             bool
}

// FreezeRow es una ventana en la página.
type FreezeRow struct {
	ID, Scope, From, Until, Reason, By string
	Active, Network                    bool
	Weekly                             bool // se repite cada semana
	FromOrg                            bool // la puso la organización: aquí no se quita
	// Jig: jig la aplica. Pending: tiene que aplicarla y aún no la tiene; JigError dice por qué, si no la aceptó.
	Jig, Pending bool
	JigError     string
	CanPass      bool
	CanAsk       bool   // puede pedir un pase
	MyPass       string // hasta cuándo vale el pase abierto de quien mira
	Exempt       []string
	Passes       []FreezePassRow
}

// FreezeRequestRow es un pase pedido.
type FreezeRequestRow struct {
	ID, Handle, Reason, Scope, Until string
	Mine, CanDecide                  bool
}

// FreezePassRow es un pase abierto.
type FreezePassRow struct{ Handle, Reason, Until string }
