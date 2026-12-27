package web

import (
	"net/http"
	"strings"

	"jighub/internal/authz"
	"jighub/internal/textos"
)

// codeWritePages son los primeros tramos, tras `/{org}/{proj}/`, de las pantallas que solo sirven para cambiar el código.
var codeWritePages = map[string]bool{
	"editar": true, "crear": true, "subir": true, "varios": true, "parche": true, "reemplazar": true, "restaurar": true,
	"nueva-carpeta": true, "mover": true, "eliminar": true, "duplicar": true, "permiso": true, "revertir-varios": true,
}

// writesCode dice si el patrón de la ruta es de una pantalla que en un proyecto enlazado solo puede fallar.
func writesCode(pattern string) bool {
	_, rest, ok := strings.Cut(pattern, " /{org}/{proj}/")
	if !ok {
		return false
	}
	parts := strings.Split(rest, "/")
	if parts[0] == "cambio" && len(parts) > 2 {
		return parts[2] == "revertir" || parts[2] == "llevar" || parts[2] == "formato"
	}
	return codeWritePages[parts[0]]
}

// proposalWritePages son los formularios y envíos que abren una propuesta o le suben una versión.
var proposalWritePages = map[string]bool{
	"GET /{org}/{proj}/propuestas/nueva": true, "POST /{org}/{proj}/propuestas": true,
	"GET /{org}/{proj}/propuestas/{n}/actualizar": true, "POST /{org}/{proj}/propuestas/{n}/actualizar": true,
	"GET /{org}/{proj}/propuestas/{n}/repartir": true, "POST /{org}/{proj}/propuestas/{n}/repartir": true,
	"GET /{org}/{proj}/propuestas/{n}/sugerencias": true, "POST /{org}/{proj}/propuestas/{n}/sugerencias": true,
	"POST /{org}/{proj}/propuestas/{n}/sugerencia/{id}": true, "POST /{org}/{proj}/propuestas/{n}/desencadenar": true,
}

// refuseReceiveOnly responde en lugar de esas pantallas y dice si lo hizo: 200 al mirar, 409 al enviar.
func (s *Server) refuseReceiveOnly(w http.ResponseWriter, r *http.Request) bool {
	title, why := textos.ProyectoVariosSoloRecibe.T(r.Context()), authz.ReceiveOnlyPhrase
	switch {
	case proposalWritePages[r.Pattern]:
		title, why = textos.ProyectoVariosNoSeAbrenPropuestas.T(r.Context()), authz.ReceiveOnlyProposalPhrase
	case !writesCode(r.Pattern):
		return false
	}
	status := http.StatusOK
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		status = http.StatusConflict
	}
	s.fail(w, r, status, title, why)
	return true
}
