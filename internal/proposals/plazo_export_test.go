package proposals

import (
	"time"

	"github.com/google/uuid"
)

// SetLockedTimeout acorta el plazo de las transacciones que esperan candados; devuelve cómo dejarlo como estaba.
func SetLockedTimeout(d time.Duration) (restore func()) {
	old := lockedTimeout
	lockedTimeout = d
	return func() { lockedTimeout = old }
}

// LockProposal toma el cerrojo de la propuesta, como una unión en marcha; devuelve cómo soltarlo.
func (s *Service) LockProposal(id uuid.UUID) (unlock func()) {
	mu := s.lockFor(id)
	mu.Lock()
	return mu.Unlock
}
