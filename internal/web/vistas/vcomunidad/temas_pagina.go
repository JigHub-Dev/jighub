package vcomunidad

import (
	"jighub/internal/community"
	"jighub/internal/web/vistas/vbase"
)

// TopicsVM es el dato de /temas.
type TopicsVM struct {
	vbase.Page
	Topics    []community.TopicInfo
	CanFollow bool
	Followed  map[string]bool
}

// topicFacts es la línea de un tema.
func topicFacts(t community.TopicInfo) string {
	out := vbase.Plural(t.Projects, "proyecto", "proyectos") + " de " + vbase.Plural(t.Organizations, "organización", "organizaciones")
	if t.Moving > 0 {
		out += ", " + vbase.Plural(t.Moving, "se mueve", "se mueven") + " esta semana"
	}
	return out
}
