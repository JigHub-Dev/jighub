package community

import (
	"context"
	"strings"

	"jighub/internal/textos"
)

// Archivos por defecto de la organización y estándares de comunidad de un proyecto (docs/COMUNIDAD-WEB.md).
//
// Este archivo es la parte pura: no toca la base ni jigd. La web le pasa lo que leyó (la lista de archivos de cada proyecto, las
// rutas de la raíz, los datos de la presentación) y recibe de vuelta de dónde sale cada archivo y qué cumple el proyecto.

// ProfileProject es el proyecto de una organización cuyos archivos de comunidad valen para todos sus proyectos que no traen los suyos.
const ProfileProject = "perfil"

// inheritable son los archivos que un proyecto toma del proyecto `perfil` de su organización si no tiene el suyo. La política de
// agentes no se hereda: habla de los cupos y de lo que pueden hacer los agentes en ese proyecto, y eso no se decide por la organización.
var inheritable = map[string]bool{"guia": true, "conducta": true, "seguridad": true, "soporte": true}

// Inheritable dice si el archivo de comunidad con esa clave se hereda del proyecto `perfil`.
func Inheritable(key string) bool { return inheritable[key] }

// ResolvedFile es un archivo de comunidad de un proyecto con su fuente decidida: el propio o el del proyecto `perfil`.
type ResolvedFile struct {
	FoundFile
	// Inherited es true si el archivo es del proyecto `perfil`; entonces Path es la ruta dentro de ese proyecto.
	Inherited bool
}

// ResolveFiles decide de dónde sale cada archivo de comunidad. Es la única regla de fuente: manda el archivo propio del proyecto; si
// falta y es heredable, vale el del proyecto `perfil` de la organización (profile, la lista de ese proyecto, ya filtrada por lo que
// puede ver quien mira; nil si no existe, no se ve o el proyecto es el propio `perfil`). Nunca se copia nada: la ruta y el proyecto
// de origen quedan a la vista.
func ResolveFiles(own, profile []FoundFile) []ResolvedFile {
	prof := map[string]FoundFile{}
	for _, f := range profile {
		if f.Present {
			prof[f.Key] = f
		}
	}
	out := make([]ResolvedFile, 0, len(own))
	for _, f := range own {
		r := ResolvedFile{FoundFile: f}
		if !f.Present && Inheritable(f.Key) {
			if pf, ok := prof[f.Key]; ok {
				r.FoundFile, r.Inherited = pf, true
			}
		}
		out = append(out, r)
	}
	return out
}

// issueTemplateDir es donde un proyecto guarda las plantillas de issue (internal/issues/templates.go).
const issueTemplateDir = ".jighub/issue_template/"

// ProposalTemplateNames son las rutas de la plantilla de propuesta, en minúsculas y en orden de preferencia. La de jighub va primero;
// las de GitHub se aceptan como alias para quien trae su proyecto de allí.
var ProposalTemplateNames = []string{".jighub/propuesta.md", ".github/pull_request_template.md", "docs/pull_request_template.md", "pull_request_template.md"}

// StandardInput es lo que hace falta para evaluar los estándares de un proyecto.
type StandardInput struct {
	Description   string
	Files         []ResolvedFile    // salida de ResolveFiles
	License       string            // faceta de licencia: un SPDX, LicenseOther o vacío
	Root          map[string]string // rutas de la raíz (RootFiles), en minúsculas
	Topics        []string
	DiscussionsOn bool
	// ProfileName es el nombre del proyecto de origen de lo heredado («equipo/perfil»); solo para el texto.
	ProfileName string
	// ProfileRoot son las rutas de ese proyecto, si quien mira lo puede ver: de ahí se heredan las plantillas de propuesta.
	ProfileRoot map[string]string
}

// Standard es un ítem de la lista de estándares de comunidad: algo que se comprueba, no una puntuación.
type Standard struct {
	Key       string // descripcion | readme | licencia | conducta | guia | seguridad | soporte | plantillas-issue | plantilla-propuesta | temas | discusiones
	Label     string
	Done      bool
	Inherited bool   // hecho gracias al proyecto `perfil` de la organización
	Detail    string // lo que se encontró, si hace falta decirlo
	Help      string // para qué sirve
	File      string // clave del archivo de comunidad que lo cumple (guia, conducta…); vacío si no es un archivo
	Setting   bool   // se arregla en Ajustes → Presentación
	// InheritedPath es la ruta en el proyecto `perfil` de lo heredado que no es un archivo de comunidad.
	InheritedPath string
	from          string // nombre del proyecto del que se hereda, cuando Detail lo dice
}

// DetailIn es Detail en el idioma de ctx.
func (s Standard) DetailIn(ctx context.Context) string {
	if s.from != "" {
		return textos.ComunidadDominioHeredadoDe.T(ctx, s.from)
	}
	return s.Detail
}

// StandardsOf evalúa los estándares en el orden en que se muestran. Cada uno es un hecho comprobable en el tronco o en los ajustes.
func StandardsOf(in StandardInput) []Standard {
	byKey := map[string]ResolvedFile{}
	for _, f := range in.Files {
		byKey[f.Key] = f
	}
	file := func(key, label, help string) Standard {
		f := byKey[key]
		s := Standard{Key: key, Label: label, Help: help, File: key, Done: f.Present, Inherited: f.Present && f.Inherited}
		if f.Present {
			s.Detail = f.Path
			if f.Inherited {
				s.Detail, s.from = "heredado de "+in.ProfileName, in.ProfileName // idioma: no
			}
		}
		return s
	}
	out := []Standard{
		{Key: "descripcion", Label: "Descripción", Help: "Una frase que dice qué es; sale en el inicio y en las tarjetas.", Setting: true, // idioma: no
			Done: strings.TrimSpace(in.Description) != ""},
	}
	readme := file("readme", "Léame", "Qué es el proyecto y cómo empezar.") // idioma: no
	out = append(out, readme)
	lic := file("licencia", "Licencia", "Qué se puede hacer con el código.") // idioma: no
	if lic.Done {
		lic.Detail = licenseDetail(in.License, lic.Detail)
	}
	out = append(out, lic)
	out = append(out,
		file("conducta", "Código de conducta", "Cómo se trata la gente y cómo se apela."),                                                                                            // idioma: no
		file("guia", "Guía para contribuir", "Cómo proponer cambios y qué espera quien mantiene."),                                                                                   // idioma: no
		file("seguridad", "Política de seguridad", "Cómo avisar de una vulnerabilidad en privado. Mientras no exista, «Reportar» con el motivo Seguridad llega a quien administra."), // idioma: no
		file("soporte", "Soporte", "Dónde pedir ayuda."),                                                                                                                             // idioma: no
	)
	tpl := Standard{Key: "plantillas-issue", Label: "Plantillas de issue", Help: "Formularios para que un issue llegue con lo necesario. Sin ellas se ofrecen las de fábrica."} // idioma: no
	own, hasOwnFolder := issueTemplatesIn(in.Root)
	switch inherited, _ := issueTemplatesIn(in.ProfileRoot); {
	case own:
		tpl.Done, tpl.Detail = true, ".jighub/ISSUE_TEMPLATE"
	case inherited && !hasOwnFolder:
		tpl.Done, tpl.Inherited, tpl.Detail, tpl.InheritedPath = true, true, "heredado de "+in.ProfileName, ".jighub/ISSUE_TEMPLATE" // idioma: no
		tpl.from = in.ProfileName
	}
	prop := Standard{Key: "plantilla-propuesta", Label: "Plantilla de propuesta", Help: "El texto con que arranca la descripción de una propuesta nueva."} // idioma: no
	for _, n := range ProposalTemplateNames {
		if p, ok := in.Root[n]; ok {
			prop.Done, prop.Detail = true, p
			break
		}
	}
	if named := namedProposalTemplates(in.Root); !prop.Done && len(named) > 0 {
		prop.Done, prop.Detail = true, named[0]
	}
	if !prop.Done && HasProposalTemplates(in.ProfileRoot) {
		for _, n := range ProposalTemplateNames {
			if p, ok := in.ProfileRoot[n]; ok {
				prop.InheritedPath = p
				break
			}
		}
		if prop.InheritedPath == "" {
			prop.InheritedPath = namedProposalTemplates(in.ProfileRoot)[0]
		}
		prop.Done, prop.Inherited, prop.Detail = true, true, "heredado de "+in.ProfileName // idioma: no
		prop.from = in.ProfileName
	}
	out = append(out, tpl, prop,
		Standard{Key: "temas", Label: "Temas", Help: "Palabras que permiten encontrar el proyecto en el inicio.", Setting: true, Done: len(in.Topics) > 0},                // idioma: no
		Standard{Key: "discusiones", Label: "Discusiones activadas", Help: "Un lugar para preguntas e ideas que no son un issue.", Setting: true, Done: in.DiscussionsOn}, // idioma: no
	)
	return out
}

// standardPaths es la ruta con la que se añade cada estándar que es un archivo.
var standardPaths = map[string]string{
	"readme": "README.md", "licencia": "LICENSE", "conducta": "CODE_OF_CONDUCT.md", "guia": "CONTRIBUTING.md",
	"seguridad": "SECURITY.md", "soporte": "SUPPORT.md", "plantillas-issue": ".jighub/ISSUE_TEMPLATE/error.md",
	"plantilla-propuesta": ".jighub/propuesta.md",
}

// StandardPath es esa ruta; vacía si el estándar se cambia en los ajustes.
func StandardPath(key string) string { return standardPaths[key] }

// StandardsDone cuenta los ítems cumplidos.
func StandardsDone(list []Standard) int {
	n := 0
	for _, s := range list {
		if s.Done {
			n++
		}
	}
	return n
}

func licenseDetail(spdx, path string) string {
	switch spdx {
	case "":
		return path
	case LicenseOther:
		return "licencia propia o con cambios" // idioma: no
	}
	return spdx
}

// issueTemplatesIn dice si la raíz trae plantillas de issue y si trae la carpeta: con cualquier archivo en ella (también
// solo config.yml) no se hereda la del proyecto `perfil`.
func issueTemplatesIn(root map[string]string) (templates, folder bool) {
	for path := range root {
		name, ok := strings.CutPrefix(path, issueTemplateDir)
		if !ok || strings.Contains(name, "/") {
			continue
		}
		folder = folder || strings.HasSuffix(name, ".md") || strings.HasSuffix(name, ".yml") || strings.HasSuffix(name, ".yaml")
		templates = templates || isIssueTemplateFile(name)
	}
	return templates, folder
}

// isIssueTemplateFile dice si un archivo de .jighub/ISSUE_TEMPLATE/ es una plantilla (md, yml o yaml) y no el config.yml.
func isIssueTemplateFile(name string) bool {
	if strings.Contains(name, "/") {
		return false
	}
	i := strings.LastIndex(name, ".")
	if i < 0 {
		return false
	}
	ext := name[i:]
	if ext != ".md" && ext != ".yml" && ext != ".yaml" {
		return false
	}
	return name[:i] != "config"
}
