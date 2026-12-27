package espacio

import (
	"context"

	"jighub/internal/store"
	"jighub/internal/tope"
)

// Usage es lo que ocupa un dueño con lo último medido, que es lo que miran las puertas (Fits). false: no tiene tope. No
// pregunta a jig ni reparte nada.
func (s *Service) Usage(ctx context.Context, o Owner) (tope.Consumo, bool, error) {
	if !s.Enforced() {
		return tope.Consumo{}, false, nil
	}
	ctx = cross(ctx)
	st, err := s.read(ctx, store.New(s.pool), o)
	if err != nil || st.Limit == nil {
		return tope.Consumo{}, false, err
	}
	c := tope.Counted("storage_bytes", "Espacio ocupado", max(*st.Limit, 1), st.Used(), // idioma: no
		"No se libera solo: borra adjuntos, paquetes o copias de propuestas cerradas (Ajustes → Tu trabajo → Espacio).") // idioma: no
	c.Unit = "bytes"
	return c, true, nil
}
