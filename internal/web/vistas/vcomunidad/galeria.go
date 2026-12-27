package vcomunidad

import (
	"context"
	"github.com/a-h/templ"
	"jighub/internal/community"
	"jighub/internal/textos"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
	"net/url"
	"strconv"
)

// GalleryVM es el dato del inicio.
type GalleryVM struct {
	vbase.Page
	Text   string
	Topic  string
	Sort   string
	Topics []string
	// «Seguir este tema» (temas.go): solo con sesión y con un tema elegido
	CanFollowTopic, FollowsTopic bool
	All                          string // dirección de la galería sin filtros
	Cards                        []community.GalleryCard
	Covers                       []string // imagen de cada tarjeta, en el mismo orden; vacío: portada generada
	People                       []vbase.PersonRef
	Orgs                         []vbase.PersonRef
	Total                        int
	Visitor                      bool
	Invited                      int // invitaciones que la persona tiene por contestar (la nube)
	Prev                         string
	Next                         string
	First                        string // puesto solo si la página pedida queda después de la última: la primera de la misma vista
	Saved                        vbase.SavedSearchesVM
}

// galleryHref es el inicio con esos filtros; los valores por defecto no se escriben.
func GalleryHref(topic, sort string, page int) string {
	v := url.Values{}
	if topic != "" {
		v.Set("tema", topic)
	}
	if sort == community.SortNew || sort == community.SortWeek {
		v.Set("orden", sort)
	}
	if page > 1 {
		v.Set("pagina", strconv.Itoa(page))
	}
	if len(v) == 0 {
		return "/"
	}
	return "/?" + v.Encode()
}

// actualEn marca el filtro puesto.
func actualEn(puesto bool) templ.Attributes {
	if puesto {
		return templ.Attributes{"aria-current": "page"}
	}
	return nil
}

func gallerySortItems(ctx context.Context, vm GalleryVM) []ui.TabItem {
	moving := GalleryHref(vm.Topic, community.SortMoving, 1)
	if moving == "/" && vm.Visitor {
		moving = vbase.GalleryAll // vm.All lleva el orden puesto: aquí hace falta el otro
	}
	return []ui.TabItem{
		{Key: community.SortMoving, Label: textos.ComunidadGenteOrdenMovimiento.T(ctx), Href: moving},
		{Key: community.SortNew, Label: textos.ComunidadGenteOrdenNuevos.T(ctx), Href: GalleryHref(vm.Topic, community.SortNew, 1)},
		{Key: community.SortWeek, Label: textos.ComunidadGenteOrdenSemana.T(ctx), Href: GalleryHref(vm.Topic, community.SortWeek, 1)},
	}
}
