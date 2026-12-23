package vrevision

import (
	"jighub/internal/authz"
	"jighub/internal/web/vistas/vbase"
)

// Las acciones del formulario.
const (
	BulkPreview = "copiar-ver"
	BulkCopy    = "copiar"
	BulkAccess  = "acceso"
	BulkRotate  = "rotar"
	BulkCut     = "cortar"
)

// AgentsBulkVM es la pantalla.
type AgentsBulkVM struct {
	vbase.Page
	Base, List   string
	Agents       []AgentPick
	Projects     []vbase.ProjectOpt
	Roles        []authz.Role
	Form         AgentsBulkForm
	Error        string
	Preview      bool // Done es lo que cambiaría, todavía sin aplicar
	Done         []AgentBatchRow
	Secrets      string // «agente<tabulador>token<tabulador>secreto»; solo en esta respuesta
	SecretsCount int
}

// AgentPick es un agente que se puede marcar. Stopped dice por qué está frenado; vacío: no lo está.
type AgentPick struct {
	Handle, Name, State string
	Checked             bool
}

// AgentsBulkForm es lo elegido.
type AgentsBulkForm struct {
	All                          bool
	Model, Project               string
	Role                         authz.Role
	Limits, Hours, Trunks, Queue bool
	ExpiresDays                  int // rotar los que vencen en estos días; 0: todos
	ConfirmCut                   bool
}
