package vbase

import (
	"context"
	"jighub/internal/community"
	"jighub/internal/idioma"
	"jighub/internal/textos"
	"strings"
)

// CardVM es un proyecto en una lista: Explorar, una organización, las estrellas de una persona, los derivados.
type CardVM struct {
	Href        string
	Title       string // organización/proyecto (ui.FullName)
	Description string
	Topics      []string
	Stars       int
	Forks       int
	Watchers    int
	Agents      int // agentes con lands en las últimas 24 h
	Lands       int // lands que siguen, en la ventana
	Green       string
	GreenKind   string // ok | peligro | neutro
	Fork        bool
	Private     string // etiqueta de visibilidad si no es público
	Jig         string // nombre en jigd, solo si no es público
	Upstream    string // en la lista de derivados: cómo está respecto del original
	HelpWanted  int    // tareas para empezar libres; solo donde se pinta «Busca ayuda» (busca_ayuda.go)
}

// CFileVM es un archivo de comunidad para mostrar: presente (con enlace) o faltante (con su ayuda).
type CFileVM struct {
	Key     string
	Label   string
	Help    string
	Present bool
	Href    string // la página de comunidad que lo muestra
	Raw     string // el archivo en el código
	Path    string // su ruta en el tronco que lo tiene (el propio o el de `perfil`)

	// Archivo heredado del proyecto `perfil` de la organización (comunidad_estandares.go): de dónde viene; nunca se copia.
	Inherited bool
	From      string      // org/perfil
	FromHref  string      // la raíz de ese proyecto
	Src       *ProjectRef // ese proyecto
}

// OriginVM dice de dónde viene un derivado.
type OriginVM struct {
	Title string // organización/proyecto (ui.FullName)
	Href  string
	Tx    int64
	// CompareHref es «comparar con el original», para quien entró y lo ve.
	CompareHref string
	// ProposeHref es «proponer al original», para quien escribe en el derivado.
	ProposeHref string
	// Ahead es cuántos cambios va el original por delante (0: ninguno, o no se dice); PullHref, «Traer lo nuevo» para quien escribe.
	Ahead    int
	PullHref string
}

// SocialVM es la portada social de un proyecto público: lo que se ve sobre el código.
type SocialVM struct {
	SponsorHref string // «Patrocinar», si la organización del proyecto tiene página activa (patrocinio.go)
	Ref         ProjectRef
	LoggedIn    bool
	Stars       int
	Starred     bool
	StarLists   []string // listas propias donde está: quitar la estrella lo saca, y se pregunta antes
	Watchers    int
	Watch       string // "" | todo | excepciones | silencio
	Forks       int
	// CountsUnread: no se pudieron leer las estrellas, los observadores o los derivados.
	CountsUnread bool
	Topics       []string
	GreenText    string
	GreenKind    string
	Files        []CFileVM
	Origin       *OriginVM
	DiscOn       bool
	Homepage     string
	Back         string
	CanLeave     bool // tiene un acceso a su nombre, que puede dejar
	CanAsk       bool // puede pedir más acceso (accesos_peticiones.go)
	NoDerive     bool // con cuenta, el servidor no le dejaría derivarlo: no tiene permiso en el original

	Similar  []community.SimilarProject // proyectos públicos con temas en común
	Citation bool                       // tiene CITATION.cff en la raíz

	Set CommunitySet `json:"-"` // la fuente de cada archivo de comunidad para quien mira
}

// PresentationVM es el dato de Ajustes → Presentación.
type PresentationVM struct {
	ProjectSettingsVM
	Topics string
	// La portada que se ve en el inicio: CoverSrc vacío es la generada.
	CoverSrc, CoverFrom string
	CoverUploaded       bool
	// Al compartir un proyecto público: de dónde sale la imagen, su vista previa y lo que se puede elegir (portadas.go).
	ShareFrom, ShareSrc, ShareToggle string
	Notice                           ProjectNoticeVM // anuncio_proyecto.go
}

// unstarConfirm es la pregunta antes de quitar una estrella que además saca el proyecto de listas.
func unstarConfirmIn(ctx context.Context, lists []string) string {
	t, sep := textos.ComunidadGenteDeTuLista, "”, “"
	if len(lists) > 1 {
		t = textos.ComunidadGenteDeTusListas
	}
	if idioma.Actual(ctx) == idioma.ES {
		sep = "», «"
	}
	return t.T(ctx, strings.Join(lists, sep))
}
