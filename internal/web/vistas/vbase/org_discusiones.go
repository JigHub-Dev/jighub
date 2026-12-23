package vbase

import (
	"time"
)

// OrgDiscussionsVM es lo que la página de una organización enseña de sus discusiones.
type OrgDiscussionsVM struct {
	Href        string // /orgs/{org}/discusiones
	Project     string // org/proyecto de donde salen
	ProjectHref string
	Rows        []OrgDiscussionRow // fijadas y anuncios recientes
}

// OrgDiscussionRow es una discusión fijada o un anuncio.
type OrgDiscussionRow struct {
	Title    string
	Href     string
	Category string
	Pinned   bool
	At       time.Time
}

// OrgDiscChoiceVM es la elección del proyecto de origen, en la presentación de la organización.
type OrgDiscChoiceVM struct {
	Action  string
	Current string // id del elegido; vacío si ninguno
	Options []PinOption
}
