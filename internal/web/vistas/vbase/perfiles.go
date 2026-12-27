package vbase

import (
	"jighub/internal/community"
	"jighub/internal/store"
	"time"
)

// PersonRef es una persona o un agente en una lista (seguidores, miembros, agentes de una organización).
type PersonRef struct {
	Handle      string
	DisplayName string
	Kind        string // person | agent
	Href        string
	Note        string
	Status      StatusVM // estado de la cuenta, si lo puso (personas y agentes)
}

// ResponsibleVM es a nombre de quién actúa un agente.
type ResponsibleVM struct {
	Name   string
	Href   string
	Kind   string // person | org
	Handle string
}

// WorkVM es un trabajo reciente: los lands de una tarea de un proyecto, agrupados.
type WorkVM struct {
	Project  string
	Href     string
	Task     string
	Motive   string
	Lands    int
	Kept     int
	Reverted int
	At       time.Time
	Agents   []string
	TxHref   string
}

// UseVM es un proyecto donde trabaja la cuenta.
type UseVM struct {
	Title string
	Href  string
	Lands int
	Kept  int
	At    time.Time
}

// PublicProfileVM es el dato del perfil de una persona o de un agente.
type PublicProfileVM struct {
	Page
	Who         store.User
	IsAgent     bool
	Self        bool
	CanManage   bool // el responsable o quien administra: ajustes del perfil
	OrgBound    bool // para quien lo administra: el agente responde por una organización privada y no puede tener perfil público
	Responsible *ResponsibleVM
	Tab         string

	// Hechos públicos
	Stats     community.PersonStats
	GreenPct  int
	HasGreen  bool
	Merged    int // propuestas unidas, solo de proyectos que quien mira puede ver
	Models    []community.ModelUse
	Declared  string
	Projects  []UseVM
	Work      []WorkVM
	Agents    []PersonRef
	Orgs      []PersonRef
	ProjectsN int

	// Social
	Followers   int
	Following   int
	Follows     bool // quien mira ya la sigue
	FollowsMe   bool // esa cuenta sigue a quien mira
	CanFollow   bool
	BlockedByMe bool
	CanBlock    bool
	// No se pudo leer si la sigue o si la bloqueó: no se ofrece el botón que daría por hecho un «no».
	FollowUnread, BlockUnread bool
	Starred                   []CardVM
	StarText                  string // lo que se busca entre los destacados
	StarPrev                  string
	StarNext                  string
	People                    []PersonRef   // pestaña de seguidores o seguidos
	Topics                    []string      // temas seguidos: solo se cargan para su dueño
	AgentFilter               AgentFilterVM // chip «Ocultar agentes» en esas pestañas (agentes_filtro.go)

	PhotoHash      string
	CanUploadPhoto bool   // JIGHUB_FOTO_SUBIDA
	HasDesign      bool   // tiene un diseño propio publicado (diseno.go)
	Joined         string // «diciembre de 2026»
	EditHref       string // dónde se edita; vacío si quien mira no puede
	Cal            *CalendarVM
	ProjectCards   []CardVM
	StarsCount     int
	Todo           []TodoVM // lo que le falta a la cuenta propia

	Intro   ProfileIntroVM // README y fijados
	Sponsor *SponsorBoxVM  // botón y lista de patrocinio simulado (patrocinio.go)
	Logros  []LogroVM      // insignias de logros (logros.go)
	Credits []CreditLine   // ayuda reconocida a mano (reconocidas.go)

	// Perfil completo (perfil_completo.go)
	Status   StatusVM
	Links    []LinkVM
	Lists    []ListRowVM
	FeedHref string // feed Atom público; vacío si el perfil no es público

	// Interno: solo para la propia cuenta y quien administra.
	ShowRep bool
	Rep     community.Rep
	Quotas  community.Quotas
}

// OrgProfileVM es el perfil público de una organización.
type OrgProfileVM struct {
	Page
	// Lo que no se pudo leer: se dice, en vez de enseñarlo vacío.
	FollowUnread, ProjectsUnread, InfoUnread bool
	FollowersUnread, MembersUnread           bool
	FeedHref                                 string // canal de actividad pública (canales.go); vacío si no lo hay
	Org                                      store.Organization
	Projects                                 []CardVM
	Members                                  []PersonRef // personas y agentes de la organización, en una sola lista
	HasAgents                                bool        // hay algún agente que el filtro pueda ocultar
	Followers                                int
	Follows                                  bool
	LoggedIn                                 bool
	IsMember                                 bool
	Intro                                    ProfileIntroVM
	Links                                    []community.Link // enlaces de la organización, además de su sitio (org_pagina.go)
	Contact                                  community.OrgContact
	Verified                                 string         // dominio verificado que cubre el sitio
	Image                                    string         // dirección de su imagen; vacía, las iniciales (org_imagen.go)
	Search                                   OrgSearchVM    // buscar y ordenar entre sus proyectos
	Releases                                 []OrgReleaseVM // últimas versiones de sus proyectos
	ForMembers                               string         // HTML del texto que solo ven los miembros
	Listing                                  *OrgListingVM  // solo para miembros: si salen en la lista
	Topics                                   []string       // temas más repetidos en sus proyectos
	Languages                                []string       // lenguajes más repetidos en los proyectos que quien mira ve
	Preview                                  bool           // un miembro mirando la página como alguien de fuera
	PreviewHref                              string         // el enlace para hacerlo
	Lists                                    []ListRowVM    // listas de la organización (perfil_completo.go)
	ListsHref                                string         // gestionar las listas, para quien dirige la organización
	Collections                              []CollectionVM // colecciones que cura la organización (colecciones.go)
	Sponsor                                  *SponsorBoxVM  // botón y lista de patrocinio simulado (patrocinio.go)
	SponsorManage                            string         // enlace a gestionar la página, para quien administra
	AgentFilter                              AgentFilterVM  // chip «Ocultar agentes»: quita los agentes de la lista de miembros
	NewProjectHref                           string         // crear un proyecto aquí, para quien puede
	DesignHref                               string         // diseñar la página, para los dueños (diseno_org.go)
	DesignSee                                string         // volver al diseño propio, para quien eligió la página normal
	MoreProjects                             bool           // quien mira ve proyectos que el diseño no puede enseñar

	Discussions *OrgDiscussionsVM // nil si quien mira no ve discusiones aquí (org_discusiones.go)
	// AllDiscussions: algún proyecto que quien mira puede leer tiene las discusiones encendidas (org_discusiones_todas.go).
	AllDiscussions string
	Announcements  bool // quien mira la sigue y pidió el aviso de sus anuncios
}
