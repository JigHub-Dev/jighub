package boards

import (
	"strings"

	"github.com/google/uuid"
)

// Check dice, sin escribir nada, si raw valdría como valor del campo: lo mismo que acepta SetValue. Vacío (quitar) vale.
// Sirve para añadir un ítem con sus valores sin dejarlo a medias.
func (f Field) Check(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	id, idErr := uuid.Parse(raw)
	switch f.Kind {
	case KindText:
		if len([]rune(raw)) > 2000 {
			return ErrValue
		}
		return nil
	case KindNumber:
		_, err := ParseNumber(raw)
		return err
	case KindDate:
		_, err := ParseDate(raw)
		return err
	case KindSelect:
		for _, o := range f.Options {
			if (idErr == nil && o.ID == id) || strings.EqualFold(o.Name, raw) {
				return nil
			}
		}
		return ErrOption
	case KindIteration:
		for _, i := range f.Iterations {
			if (idErr == nil && i.ID == id) || strings.EqualFold(i.Title, raw) {
				return nil
			}
		}
		return ErrIteration
	}
	return ErrFieldKind
}
