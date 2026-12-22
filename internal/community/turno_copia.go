package community

import "github.com/google/uuid"

// CopySlot toma el turno de copiar de una persona: jighub hace una copia a la vez por persona, porque ante jig todas las firma el
// servicio. ok es false si ya tiene una en marcha; release lo devuelve.
func (s *Service) CopySlot(by uuid.UUID) (release func(), ok bool) {
	if _, busy := s.copying.LoadOrStore(by, struct{}{}); busy {
		return nil, false
	}
	return func() { s.copying.Delete(by) }, true
}
