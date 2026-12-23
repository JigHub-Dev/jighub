package vcomunidad

import (
	"jighub/internal/web/vistas/vbase"
)

// BadgeKeyVM es la página que enseña la clave recién creada.
type BadgeKeyVM struct {
	PS       vbase.ProjectSettingsVM
	Key      string
	Snippets []vbase.BadgeSnippet
}
