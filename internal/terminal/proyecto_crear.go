package terminal

import (
	"net/http"
	"net/url"
	"slices"
	"strings"

	"jighub/internal/terminalid"
)

// proyectoCrear crea un proyecto y, si nace vacío, enseña la orden que le sube un repositorio, tal como la da el servidor.
func (p *peticion) proyectoCrear() error {
	if !reProyecto.MatchString(p.args[0]) {
		return uso("El proyecto se escribe organización/nombre; el nombre usa letras sin acentos, números, punto, guion y guion bajo, y empieza por letra o número.")
	}
	org, nombre, _ := strings.Cut(p.args[0], "/")
	cuerpo := map[string]any{"slug": nombre, "name": p.valores["titulo"], "description": p.valores["descripcion"], "visibility": p.valores["visibilidad"]}
	lenguaje, licencia := p.valores["lenguaje"], p.valores["licencia"]
	if t := p.valores["plantilla"]; t != "" {
		if lenguaje != "" || licencia != "" || p.marcas["readme"] {
			return uso("Con --plantilla los archivos son los de la plantilla: quita --lenguaje, --licencia y --readme.")
		}
		return p.proyectoDesdePlantilla(org, t, cuerpo)
	}
	if lenguaje != "" {
		cuerpo["language"] = lenguaje
	}
	if licencia != "" {
		cuerpo["license"] = licencia
	}
	if p.marcas["readme"] {
		cuerpo["readme"] = true
	}
	return hecho(p, http.MethodPost, "/api/v1/orgs/"+url.PathEscape(org)+"/projects/empty", nil, cuerpo,
		func(r struct {
			Project struct {
				Org        string   `json:"org"`
				Slug       string   `json:"slug"`
				Visibility string   `json:"visibility"`
				URL        string   `json:"url"`
				Can        []string `json:"can"`
				Role       string   `json:"role"`
			} `json:"project"`
			UploadCommand string `json:"upload_command"`
			UploadNote    string `json:"upload_note"`
		}) {
			p.di("Creado %s/%s (%s) %s", linea(r.Project.Org), linea(r.Project.Slug), enClaroVisibilidad(r.Project.Visibility), linea(r.Project.URL))
			if r.UploadCommand != "" {
				p.di("Para subirle un repositorio, dentro de su carpeta:\n  %s", limpiar(r.UploadCommand))
			}
			p.di("%s", linea(r.UploadNote))
			if r.UploadCommand != "" {
				p.di("O con «jh subir . --dueno %s --nombre %s», que antes mira nombres y tamaños, dice qué arreglar y qué archivos de claves se quedan fuera.", linea(r.Project.Org), linea(r.Project.Slug))
			}
			p.rolPropio(r.Project.Org, r.Project.Slug, r.Project.Role)
			p.siguienteDeArranque(r.Project.Org, r.Project.Slug, r.Project.Can)
		})
}

func (p *peticion) proyectoDesdePlantilla(org, plantilla string, cuerpo map[string]any) error {
	if !reProyecto.MatchString(plantilla) {
		return uso("La plantilla se escribe organización/proyecto.")
	}
	cuerpo["template"] = plantilla
	return hecho(p, http.MethodPost, "/api/v1/orgs/"+url.PathEscape(org)+"/projects/from-template", nil, cuerpo,
		func(r struct {
			Project struct {
				Org        string   `json:"org"`
				Slug       string   `json:"slug"`
				Visibility string   `json:"visibility"`
				URL        string   `json:"url"`
				Can        []string `json:"can"`
				Role       string   `json:"role"`
			} `json:"project"`
			Skipped   []string `json:"skipped_files"`
			NotCopied []string `json:"not_copied"`
		}) {
			p.di("Creado %s/%s (%s) desde %s %s", linea(r.Project.Org), linea(r.Project.Slug), enClaroVisibilidad(r.Project.Visibility), linea(plantilla), linea(r.Project.URL))
			for _, x := range r.Skipped {
				p.di("  sin copiar: %s", linea(x))
			}
			for _, x := range r.NotCopied {
				p.di("  sin copiar: %s", linea(x))
			}
			p.rolPropio(r.Project.Org, r.Project.Slug, r.Project.Role)
			p.siguienteDeArranque(r.Project.Org, r.Project.Slug, r.Project.Can)
		})
}

// rolDicho es el nombre que ve la persona de un rol del servidor; con --json sale el código.
func rolDicho(codigo string) string {
	switch codigo {
	case "reader":
		return "Lector"
	case "contributor":
		return "Contribuidor"
	case "maintainer":
		return "Mantenedor"
	case "owner":
		return "Dueño"
	}
	return linea(codigo)
}

// rolPropio dice el rol con el que quedó quien creó el proyecto y dónde ver qué falta para lo demás.
func (p *peticion) rolPropio(org, nombre, rol string) {
	if rol == "" {
		return
	}
	p.di("Tu rol en él: %s. Lo que pida más, y qué falta para ello, con «%s que-puedo %s/%s».", rolDicho(rol), terminalid.Nombre, linea(org), linea(nombre))
}

// siguienteDeArranque dice cómo dejar listo un proyecto recién creado; puede son los permisos de quien lo creó en él.
func (p *peticion) siguienteDeArranque(org, nombre string, puede []string) {
	yo, proyecto := terminalid.Nombre, linea(org)+"/"+linea(nombre)
	p.di("Para dejarlo listo: «%s proyecto salud %s» dice qué le falta.", yo, proyecto)
	if !slices.Contains(puede, "project.settings") {
		p.di("Con este acceso no cambias sus ajustes (descripción, temas, propiedades): los cambia quien lo mantiene o un token con project.settings («%s que-puedo %s»).", yo, proyecto)
		return
	}
	p.di("Para ponerle lo de otro proyecto de la organización: %s ajustes copiar %s <origen> %s --que etiquetas,secciones,referencias,propiedades (ensayo; con --aplicar lo cambia).",
		yo, linea(org), linea(nombre))
}

func (p *peticion) proyectoPlantillas() error {
	q, err := p.pagina()
	if err != nil {
		return err
	}
	return lista(p, "/api/v1/orgs/"+url.PathEscape(p.args[0])+"/templates", q, "No hay plantillas que puedas usar ahí. Se marca una con «jh proyecto plantilla org/nombre si».",
		func(t struct {
			Template    string `json:"template"`
			Name        string `json:"name"`
			Description string `json:"description"`
		}) {
			p.di("%s  %s  %s", linea(t.Template), linea(t.Name), linea(t.Description))
		})
}
