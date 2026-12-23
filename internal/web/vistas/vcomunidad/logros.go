package vcomunidad

import (
	"jighub/internal/community"
	"jighub/internal/web/vistas/vbase"
)

// LogrosAyudaVM es la página «Qué significa cada insignia».
type LogrosAyudaVM struct {
	vbase.Page
	Rules []community.BadgeRule
}
