package vcodigo

import (
	"jighub/internal/onboarding"
	"jighub/internal/web/vistas/vbase"
)

// repoUpload es ese apartado de los primeros pasos. Sin Steps no se ofrece; Blocked dice por qué a quien venía a subir.
type RepoUpload struct {
	Steps    []onboarding.Step     // instalar jig, entrar y jig push
	Git      []onboarding.Step     // «¿Vienes de Git?», plegado
	Caps     string                // los topes (uploadCaps)
	Troubles []vbase.UploadTrouble // lo que puede salir mal y cómo se arregla
	Blocked  string
	Asked    bool // se llegó pidiendo subir: no se ofrece a la vez lo que dejaría de admitir la subida
}
