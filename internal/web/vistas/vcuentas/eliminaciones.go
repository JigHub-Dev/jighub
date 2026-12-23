package vcuentas

import (
	"jighub/internal/web/vistas/vbase"
	"time"
)

// PurgeReqRow es una petición en la página. Sin el texto.
type PurgeReqRow struct {
	ID          string
	What        string
	Where, Href string
	By          string
	At          time.Time
	Open        bool
	// De una cerrada: eliminada (con quién confirmó, vacío si no hizo falta) o descartada.
	Cancelled bool
	ClosedBy  string
	ClosedAt  time.Time

	Pending    vbase.PendingPurge
	Reported   bool
	Action     string      // a dónde va el formulario de confirmar; vacío: quien mira no confirma
	Fields     [][2]string // sus campos ocultos
	ReadHref   string      // dónde leer lo que se va a eliminar, para quien modera
	ReportHref string      // quien escribió el texto: reportarlo
	CanCancel  bool
}

// PurgeReqVM es la página de eliminaciones de un proyecto.
type PurgeReqVM struct {
	vbase.Page
	Ref       vbase.ProjectRef
	Moderator bool
	Enabled   bool // la instalación elimina lo borrado
	Open      []PurgeReqRow
	Closed    []PurgeReqRow
}
