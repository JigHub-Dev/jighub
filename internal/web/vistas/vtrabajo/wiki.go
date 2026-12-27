package vtrabajo

import (
	"github.com/google/uuid"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/wiki"
)

type WikiIndexVM struct {
	Page            vbase.Page
	Base            string
	Pages           []wiki.Item
	Hits            []wiki.Hit
	Query           string
	Access          wiki.Access
	Why             string // por qué quien mira, con cuenta, no edita
	MaintainersOnly bool
	Suggest         bool // puede sugerir
	SuggestionsOn   bool
	OpenSuggestions int    // las abiertas que puede ver
	Feed            string // canal de cambios para el autodescubrimiento; vacío si no lo hay (wiki_feed.go)
}

type WikiShowVM struct {
	Page     vbase.Page
	Base     string
	Doc      wiki.Page
	HTML     string
	Index    []WikiHeading // solo en páginas con varios apartados
	Menu     WikiExtra     // la «Barra lateral» y el «Pie de página» de la wiki (wiki_menu.go)
	Footer   WikiExtra
	Access   wiki.Access
	LoggedIn bool
	Suggest  bool // puede sugerir un cambio
	Saved    bool // quien mira la tiene guardada para después (para_despues.go)
}

type WikiMissingVM struct {
	Page    vbase.Page
	Base    string
	NewHref string
}

type WikiEditVM struct {
	Page   vbase.Page
	Base   string
	Slug   string // vacía: página nueva
	Action string
	Title  string
	Body   string
	Note   string
	PageID uuid.UUID // la página que se edita; la dirección puede pasar a ser de otra
	Rev    int32     // versión de la que se partió
	// TitleBase es el título que la persona vio al abrir o en el último choque: si no lo tocó, no lo está cambiando.
	TitleBase string
	Problem   string
	Preview   string
	// Si otra persona guardó entretanto: la versión vigente y lo que va de ella a lo escrito.
	Theirs *wiki.Page
	// Reviewed es la versión ajena que la casilla daba por revisada: una vista previa no la desmarca.
	Reviewed int32
	Lines    []vbase.DiffLine
	Added    int
	Removed  int
}

type WikiHistoryVM struct {
	Page     vbase.Page
	Base     string
	Doc      wiki.Page
	Versions []wiki.Version
	Next     int32
	Access   wiki.Access
	LoggedIn bool
}

type WikiVersionVM struct {
	Page    vbase.Page
	Base    string
	Doc     wiki.Page
	Version wiki.Version
	HTML    string
	Access  wiki.Access
}

type WikiCompareVM struct {
	Page     vbase.Page
	Base     string
	Doc      wiki.Page
	From, To wiki.Version
	Lines    []vbase.DiffLine
	Added    int
	Removed  int
	Missing  bool // alguna de las dos ya no conserva su texto
}

type WikiImageRow struct {
	wiki.Image
	Src     string
	Snippet string // lo que se pega en una página
	Delete  bool
	Hide    bool // quien modera la puede ocultar
	Report  bool
}

type WikiImagesVM struct {
	Page   vbase.Page
	Base   string
	Images []WikiImageRow
	Hidden []wiki.HiddenImageInfo // solo para quien modera
	Upload bool
}
