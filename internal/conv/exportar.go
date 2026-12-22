package conv

import "context"

// RedactLinked aplica a los datos de un evento «linked» la regla de la línea de tiempo (redactLink) para quien no pasa por
// Load: la exportación de issues. Quien mira va en ctx (WithReadable).
func (s *Service) RedactLinked(ctx context.Context, own Project, data map[string]any) {
	s.redactLink(ctx, own, data)
}
