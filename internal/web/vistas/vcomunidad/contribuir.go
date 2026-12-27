package vcomunidad

import (
	"jighub/internal/community"
	"jighub/internal/onboarding"
	"jighub/internal/web/vistas/vbase"
	"time"
)

// ContribInfo es lo que el proyecto publicó sobre cómo contribuir, leído de la punta del tronco.
type ContribInfo struct {
	Guide    *vbase.GuideVM
	Conduct  string // enlace al código de conducta, si hay
	Security string // enlace a la política de seguridad, si hay
	Support  string // enlace a «dónde pedir ayuda» (SUPPORT.md), si hay
}

// ContribItem es una línea de las listas de «Primeras contribuciones».
type ContribItem struct {
	Title    string
	Href     string
	Ref      string // #7
	Who      string
	WhoAgent bool
	At       time.Time
	Comments int
}

// ContribVM es la página «Cómo contribuir» de un proyecto.
type ContribVM struct {
	vbase.Page
	Base       string
	Role       string // anonimo | cuenta | miembro | agente | sinpermiso
	CanPropose bool
	Info       ContribInfo
	Templates  []community.ProposalTemplate // las plantillas de propuesta del proyecto
	// PathsPending: el índice de rutas no llega a la punta, así que no encontrar una guía no dice que no la haya.
	PathsPending bool
	API          string // dirección de la API de propuestas de este proyecto
	Curl         string
	TokenHref    string // crea un token de propuesta con los permisos ya marcados
	Quotas       community.Quotas
	MyQuota      bool // Quotas es el cupo de quien mira
	Level        string
	Rep          community.Rep
	Starters     []ContribItem
	StartersAll  string
	StartersN    int
	StartersTag  string // la etiqueta de la lista: la de agentes si quien mira es un agente
	AgentReadyN  int    // abiertas «apto para agentes», cuando la lista es la de personas
	AgentReady   string // dónde verlas
	Open         []ContribItem
	OpenN        int
	// No se pudieron leer: una lista vacía no dice que no haya.
	StartersUnread bool
	OpenUnread     bool
	OriginName     string
	OriginHref     string
	// OtherMachine son `jig login` y `jig clone` en la instalación propia con jigd expuesto; en la nube los da «Primeros pasos».
	OtherMachine []onboarding.Step
	CanDerive    bool // el servidor le dejaría derivar el proyecto (sin cuenta, tras entrar)
	// NeedsFork: quien mira no tiene rol y sin cuenta tampoco se clona, así que jig no le da nada de aquí: va derivando.
	// CloneOpen: el proyecto se clona sin cuenta.
	NeedsFork, CloneOpen bool
	// FromFolder son las órdenes para proponer desde una carpeta de jig; vacío si la instalación no reparte jh.
	FromFolder []onboarding.Step
	// AsksHelp: el proyecto marcó que busca ayuda (ofrecimientos.go). ManagesHelp: quien mira puede marcarlo.
	AsksHelp    bool
	ManagesHelp bool
}
