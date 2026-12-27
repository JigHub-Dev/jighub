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
	Notice       string // el dueño elegido no es el que pedía la dirección
	CanUpload    bool   // jig está abierto por red: se ofrece «Voy a subir un repositorio que ya tengo»
	CanCreateOrg bool

	Usage string // cuántos proyectos lleva hoy frente al tope
}

// FirstStepsVM es la página «Primeros pasos» de un proyecto.
type FirstStepsVM struct {
	vbase.Page
	Ref     vbase.ProjectRef
	Fresh   bool
	Guide   onboarding.Guide
	Talk    []vbase.HomeTalk // como en el inicio, solo si el proyecto no tiene archivos (inicio_discusiones.go)
	WebOnly bool             // nube: no hay carpetas de jig para quien lee, así que van los pasos desde la web
	Prueba  jigd.Pruebas
	// GitByNet: jig está abierto por red, así que «Si prefieres git» va con jh y no con git-remote-jig.
	GitByNet bool
	// Lo que quien mira puede hacer: los pasos solo ofrecen eso.
	CanLand, CanAccess bool
	Repo               RepoUpload // «Traer un repositorio que tienes en tu computadora» (subir_repo.go)
	// NeedsFork: jig no le deja traer este proyecto a quien mira; en vez de las órdenes va «derívalo».
	NeedsFork bool
	// Es un derivado y se puede proponer a su original: nombre, formulario de la propuesta y si hay jh.
	OriginName, OriginHref string
	Jh                     bool
	// PushCommand es la orden que repite la subida en un proyecto que solo recibe.
	PushCommand string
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
