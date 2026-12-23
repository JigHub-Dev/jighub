package releases

import (
	"errors"

	"jighub/internal/trunks"
)

// ErrNotDeployable: se pidió desplegar una versión que no se puede desplegar.
var ErrNotDeployable = errors.New("esa versión no se despliega: tiene que estar publicada, sin retirar y ser del tronco principal")

// DeployTx es el @N de principal que se despliega al pedir esta versión por su nombre.
func (r Release) DeployTx() (uint64, error) {
	if r.Draft || !r.Withdrawn.IsZero() || r.Trunk != trunks.Principal {
		return 0, ErrNotDeployable
	}
	return r.Tx, nil
}
