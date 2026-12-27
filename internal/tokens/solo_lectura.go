package tokens

import (
	"context"
	"net/http"
	"strings"
	"time"

	"jighub/internal/authz"
	"jighub/internal/scope"
	"jighub/internal/store"
)

// jig no pasa por jighub para escribir: habla con jigd con el token que se le firma aquí. Mientras la instalación está en
// solo lectura (mantenimiento), ese token no lleva `land`: leer sigue igual y quien pide escribir recibe el aviso.

// ReadOnlyState dice si la instalación está en solo lectura y con qué aviso.
type ReadOnlyState func(context.Context) (message string, on bool)

// FrenoSoloLectura cierra la entrada de cambios mientras la instalación está en solo lectura. Va en Frenos: así la ven el
// intercambio, `jig login`, los motivos que se le cuentan a quien queda frenado y lo que entra por la web o la API.
func FrenoSoloLectura(state ReadOnlyState) Freno {
	return func(ctx context.Context, _ authz.Actor, _ store.Project, _ time.Time) (*Veto, error) {
		if message, on := state(ctx); on {
			return &Veto{Motivo: message}, nil
		}
		return nil, nil
	}
}

// maintenanceNextStep sigue al aviso cuando se niega el intercambio.
const maintenanceNextStep = " (No se emitió el token: pide solo alcances de lectura, o vuelve a intentarlo cuando quien administra la instalación quite el mantenimiento.)" // idioma: no: va en la respuesta de la API

// refusedByMaintenance niega el intercambio que pide escribir durante el mantenimiento, diciendo por qué: quedarse sin ese
// alcance en silencio se leería como falta de permiso. Lo que no pide escribir por su nombre sigue (y sale sin `land`).
func (e *Exchanger) refusedByMaintenance(ctx context.Context, requested string) *OAuthError {
	if e.ReadOnly == nil || !asksToWrite(requested) {
		return nil
	}
	if message, on := e.ReadOnly(ctx); on {
		return oerr(http.StatusServiceUnavailable, "temporarily_unavailable", message+maintenanceNextStep)
	}
	return nil
}

// asksToWrite dice si lo pedido nombra algún alcance que no sea de leer.
func asksToWrite(requested string) bool {
	for _, s := range strings.Fields(requested) {
		if !scope.IsRead(s) {
			return true
		}
	}
	return false
}
