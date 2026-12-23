package vbase

import (
	"jighub/internal/community"
)

// SentRowVM es una cosa enviada.
type SentRowVM struct {
	Project, ProjectHref string
	Kind, Title, Href    string
	Ref, By              string
	Agent                bool // la mandó un agente, no quien mira
	Item                 community.SentItem
}

// SentGroupVM son las de un turno.
type SentGroupVM struct {
	Title, Icon string
	Rows        []SentRowVM
}

// SentVM es la página.
type SentVM struct {
	Page   Page
	Groups []SentGroupVM
}
