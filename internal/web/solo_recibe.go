package web

import (
	"net/http"
	"strings"

	"jighub/internal/authz"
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

// refuseReceiveOnly responde en lugar de esas pantallas y dice si lo hizo: 200 al mirar, 409 al enviar.
func (s *Server) refuseReceiveOnly(w http.ResponseWriter, r *http.Request) bool {
	if !writesCode(r.Pattern) {
		return false
	}
	status := http.StatusOK
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		status = http.StatusConflict
	}
	s.fail(w, r, status, "Este proyecto solo recibe", authz.ReceiveOnlyPhrase)
	return true
}
