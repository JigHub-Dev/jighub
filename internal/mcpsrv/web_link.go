package mcpsrv

// web_link: la dirección en la web de lo que se nombra, para dársela a una persona. No pide ni enseña nada: solo compone el enlace.

import (
	"context"
	"errors"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/enlaceweb"
)

func registerWebLink(srv *mcp.Server, s *session) {
	add(srv, "web_link", "Enlace web de algo de jighub", "La dirección web de lo que nombras, para pasársela a una persona. No comprueba que exista.", true, s.webLink)
}

type webLinkInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	What    string `json:"what,omitempty" jsonschema:"@12, @3..@9, #7, propuesta 4, discusion 5, pagina x, buscar TEXTO o a.go:3-9; vacío: el proyecto"`
	Change  string `json:"change,omitempty" jsonschema:"el @N en que se fija una ruta"`
	Trunk   string `json:"trunk,omitempty" jsonschema:"el tronco de una versión; vacío es principal"`
}

func (s *session) webLink(_ context.Context, in webLinkInput) (string, error) {
	que, cual := strings.TrimSpace(in.What), ""
	if palabra, resto, ok := strings.Cut(que, " "); ok && enlaceweb.LlevaNombre(palabra) {
		que, cual = palabra, strings.TrimSpace(resto)
	}
	if e, ok := enlaceweb.Nombrado(in.Project, que, cual, in.Change, in.Trunk); ok {
		if dir, hay := enlaceweb.Direccion(s.d.Origin, e); hay {
			return dir, nil
		}
	}
	return "", errors.New("no sé qué enlace es ese: project es organización/proyecto y what, por ejemplo @12, #7, propuesta 4 o una ruta")
}
