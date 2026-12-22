package accounts

import "github.com/google/uuid"

// ScimInTurn dice si un alta o cambio de grupo de la organización tiene ya el turno dentro del proceso.
func ScimInTurn(org uuid.UUID) bool {
	v, ok := scimTurns.Load(org)
	return ok && len(v.(chan struct{})) == 1
}
