package vcodigo

import (
	"jighub/internal/jigd"
	"jighub/internal/onboarding"
	"jighub/internal/web/vistas/vbase"
)

// NewProjectVM es el formulario «Nuevo proyecto». Val trae los valores que el formulario ya tenía (si falló).
type NewProjectVM struct {
	vbase.Page
	Orgs         []vbase.OrgChoice
	Val          map[string]string
	Checked      map[string]bool
	Vis          []vbase.VisOpt
	Templates    []onboarding.Template
	Lic          []onboarding.License
	Error        string
	CanUpload    bool // jig está abierto por red: se ofrece «Voy a subir un repositorio que ya tengo»
	CanCreateOrg bool
}

// FirstStepsVM es la página «Primeros pasos» de un proyecto.
type FirstStepsVM struct {
	vbase.Page
	Ref     vbase.ProjectRef
	Fresh   bool
	Guide   onboarding.Guide
	Empty   bool
	Talk    []vbase.HomeTalk // como en el inicio, solo si el proyecto no tiene archivos (inicio_discusiones.go)
	WebOnly bool             // nube: no hay carpetas de jig para quien lee, así que van los pasos desde la web
	Prueba  jigd.Pruebas
	// GitByNet: jig está abierto por red, así que «Si prefieres git» va con jh y no con git-remote-jig.
	GitByNet bool
	// Lo que quien mira puede hacer: los pasos solo ofrecen eso.
	CanLand, CanAccess bool
	Repo               RepoUpload // «Traer un repositorio que tienes en tu computadora» (subir_repo.go)
}

// AdvancedVM es la pestaña «Avanzado» de los ajustes: archivar y borrar.
type AdvancedVM struct {
	vbase.ProjectSettingsVM
	Archived  bool
	CanDanger bool   // archivar y reabrir: dueño del proyecto
	CanDelete bool   // borrar: dueño de la organización
	JigID     string // id de jig del proyecto que se enseña: viaja con la confirmación del borrado
	Lands     int
	// IsTemplate: está marcado como plantilla (se puede crear proyectos a partir de él).
	IsTemplate bool
	// Unlinkable: solo recibe lo de `jig push` y jig sabe desenlazarlo (lo decide quien es dueño, como archivar).
	Unlinkable bool
}
