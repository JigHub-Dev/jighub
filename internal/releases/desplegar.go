package releases

import (
	"jighub/internal/idioma"
	"jighub/internal/textos"
	"jighub/internal/trunks"
)

// ErrNotDeployable: se pidió desplegar una versión que no se puede desplegar.
var ErrNotDeployable = idioma.NuevoError(textos.EntregaBNoDesplegable)

// DeployTx es el @N de principal que se despliega al pedir esta versión por su nombre.
func (r Release) DeployTx() (uint64, error) {
	if r.Draft || !r.Withdrawn.IsZero() || r.Trunk != trunks.Principal {
		return 0, ErrNotDeployable
	}
	return r.Tx, nil
}
