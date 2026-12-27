package ui

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"jighub/internal/idioma"
	"jighub/internal/textos"

	"github.com/a-h/templ"
)

// NavItem es un destino de la navegación.
type NavItem struct {
	Key   string
	Label idioma.Texto
	Icon  string
	Href  string
	Badge string // cola de moderación pendiente (solo quien modera)
	// Items son las páginas que un apartado junta: salen en una tercera línea cuando se está en una de ellas.
	Items []NavItem
}

// NavSection es una pestaña de proyecto y, si lo tiene, su segundo nivel.
type NavSection struct {
	NavItem
	Sub []NavItem
}

// ProjectNav es el proyecto en el que se está.
type ProjectNav struct {
	Owner    string // nombre visible de quien lo tiene
	OwnerRef string // segmento de URL
	Name     string
	Base     string
	Sections []NavSection
	Settings bool              // quien mira puede entrar en Ajustes
	Data     map[string]string // dato vivo por Key (punta, abiertos, agentes, verde)
}

// CodeFirst quita Inicio de las pestañas de un proyecto sin README: Código queda primera y apunta a la raíz.
func CodeFirst(sections []NavSection) []NavSection {
	if len(sections) < 2 || sections[0].Key != "inicio" || sections[1].Key != "codigo" {
		return sections
	}
	root := sections[0].Href
	sections = sections[1:]
	sections[0].Href = root
	return sections
}

// ProjectSections son las pestañas de un proyecto cuya raíz es base.
func ProjectSections(base string) []NavSection {
	base = strings.TrimRight(base, "/")
	it := func(key string, label idioma.Texto, icon, path string) NavItem {
		return NavItem{Key: key, Label: label, Icon: icon, Href: base + path}
	}
	return []NavSection{
		{NavItem: NavItem{Key: "inicio", Label: textos.ComunInicio, Icon: "book-open", Href: base + "/"}},
		{NavItem: NavItem{Key: "codigo", Label: textos.ComunCodigo, Icon: "code", Href: base + "/arbol/"}},
		{NavItem: it("tronco", textos.ComunTronco, "tronco", "/tronco"), Sub: []NavItem{
			it("tronco", textos.BarraCambios, "tronco", "/tronco"),
			it("troncos", textos.BarraTroncos, "list-tree", "/troncos"),
			it("versiones", textos.BarraVersiones, "tag", "/versiones"),
			it("paquetes", textos.BarraPaquetes, "folder", "/paquetes"),
			it("cola", textos.BarraCola, "git-merge", "/cola"),
			it("entornos", textos.BarraEntornos, "globe", "/entornos"),
			{Key: "pruebas", Label: textos.BarraPruebas, Icon: "verde", Href: base + "/verificacion", Items: []NavItem{
				it("verificacion", textos.BarraVerificacion, "verde", "/verificacion"),
				it("incidentes", textos.BarraIncidentes, "triangle-alert", "/incidentes"),
				it("tareas", textos.BarraTareas, "clock", "/tareas"),
			}},
		}},
		{NavItem: it("issues", textos.BarraIssues, "circle-dot", "/issues"), Sub: []NavItem{
			it("issues", textos.BarraLista, "list", "/issues"),
			it("tablero", textos.BarraTablero, "list-tree", "/issues/tablero"),
			it("filtros", textos.BarraFiltros, "funnel", "/filtros"),
			it("hitos", textos.BarraHitos, "tag", "/hitos"),
			it("hoja-de-ruta", textos.BarraHojaDeRuta, "clock", "/hoja-de-ruta"),
			it("etiquetas", textos.ComunEtiquetas, "tag", "/etiquetas"),
		}},
		{NavItem: it("propuestas", textos.BarraPropuestas, "git-compare", "/propuestas"), Sub: []NavItem{
			it("propuestas", textos.BarraPropuestas, "git-compare", "/propuestas"),
			it("aprobaciones", textos.BarraAprobaciones, "shield-check", "/aprobaciones"),
		}},
		{NavItem: it("enjambre", textos.BarraEnjambre, "enjambre", "/enjambre"), Sub: []NavItem{
			it("enjambre", textos.BarraAhora, "enjambre", "/enjambre"),
			it("estadisticas", textos.BarraEstadisticas, "chart-column", "/estadisticas"),
		}},
		{NavItem: it("comunidad", textos.BarraComunidad, "users", "/comunidad"), Sub: []NavItem{
			it("comunidad", textos.BarraPortada, "users", "/comunidad"),
			it("discusiones", textos.BarraDiscusiones, "messages-square", "/discusiones"),
		}},
		// Sin contador ni marca: la pestaña no dice si hay algo que mirar. «Claves» la añade quien puede verla.
		{NavItem: it("seguridad", textos.BarraSeguridad, "shield-check", "/dependencias"), Sub: []NavItem{
			it("dependencias", textos.BarraDependencias, "shield-check", "/dependencias"),
			it("reportes-de-seguridad", textos.BarraReportes, "shield-check", "/reportes-de-seguridad"),
		}},
	}
}

// WithoutSections quita las pestañas de las secciones apagadas del proyecto. Las etiquetas también son de las propuestas:
// sin issues pasan allí.
func WithoutSections(sections []NavSection, issuesOff, discussionsOff bool) []NavSection {
	out := make([]NavSection, 0, len(sections))
	var labels []NavItem
	for _, s := range sections {
		switch {
		case s.Key == "issues" && issuesOff:
			for _, sub := range s.Sub {
				if sub.Key == "etiquetas" {
					labels = append(labels, sub)
				}
			}
			continue
		case s.Key == "comunidad" && discussionsOff:
			var sub []NavItem
			for _, it := range s.Sub {
				if it.Key != "discusiones" {
					sub = append(sub, it)
				}
			}
			s.Sub = sub
		}
		out = append(out, s)
	}
	for i := range out {
		if out[i].Key == "propuestas" {
			out[i].Sub = append(out[i].Sub, labels...)
		}
	}
	return out
}

func hasSection(sections []NavSection, key string) bool {
	for _, s := range sections {
		if s.Key == key {
			return true
		}
	}
	return false
}

func (p *ProjectNav) settingsItem() NavItem {
	return NavItem{Key: "ajustes", Label: textos.ComunAjustes, Icon: "ajustes", Href: p.Base + "/ajustes"}
}

// PersonalNav es lo de quien mira.
func PersonalNav() []NavItem {
	return []NavItem{
		{Key: "inicio", Label: textos.ComunInicio, Icon: "inbox", Href: "/"},
		{Key: "avisos", Label: textos.BarraAvisos, Icon: "bell", Href: "/avisos"},
	}
}

// searchNav son las listas completas: no están en el menú, se llega desde Inicio y desde el buscador.
func searchNav() []NavItem {
	return []NavItem{
		{Key: "mis-issues", Label: textos.BarraMisIssues, Icon: "circle-dot", Href: "/issues"},
		{Key: "mis-propuestas", Label: textos.BarraPropuestas, Icon: "git-compare", Href: "/propuestas"},
	}
}

// ExploreNav son los destinos para moverse entre proyectos.
func ExploreNav() []NavItem {
	return []NavItem{
		{Key: "proyectos", Label: textos.ComunProyectos, Icon: "folders", Href: RutaProyectos},
		{Key: "orgs", Label: textos.ComunOrganizaciones, Icon: "users", Href: "/orgs"},
	}
}

// ofrece deja solo los destinos que quien mira puede abrir (ShellProps.Cerrado).
func (p ShellProps) ofrece(items []NavItem) []NavItem {
	if p.Cerrado == nil {
		return items
	}
	return slices.DeleteFunc(items, func(it NavItem) bool { return p.Cerrado(it.Href) })
}

// accountNav son los destinos del menú de la cuenta; la moderación y la administración de la instalación, solo para quien la administra.
func accountNav(p ShellProps) []NavItem {
	out := []NavItem{
		{Key: "ajustes-cuenta", Label: textos.BarraAjustesCuenta, Icon: "sliders-horizontal", Href: "/ajustes/perfil"},
		{Key: "ayuda", Label: textos.ComunAyuda, Icon: "circle-help", Href: "/ayuda"},
	}
	if p.News {
		out = append(out, NavItem{Key: "novedades", Label: textos.BarraNovedades, Icon: "circle-dot", Href: "/ayuda/novedades"})
	}
	if p.Admin {
		out = append(out,
			NavItem{Key: "moderacion", Label: textos.BarraModeracion, Icon: "flag", Href: "/moderacion", Badge: Tally(p.ModBadge)},
			NavItem{Key: "admin", Label: textos.BarraAdministracion, Icon: "ajustes", Href: "/admin"})
	}
	return out
}

// TallyMax es lo más que se escribe en un contador de la cabecera; por encima, «99+».
const TallyMax = 99

// Tally escribe la cifra de un contador; vacío si no hay nada.
func Tally(n int) string {
	switch {
	case n <= 0:
		return ""
	case n > TallyMax:
		return itoa(TallyMax) + "+"
	}
	return itoa(n)
}

// navCurrent dice cuál pestaña y cuál apartado están abiertos. Solo un elemento de la cabecera lleva aria-current="page":
// el más hondo, salvo que las migas vayan más lejos (un cambio, un archivo); entonces lo lleva la última miga.
type navCurrent struct {
	section, sub string // Key de la pestaña y del apartado abiertos
	leaf         string // Key de la página abierta dentro de un apartado que junta varias
	secValue     string // aria-current de la pestaña
	subValue     string // aria-current del apartado
	tail         []Crumb
}

func currentNav(p ShellProps) navCurrent {
	var c navCurrent
	if p.Project == nil {
		c.section = p.Active
		c.tail = p.Crumbs
		if len(c.tail) <= 1 && isPersonalTab(p.Active) {
			c.tail = nil
		}
		c.secValue = "page"
		if len(c.tail) > 0 {
			c.secValue = "true"
		}
		return c
	}
	// La wiki no tiene pestaña: se lee en la portada. Su clave sigue siendo "wiki" para los avisos de la sección.
	if p.Active == "wiki" {
		p.Active = "inicio"
	}
	var labels []idioma.Texto
	for _, s := range p.Project.Sections {
		for _, sub := range s.Sub {
			if sub.Key == p.Active {
				c.section, c.sub = s.Key, sub.Key
				labels = append(labels, s.Label, sub.Label)
			}
			for _, it := range sub.Items {
				if it.Key == p.Active {
					c.section, c.sub, c.leaf = s.Key, sub.Key, it.Key
					labels = append(labels, s.Label, sub.Label, it.Label)
				}
			}
		}
		if c.section == "" && s.Key == p.Active {
			c.section = s.Key
			labels = append(labels, s.Label)
		}
	}
	if p.Active == "ajustes" {
		c.section = "ajustes"
		labels = append(labels, textos.ComunAjustes)
	}
	if len(p.Crumbs) > 1 {
		for _, cr := range p.Crumbs[1:] {
			if len(c.tail) == 0 && containsFold(labels, cr.Label) {
				continue
			}
			c.tail = append(c.tail, cr)
		}
	}
	switch {
	case len(c.tail) > 0:
		c.secValue, c.subValue = "true", "true"
	case c.leaf != "":
		c.secValue, c.subValue = "true", "true"
	case c.sub != "":
		c.secValue, c.subValue = "true", "page"
	default:
		c.secValue = "page"
	}
	return c
}

// pageOr es el aria-current de la página abierta de un apartado: «page», salvo que las migas vayan más lejos.
func pageOr(c navCurrent) string {
	if len(c.tail) > 0 {
		return "true"
	}
	return "page"
}

// containsFold mira si alguna etiqueta dice s en cualquiera de los dos idiomas: las migas de una zona sin convertir siguen en
// español.
func containsFold(list []idioma.Texto, s string) bool {
	for _, l := range list {
		if l.Dice(s) {
			return true
		}
	}
	return false
}

func isPersonalTab(key string) bool {
	for _, l := range [][]NavItem{PersonalNav(), ExploreNav(), searchNav()} {
		for _, it := range l {
			if it.Key == key {
				return true
			}
		}
	}
	return false
}

// NavLabels son los nombres de todo lo que la cabecera alcanza, y de sus grupos: ⌘K los busca también en el otro idioma
// (internal/web/paleta_menus.go). Son nombres, no permisos: qué se ofrece lo decide cada página.
func NavLabels() []idioma.Texto {
	out := []idioma.Texto{textos.ComunAjustes, textos.BarraAutomatizaciones, textos.BarraIssuesRepetidos, textos.BarraImportarIssues,
		textos.BarraExportarIssues, textos.BarraPersonal, textos.BarraNavegar, textos.BarraCuenta}
	add := func(items ...NavItem) {
		for _, it := range items {
			out = append(out, it.Label)
		}
	}
	for _, s := range ProjectSections("") {
		add(s.NavItem)
		for _, sub := range s.Sub {
			add(sub)
			add(sub.Items...)
		}
	}
	add(PersonalNav()...)
	add(searchNav()...)
	add(ExploreNav()...)
	add(accountNav(ShellProps{Admin: true, News: true})...)
	return out
}

// destination es una opción «Ir a» de la paleta ⌘K; los nombres cortos son el contrato con la isla (islands/paleta.jsx).
type destination struct {
	T string `json:"t"`
	S string `json:"s,omitempty"`
	H string `json:"h"`
	I string `json:"i"`
}

// destinations es, en JSON, todo lo que la cabecera alcanza, para que ⌘K también lo ofrezca.
func destinations(ctx context.Context, p ShellProps) string {
	var out []destination
	seen := map[string]bool{}
	add := func(group string, items ...NavItem) {
		for _, it := range items {
			label := it.Label.T(ctx)
			if k := it.Href + "|" + label; !seen[k] && (p.Cerrado == nil || !p.Cerrado(it.Href)) {
				seen[k] = true
				out = append(out, destination{T: label, S: group, H: it.Href, I: it.Icon})
			}
		}
	}
	if pr := p.Project; pr != nil {
		name := strings.TrimPrefix(pr.Base, "/")
		for _, s := range pr.Sections {
			// «Seguridad» no es una página: ⌘K ofrece las suyas por su nombre.
			own := s.Key != "seguridad"
			if own {
				add(name, s.NavItem)
			}
			for _, sub := range s.Sub {
				if sub.Href != s.Href || !own {
					add(name+" · "+s.Label.T(ctx), sub)
				}
				add(name+" · "+s.Label.T(ctx)+" · "+sub.Label.T(ctx), sub.Items...)
			}
		}
		if pr.Settings {
			add(name, pr.settingsItem())
			// No tienen pestaña a la vista desde donde se busca: ⌘K las lleva por su nombre.
			add(name+" · "+textos.ComunAjustes.T(ctx), NavItem{Label: textos.BarraAutomatizaciones, Icon: "ajustes", Href: pr.Base + "/ajustes/automatizaciones"})
			if hasSection(pr.Sections, "issues") {
				add(name+" · "+textos.BarraIssues.T(ctx),
					NavItem{Label: textos.BarraIssuesRepetidos, Icon: "circle-dot", Href: pr.Base + "/ajustes/issues-repetidos"},
					NavItem{Label: textos.BarraImportarIssues, Icon: "circle-dot", Href: pr.Base + "/issues/importar"},
					NavItem{Label: textos.BarraExportarIssues, Icon: "circle-dot", Href: pr.Base + "/issues/exportar"})
			}
		}
	}
	if p.User != nil {
		add(textos.BarraPersonal.T(ctx), append(PersonalNav(), searchNav()...)...)
	}
	add(textos.BarraNavegar.T(ctx), ExploreNav()...)
	add(textos.BarraCuenta.T(ctx), accountNav(p)...)
	b, _ := json.Marshal(out)
	return string(b)
}

func currentAttrs(on bool, value string) templ.Attributes {
	if !on || value == "" {
		return nil
	}
	return templ.Attributes{"aria-current": value}
}

// paletteProject es el proyecto en el que la paleta busca primero; "" fuera de uno.
func paletteProject(p ShellProps) string {
	if p.Project == nil {
		return ""
	}
	return p.Project.Base
}

// paletteUser separa por cuenta lo «reciente» que la paleta guarda en el navegador.
func paletteUser(p ShellProps) string {
	if p.User == nil {
		return ""
	}
	return p.User.Handle
}

func paletteSearch(p ShellProps) string {
	if p.Project == nil {
		return "/buscar"
	}
	return p.Project.Base + "/buscar"
}

func accountLabel(ctx context.Context, p ShellProps) string {
	s := textos.BarraCuentaDe.T(ctx, p.User.Name)
	if p.ModBadge > 0 {
		s += textos.BarraReportesPorModerar.T(ctx, Tally(p.ModBadge))
	}
	if p.News {
		s += textos.BarraHayNovedades.T(ctx)
	}
	return s
}

// lenguas son los idiomas del selector; cada uno se nombra en el suyo.
var lenguas = []struct {
	lengua idioma.Lengua
	nombre string
}{{idioma.EN, "English"}, {idioma.ES, "Español"}} // idioma: no

func pulsado(si bool) string {
	if si {
		return "true"
	}
	return "false"
}
