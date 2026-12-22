package espacio

// La holgura de quien no tiene sitio (Service.SmallRoom). Con el tope lleno, el tope de cada proyecto en jig es lo que ya ocupa:
// un `land` que solo borra entra, pero un arreglo de pocas líneas no, ni desde jighub ni con `jig` directo. A esos proyectos
// se les deja SmallRoom por encima de lo que ocupaban al quedarse sin sitio. No se acumula: mientras sigan sin sitio el límite
// no sube (solo baja si baja lo que ocupan), y no cuenta en lo comprometido del reparto. Se guarda en memoria: tras reiniciar se
// concede una vez más.

import "github.com/google/uuid"

// slackFloor es hasta dónde puede llegar el proyecto id, que ocupa occupied y al que el reparto deja crecer room. 0: no le
// hace falta holgura.
func (s *Service) slackFloor(id uuid.UUID, occupied, room int64) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.SmallRoom <= 0 || room >= s.SmallRoom {
		delete(s.floors, id)
		return 0
	}
	floor := occupied + s.SmallRoom
	if before, ok := s.floors[id]; ok {
		floor = min(floor, before)
	}
	if s.floors == nil {
		s.floors = map[uuid.UUID]int64{}
	}
	s.floors[id] = floor
	return floor
}
