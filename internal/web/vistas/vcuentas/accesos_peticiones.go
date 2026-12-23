package vcuentas

import (
	"github.com/google/uuid"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
	"time"
)

// AccessRequestsVM es la página de pedir acceso: a quien mantiene, la lista; a los demás, el formulario o lo que ya pidió.
type AccessRequestsVM struct {
	Page      vbase.Page
	Ref       vbase.ProjectRef
	CanList   bool
	CanDecide bool
	Requests  []store.ListAccessRequestsRow
	Mine      *store.GetPendingAccessRequestRow
	Askable   []authz.Role // los roles por encima del que ya se tiene
	// Renews son las peticiones de la lista que renuevan un acceso, con la fecha en que vence lo que se tiene.
	Renews map[uuid.UUID]time.Time
	// Renew es el rol propio que está por caducar y se puede pedir renovar (vacío: ninguno), hasta RenewUntil.
	Renew      authz.Role
	RenewUntil time.Time
}
