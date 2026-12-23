package vcomunidad

import (
	"jighub/internal/web/vistas/vbase"
	"net/url"
	"time"
)

// ActivityItemVM es un renglón de Actividad.
type ActivityItemVM struct {
	Kind     string       // trabajo | proyecto | destacó | estrellas | hecho | anuncio | version
	Fact     vbase.FactVM // lo hecho fuera del código (Kind «hecho»)
	Project  string
	Href     string
	Task     string
	Motive   string
	Lands    int
	Kept     int
	Reverted int
	Agents   []string
	At       time.Time
	TxHref   string
	Via      string // «seguidos», «observados» o «ambos»
	Stars    int
	Who      string
	WhoName  string
	Desc     string
	Topic    string // proyecto nuevo de un tema seguido
	Title    string // título del anuncio de una organización seguida o de la versión
	Tag      string // versión publicada
	Pre      bool   // la versión es preliminar
}

// ActivityAccountVM es una cuenta seguida, para el filtro.
type ActivityAccountVM struct {
	Handle string
	Label  string
	Chosen bool
}

// ActivityVM es el dato de la página Actividad.
type ActivityVM struct {
	vbase.Page
	Source   string // "" | seguidos | observados
	Who      string
	Kind     string
	Only     string // clase de renglón (community.ActivityType)
	Accounts []ActivityAccountVM
	Items    []ActivityItemVM
	Next     string // enlace a «Más antiguas»
	First    string // enlace a «Lo más reciente» (en páginas posteriores)
	NFollow  int
	NWatch   int
	Filtered bool
	Window   int
}

// activityHref arma un enlace de Actividad con los filtros de la página y, si lo hay, el punto desde el que seguir.
func ActivityHref(vm ActivityVM, before string) string {
	q := url.Values{}
	if vm.Source != "" {
		q.Set("fuente", vm.Source)
	}
	if vm.Who != "" {
		q.Set("quien", vm.Who)
	}
	if vm.Kind != "" {
		q.Set("tipo", vm.Kind)
	}
	if vm.Only != "" {
		q.Set("que", vm.Only)
	}
	if before != "" {
		q.Set("antes", before)
	}
	if len(q) == 0 {
		return "/actividad"
	}
	return "/actividad?" + q.Encode()
}
