package ui

import (
	"encoding/json"
	"strings"

	"github.com/a-h/templ"
)

// NavItem es un destino de la navegación.
type NavItem struct {
	Key   string
	Label string
	Icon  string
	Href  string
	Badge string // cola de moderación pendiente (solo quien modera)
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
	it := func(key, label, icon, path string) NavItem {
		return NavItem{Key: key, Label: label, Icon: icon, Href: base + path}
	}
	return []NavSection{
		{NavItem: NavItem{Key: "inicio", Label: "Inicio", Icon: "book-open", Href: base + "/"}},
		{NavItem: NavItem{Key: "codigo", Label: "Código", Icon: "code", Href: base + "/arbol/"}},
		{NavItem: it("tronco", "Tronco", "tronco", "/tronco"), Sub: []NavItem{
			it("tronco", "Cambios", "tronco", "/tronco"),
			it("troncos", "Troncos", "list-tree", "/troncos"),
			it("versiones", "Versiones", "tag", "/versiones"),
			it("cola", "Cola", "git-merge", "/cola"),
			it("verificacion", "Verificación", "verde", "/verificacion"),
			it("incidentes", "Incidentes", "triangle-alert", "/incidentes"),
		}},
		{NavItem: it("issues", "Issues", "circle-dot", "/issues"), Sub: []NavItem{
			it("issues", "Lista", "list", "/issues"),
			it("tablero", "Tablero", "list-tree", "/issues/tablero"),
			it("hitos", "Hitos", "tag", "/hitos"),
			it("etiquetas", "Etiquetas", "tag", "/etiquetas"),
		}},
		{NavItem: it("propuestas", "Propuestas", "git-compare", "/propuestas"), Sub: []NavItem{
			it("propuestas", "Propuestas", "git-compare", "/propuestas"),
			it("aprobaciones", "Aprobaciones", "shield-check", "/aprobaciones"),
		}},
		{NavItem: it("enjambre", "Enjambre", "enjambre", "/enjambre"), Sub: []NavItem{
			it("enjambre", "Ahora", "enjambre", "/enjambre"),
			it("estadisticas", "Estadísticas", "chart-column", "/estadisticas"),
		}},
		{NavItem: it("comunidad", "Comunidad", "users", "/comunidad"), Sub: []NavItem{
			it("comunidad", "Portada", "users", "/comunidad"),
			it("discusiones", "Discusiones", "messages-square", "/discusiones"),
		}},
	}
}

func (p *ProjectNav) settingsItem() NavItem {
	return NavItem{Key: "ajustes", Label: "Ajustes", Icon: "ajustes", Href: p.Base + "/ajustes"}
}

// PersonalNav es lo de quien mira.
func PersonalNav() []NavItem {
	return []NavItem{
		{Key: "inicio", Label: "Inicio", Icon: "search", Href: "/"},
		{Key: "para-mirar", Label: "Para mirar", Icon: "eye", Href: "/para-mirar"},
		{Key: "mis-issues", Label: "Mis issues", Icon: "circle-dot", Href: "/issues"},
		{Key: "avisos", Label: "Avisos", Icon: "bell", Href: "/avisos"},
		{Key: "actividad", Label: "Actividad", Icon: "activity", Href: "/actividad"},
	}
}

// ExploreNav son los destinos para moverse entre proyectos.
func ExploreNav() []NavItem {
	return []NavItem{
		{Key: "proyectos", Label: "Proyectos", Icon: "folders", Href: RutaProyectos},
		{Key: "tableros", Label: "Tableros", Icon: "columns-2", Href: "/tableros"},
		{Key: "orgs", Label: "Organizaciones", Icon: "users", Href: "/orgs"},
	}
}

// accountNav son los destinos del menú de la cuenta; la moderación y la administración de la instalación, solo para quien la administra.
func accountNav(p ShellProps) []NavItem {
	out := []NavItem{
		{Key: "ajustes-cuenta", Label: "Ajustes de la cuenta", Icon: "sliders-horizontal", Href: "/ajustes/perfil"},
		{Key: "ayuda", Label: "Ayuda", Icon: "circle-help", Href: "/ayuda"},
	}
	if p.Admin {
		out = append(out,
			NavItem{Key: "moderacion", Label: "Moderación", Icon: "flag", Href: "/moderacion", Badge: Tally(p.ModBadge)},
			NavItem{Key: "admin", Label: "Administración", Icon: "ajustes", Href: "/admin"})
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
	var labels []string
	for _, s := range p.Project.Sections {
		for _, sub := range s.Sub {
			if sub.Key == p.Active {
				c.section, c.sub = s.Key, sub.Key
				labels = append(labels, s.Label, sub.Label)
			}
		}
		if c.section == "" && s.Key == p.Active {
			c.section = s.Key
			labels = append(labels, s.Label)
		}
	}
	if p.Active == "ajustes" {
		c.section = "ajustes"
		labels = append(labels, "Ajustes")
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
	case c.sub != "":
		c.secValue, c.subValue = "true", "page"
	default:
		c.secValue = "page"
	}
	return c
}

func containsFold(list []string, s string) bool {
	for _, l := range list {
		if strings.EqualFold(l, s) {
			return true
		}
	}
	return false
}

func isPersonalTab(key string) bool {
	for _, l := range [][]NavItem{PersonalNav(), ExploreNav()} {
		for _, it := range l {
			if it.Key == key {
				return true
			}
		}
	}
	return false
}

// destination es una opción «Ir a» de la paleta ⌘K; los nombres cortos son el contrato con la isla (islands/paleta.jsx).
type destination struct {
	T string `json:"t"`
	S string `json:"s,omitempty"`
	H string `json:"h"`
	I string `json:"i"`
}

// destinations es, en JSON, todo lo que la cabecera alcanza, para que ⌘K también lo ofrezca.
func destinations(p ShellProps) string {
	var out []destination
	seen := map[string]bool{}
	add := func(group string, items ...NavItem) {
		for _, it := range items {
			if !seen[it.Href] {
				seen[it.Href] = true
				out = append(out, destination{T: it.Label, S: group, H: it.Href, I: it.Icon})
			}
		}
	}
	if pr := p.Project; pr != nil {
		name := strings.TrimPrefix(pr.Base, "/")
		for _, s := range pr.Sections {
			add(name, s.NavItem)
			for _, sub := range s.Sub {
				if sub.Href == s.Href {
					continue
				}
				add(name+" · "+s.Label, sub)
			}
		}
		if pr.Settings {
			add(name, pr.settingsItem())
		}
	}
	if p.User != nil {
		add("Personal", PersonalNav()...)
	}
	add("Navegar", ExploreNav()...)
	add("Cuenta", accountNav(p)...)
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

func accountLabel(p ShellProps) string {
	s := "Cuenta de " + p.User.Name
	if p.ModBadge > 0 {
		s += ", " + Tally(p.ModBadge) + " reportes por moderar"
	}
	return s
}
