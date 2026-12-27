package vcomunidad

import (
	"context"
	"jighub/internal/idioma"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"strings"
)

// WelcomeStep es un primer paso de una cuenta: se marca hecho con un dato real de la cuenta, y dice cómo se comprobó.
type WelcomeStep struct {
	Title  string
	Body   string
	Check  string // qué dato lo marca como hecho
	Done   bool
	Action string // texto del enlace mientras no está hecho
	Href   string
	Other  string // segunda salida, opcional
	OtherH string
}

// WelcomeGroup es un grupo de pasos con su título.
type WelcomeGroup struct {
	Title string
	Steps []WelcomeStep
}

// WelcomeVM es el dato de la página de bienvenida.
type WelcomeVM struct {
	vbase.Page
	Groups []WelcomeGroup
	Done   int
	Total  int
	// NoAccess: organizaciones de las que no ve ningún proyecto (quien llega por un enlace de invitación).
	NoAccess []string
	// Nueva: la cuenta se acaba de crear (el último día): la recibe la ardilla.
	Nueva bool
}

// WelcomeNotice es el aviso de primeros pasos de Inicio, para una cuenta nueva y sin actividad.
type WelcomeNotice struct {
	Total int
	Done  int
}

func progressText(ctx context.Context, done, total int) string {
	return textos.ComunidadPortalBienvenidaAvance.T(ctx, idioma.Numero(ctx, done), idioma.Numero(ctx, total))
}

// slugOf da un id de ancla a partir de un título corto sin tildes.
func slugOf(title string) string { return strings.ReplaceAll(strings.ToLower(title), " ", "-") }
