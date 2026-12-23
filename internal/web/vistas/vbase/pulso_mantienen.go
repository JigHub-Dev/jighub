package vbase

import (
	"jighub/internal/community"
)

// AreasVM es la pantalla «A quién preguntar».
type AreasVM struct {
	Page Page
	Ref  ProjectRef
	Data community.ProjectAreas
}
