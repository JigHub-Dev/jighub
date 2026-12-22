package jigd

import (
	"context"
	"fmt"

	"jighub/internal/authz"
)

// admit es la última puerta antes de jigd con JIGHUB_PROJECT_CREATION=admin (internal/authz/codigo.go): lo que no es leer no sale
// si el contexto no dice que detrás está la administración de la instalación (authz.WithActor) o que es una tarea propia de
// jighub (authz.AsSystem). Así un camino nuevo nace cerrado aunque olvide preguntar a authz.Can. Vale igual por socket y por red.
func admit(ctx context.Context, op string, args map[string]any) error {
	if (growsOps[op] || op == "land" && bringsContent(args)) && authz.DiskFull() { // con el disco lleno (authz/disco.go) tampoco entra la administración
		return &Error{Op: op, Code: "DiskFull", Message: authz.DiskFullMessage}
	}
	if !authz.CodeRestricted() || readOnlyOps[op] || onlyTakesAway(op, args) || authz.IsSystem(ctx) {
		return nil
	}
	if who, ok := authz.ActorFrom(ctx); ok {
		reach, err := authz.CheckReachJigd(ctx, who)
		if err != nil { // no un Forbidden: hay trabajos que lo dan por definitivo
			return fmt.Errorf("%w: %w", ErrUnavailable, err)
		}
		if reach {
			return nil
		}
	}
	return &Error{Op: op, Code: "Forbidden", Message: authz.CodeClosed}
}

// growsOps son las operaciones que meten contenido de golpe en jig.
var growsOps = map[string]bool{"project_create": true, "git_import": true, "project_copy": true, "blob_put": true, "git_push": true}

// bringsContent dice si un `land` mete contenido: el que solo borra pasa con el disco lleno.
func bringsContent(args map[string]any) bool {
	files, _ := args["files"].([]map[string]any)
	for _, f := range files {
		if f["delete"] != true {
			return true
		}
	}
	return false
}

// onlyTakesAway es lo que se deja pasar porque no añade código ni ejecuta nada: soltar una carpeta, cortar un runner, fijar el
// tope de disco y leer o quitar el acceso anónimo de un proyecto (`project_access` sin `public`, o con `public: false`).
func onlyTakesAway(op string, args map[string]any) bool {
	switch op {
	case "release", "runner_revoke":
		return true
	case "project_quota": // el tope de disco lo decide jighub, aunque lo provoque la petición de cualquiera
		return true
	case "project_access":
		public, _ := args["public"].(bool)
		return !public
	}
	return false
}
