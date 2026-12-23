package vadmin

import (
	"jighub/internal/apiusage"
	"jighub/internal/web/vistas/vbase"
	"strings"
	"time"
)

// usageHref es la pantalla de uso de la lista de tokens cuyos formularios van a base: /ajustes/tokens o …/agentes/<agente>/tokens.
func UsageHref(base string) string {
	if base == "/ajustes/tokens" {
		return base + "/uso"
	}
	return strings.TrimSuffix(base, "/tokens") + "/uso"
}

// UsageVM es una pantalla de uso: la de una cuenta (Subjects) o la de una aplicación (App).
type UsageVM struct {
	vbase.Page
	Heading, Intro string
	Back           string
	Days           int
	Since          time.Time
	Subjects       []apiusage.Subject
	App            *apiusage.App
}
