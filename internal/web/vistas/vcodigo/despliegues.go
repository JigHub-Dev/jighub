package vcodigo

import (
	"jighub/internal/deployments"
	"jighub/internal/web/vistas/vbase"
)

// DeployRow es un despliegue abierto con lo que puede hacer con él quien mira.
type DeployRow struct {
	Retreat *deployments.Retreat // lo que retiraría, si es anterior a lo puesto
	D       deployments.Deployment
	Approve bool // puede dar o negar el visto bueno
	Run     bool // puede decir que empezó o cómo terminó
	Cancel  bool
	Hold    *deployments.Hold // por qué todavía no puede empezar
	Skip    bool              // puede saltar la espera
	// NoApprover: por qué no queda nadie que pueda dar el visto bueno; vacío si queda.
	NoApprover string
}

// EnvCard es un entorno con lo que tiene y lo que quien mira puede hacer en él.
type EnvCard struct {
	S      deployments.EnvStatus
	Can    bool // puede desplegar aquí
	Unlock bool // puede quitar el bloqueo
	Open   []DeployRow
}

// DeployHistory es una página del historial.
type DeployHistory struct {
	Rows  []deployments.Deployment
	Next  string // identificador para ?antes=; vacío si no hay más
	Later bool   // se está viendo una página que no es la primera
	Path  string // página que pagina
}

// EnvOverviewVM es /entornos.
type EnvOverviewVM struct {
	vbase.Page
	Base      string
	Member    bool
	OrgHref   string // la vista de toda la organización, para quien es de ella
	Configure bool
	Guarded   bool // hay entornos con condiciones
	Tip       uint64
	Envs      []EnvCard
	History   DeployHistory
}

// EnvPageVM es la página de un entorno.
type EnvPageVM struct {
	vbase.Page
	Base          string
	Tip           uint64
	E             EnvCard
	Missing       []deployments.Change // lo que falta hasta la punta
	MissingTotal  int64
	FromPrev      []deployments.Change // lo que el anterior tiene y este no
	FromPrevTotal int64
	History       DeployHistory
	// Lo escrito en «Apuntar un despliegue».
	FormTx string
	Green  uint64 // último @N verificado; 0 si no hay o no se sabe
	Stats  deployments.Stats
	Badge  string // markdown de la insignia; vacío si el entorno no la publica
}

// EnvSettingsVM son los ajustes de entornos.
type EnvSettingsVM struct {
	vbase.ProjectSettingsVM
	Envs []deployments.Environment
}
