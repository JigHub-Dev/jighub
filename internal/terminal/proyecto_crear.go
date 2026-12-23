package terminal

import (
	"net/http"
	"net/url"
	"strings"
)

// proyectoCrear crea un proyecto vacío y enseña la orden que le sube un repositorio, tal como la da el servidor.
func (p *peticion) proyectoCrear() error {
	if !reProyecto.MatchString(p.args[0]) {
		return uso("El proyecto se escribe organización/nombre.")
	}
	org, nombre, _ := strings.Cut(p.args[0], "/")
	cuerpo := map[string]any{"slug": nombre, "name": p.valores["titulo"], "description": p.valores["descripcion"], "visibility": p.valores["visibilidad"]}
	return hecho(p, http.MethodPost, "/api/v1/orgs/"+url.PathEscape(org)+"/projects/empty", nil, cuerpo,
		func(r struct {
			Project struct {
				Org        string `json:"org"`
				Slug       string `json:"slug"`
				Visibility string `json:"visibility"`
				URL        string `json:"url"`
			} `json:"project"`
			UploadCommand string `json:"upload_command"`
			UploadNote    string `json:"upload_note"`
		}) {
			p.di("Creado %s/%s (%s) %s", linea(r.Project.Org), linea(r.Project.Slug), linea(r.Project.Visibility), linea(r.Project.URL))
			if r.UploadCommand != "" {
				p.di("Para subirle un repositorio, dentro de su carpeta:\n  %s", limpiar(r.UploadCommand))
			}
			p.di("%s", linea(r.UploadNote))
		})
}
