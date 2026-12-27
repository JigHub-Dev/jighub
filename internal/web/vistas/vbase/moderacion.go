package vbase

import (
	"jighub/internal/accounts"
	"time"
)

// ReportRow es un reporte en una cola.
type ReportRow struct {
	ID         string
	Reason     string
	ReasonKey  string
	Kind       string
	Label      string
	Href       string
	Detail     string
	Reporter   string
	Target     string
	Project    string
	State      string
	Resolution string
	Note       string
	At         time.Time
	Open       bool
	Options    []ResolveOpt
}

// ResolveOpt es una resolución posible de un reporte.
type ResolveOpt struct{ Key, Label string }

// BlockRow es un bloqueo de proyecto.
type BlockRow struct {
	ID     string
	Handle string
	Name   string
	Kind   string
	Reason string
	At     time.Time
	Until  *time.Time // un límite vence; un bloqueo no
}

// ModerationVM es una cola de moderación (de proyecto o de la instalación).
type ModerationVM struct {
	Page
	Scope       string // proyecto | instalacion
	Ref         *ProjectRef
	Action      string // base de las rutas de la cola
	Open        []ReportRow
	Closed      []ReportRow
	Blocks      []BlockRow
	CanBlock    bool
	Adv         *AdvVM          // moderación avanzada del proyecto (moderacion_avanzada.go)
	OpenAppeals int             // en la cola de la instalación: apelaciones abiertas de todos los proyectos (moderacion_instalacion.go)
	Appeals     []TakedownRow   // apelaciones de lo oculto que quien mira puede decidir (retiradas.go)
	Suspensions []SuspensionRow // cuentas suspendidas (suspensiones.go); Suspend es la que se viene a suspender
	Suspend     string
	// Acciones son los proyectos ocultos, perfiles vaciados y diseños retirados vigentes; OcultarProyecto, VaciarPerfil y
	// VaciarDisenoOrg, VaciarPaginaOrg, RetirarTextos y RetirarLista, lo que se viene a hacer (moderacion_acciones.go).
	Acciones        []accounts.ModerationAction
	OcultarProyecto string
	VaciarPerfil    string
	VaciarDisenoOrg string
	VaciarPaginaOrg string
	RetirarTextos   string
	RetirarLista    string
	Recent          bool // solo los reportes de las últimas 24 h

	// AppealsUnread: no se pudieron leer las apelaciones.
	AppealsUnread bool
}
