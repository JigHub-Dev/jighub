package mcpsrv

// El sitio web de un proyecto: verlo, encenderlo o cambiarlo y apagarlo. Es GET, PUT y DELETE …/site, con sus permisos; solo en
// instalaciones con sitios (JIGHUB_SITES_DOMAIN).

import (
	"context"
	"fmt"
	"net/http"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/issues"
)

type siteInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
}

type siteGetInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	At      uint64 `json:"at,omitempty" jsonschema:"un @N ya en el tronco: devuelve además la dirección de su vista previa"`
}

type siteSetInput struct {
	Project string  `json:"project" jsonschema:"org/proyecto"`
	Folder  *string `json:"folder,omitempty" jsonschema:"carpeta del tronco que se publica; vacía, la raíz; sin el campo, la que tenía"`
	Publish string  `json:"publish,omitempty" jsonschema:"«verde» (lo último que pasó las pruebas) o «tronco» (cada cambio)"`
}

type siteState struct {
	Enabled       bool   `json:"enabled"`
	URL           string `json:"url"`
	Folder        string `json:"folder"`
	Publish       string `json:"publish"`
	Blocked       bool   `json:"blocked"`
	BlockedReason string `json:"blocked_reason"`
	Withdrawn     bool   `json:"withdrawn"`
	Published     uint64 `json:"published"`
	LoginRequired bool   `json:"login_required"`
	Detail        string `json:"detail"`
	PreviewURL    string `json:"preview_url"`
}

func (v siteState) String() string {
	state := "apagado"
	if v.Enabled {
		state = "encendido"
	}
	folder, _ := issues.VisibleLine(v.Folder)
	if folder == "" {
		folder = "la raíz"
	}
	publish := "solo en verde"
	if v.Publish == "tronco" {
		publish = "cada cambio al entrar"
	}
	out := fmt.Sprintf("Sitio %s en %s. Carpeta: %s. Publica: %s. Lo abre quien puede ver el proyecto.", state, v.URL, folder, publish)
	if v.Blocked {
		reason, _ := issues.VisibleLine(v.BlockedReason)
		out += " Lo apagó la administración de la instalación: " + reason
	}
	if v.Withdrawn {
		out += " El proyecto está retirado: el sitio no se sirve."
	}
	if v.Published > 0 {
		out += fmt.Sprintf(" Sirve @%d.", v.Published)
	}
	if v.Detail != "" {
		detail, _ := issues.VisibleLine(v.Detail)
		out += " " + detail
	}
	if v.LoginRequired {
		out += " La dirección pide sesión de navegador: con tu token no se abre; comprueba los archivos en el @N publicado con read_file."
	}
	if v.PreviewURL != "" {
		out += " Vista previa: " + v.PreviewURL
	}
	return out
}

// registerSites solo registra las herramientas con sitios: sin dominio de sitios la API tampoco tiene las rutas.
func registerSites(srv *mcp.Server, s *session) {
	if !s.d.Sites {
		return
	}
	add(srv, "get_site", "Ver el sitio web", "El sitio web de un proyecto: si está encendido, su dirección, la carpeta y cuándo publica, qué @N sirve y, si no se ve o va atrasado, por qué y cómo arreglarlo (why_red si el tronco está rojo). No hay que volver a publicar: sirve solo lo que entra. Con at, la vista previa de ese @N (de una propuesta sin entrar no hay). Pide project.settings.", true, s.getSite)
	add(srv, "set_site", "Encender o cambiar el sitio web", "Enciende o cambia el sitio web de un proyecto (publica una carpeta tal cual; en uno público lo ve cualquiera). Solo si te lo pidieron; un agente no puede dejar de exigir el verde. Pide project.visibility.", false, s.setSite)
	add(srv, "disable_site", "Apagar el sitio web", "Apaga el sitio web de un proyecto: su dirección deja de responder y el código no se toca. Pide project.visibility. Úsala solo si te lo pidieron.", false, s.disableSite)
}

func (s *session) getSite(ctx context.Context, in siteGetInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	path := base + "/site"
	if in.At > 0 {
		path += "?at=" + strconv.FormatUint(in.At, 10)
	}
	var v siteState
	if err := s.get(ctx, path, &v); err != nil {
		return "", err
	}
	return v.String(), nil
}

func (s *session) setSite(ctx context.Context, in siteSetInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	body := map[string]string{}
	if in.Folder != nil {
		body["folder"] = *in.Folder
	}
	if in.Publish != "" {
		body["publish"] = in.Publish
	}
	var v siteState
	if err := s.call(ctx, http.MethodPut, base+"/site", body, &v); err != nil {
		return "", err
	}
	return v.String(), nil
}

func (s *session) disableSite(ctx context.Context, in siteInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if err := s.call(ctx, http.MethodDelete, base+"/site", nil, nil); err != nil {
		return "", err
	}
	return s.dice("El sitio quedó apagado."), nil
}
