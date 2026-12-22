package labels

// Añadir a un proyecto que ya existe las etiquetas que le falten del juego por omisión de su organización, sin cambiar ni
// borrar ninguna (docs/diseno/etiquetas-de-organizacion-y-fusion.md).

import (
	"context"
	"errors"
	"strings"

	"jighub/internal/conv"
)

// Missing son las del juego cuyo nombre no tiene ninguna de las etiquetas que el proyecto puede usar.
func Missing(have []Label, set []Input) []Input {
	taken := map[string]bool{}
	for _, l := range have {
		taken[strings.ToLower(l.Name)] = true
	}
	var out []Input
	for _, in := range set {
		if !taken[strings.ToLower(strings.TrimSpace(in.Name))] && len(out) < MaxSet {
			out = append(out, in)
		}
	}
	return out
}

// AddMissing crea como etiquetas del proyecto las que faltan y devuelve sus nombres. El juego lo pone quien llama (es el de la
// organización del proyecto), igual que el permiso (project.settings).
func (s *Service) AddMissing(ctx context.Context, p conv.Project, set []Input) ([]string, error) {
	have, err := s.Effective(ctx, p)
	if err != nil {
		return nil, err
	}
	added := []string{}
	for _, in := range Missing(have, set) {
		l, err := s.Create(ctx, p, false, in)
		if errors.Is(err, ErrTaken) { // otra petición la creó a la vez
			continue
		}
		if err != nil {
			return added, err
		}
		added = append(added, l.Name)
	}
	return added, nil
}
