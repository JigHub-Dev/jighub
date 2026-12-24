package vcuentas

import (
	"jighub/internal/web/vistas/vbase"
	"time"
)

// ProjectsVM es el dato de la lista de proyectos.
type ProjectsVM struct {
	vbase.Page
	Items []ProjectItem
	Error string
	// NeedsOrg: en la nube, la cuenta todavía no tiene organización donde crear proyectos.
	NeedsOrg bool
	// NoOrg: la cuenta no está en ninguna organización, no puede crear una y no ve más que lo público. CantCreate: no tiene
	// dónde crear un proyecto ni organización que crear.
	NoOrg, CantCreate bool
	// VariasOrgs: la lista mezcla organizaciones, así que cada nombre lleva la suya delante (dos «app» no se distinguen solos).
	VariasOrgs bool
	// StrongAuth son las organizaciones cerradas para la cuenta por falta de un segundo factor (dospasos.go).
	StrongAuth []string
	Invited    int      // invitaciones que la persona tiene por contestar (la nube)
	NoAccess   []string // organizaciones suyas de las que no ve ningún proyecto
	PageNum    int      // página de la lista, desde 1
	Pages      int
}

// ProjectItem es un proyecto en la lista, con su estado vivo si jigd respondió.
type ProjectItem struct {
	Ref    vbase.ProjectRef
	Status *vbase.Status
	Err    string
	// DeletesAt: tiene un borrado programado para entonces (cero: no).
	DeletesAt time.Time
}
