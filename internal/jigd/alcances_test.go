package jigd

import (
	"context"
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"jighub/internal/jigdops"
	"jighub/internal/scope"
)

// Toda operación que jighub envía tiene su fila en opScopes, con una clase que jig conoce. Una operación nueva sin fila, o una
// escritura que pida solo leer, hace fallar esto; TestRealAlcances contrasta además cada fila con un jigd de verdad.
func TestAlcanceDeCadaOperacion(t *testing.T) {
	classes := []string{scope.Read, scope.Note, scope.Land, scope.Trunk, scope.Approve, scope.Create, scope.Admin, scope.Runners, scope.Jobs}
	for _, set := range []map[string]bool{readOnlyOps, writeOps} {
		for op := range set {
			e, ok := opScopes[op]
			if !ok {
				t.Errorf("«%s» no tiene fila en opScopes (alcances.go)", op)
				continue
			}
			if !slices.Contains(classes, e.class) || e.also != "" && !slices.Contains(classes, e.also) {
				t.Errorf("«%s» pide una clase que jig no tiene: %+v", op, e)
			}
		}
	}
	for op := range writeOps {
		// project_copy lee el origen y pide además crear en todo el servidor.
		if e := opScopes[op]; e.class == scope.Read && e.also != scope.Create {
			t.Errorf("«%s» escribe y solo pide leer", op)
		}
	}
	for op := range readOnlyOps {
		if e := opScopes[op]; e.class != scope.Read && e.class != scope.Jobs {
			t.Errorf("«%s» solo lee y pide %q", op, e.class)
		}
	}
	for op, e := range opScopes {
		// Cambiar código, troncos o aprobaciones es siempre de una persona.
		if (e.class == scope.Land || e.class == scope.Trunk || e.class == scope.Approve) && e.by != byPerson {
			t.Errorf("«%s» (%s) la puede firmar el servicio", op, e.class)
		}
	}
	// `all:admin` vale para todo en jigd: una operación nueva que lo pida tiene que verse aquí y en el emisor.
	var all []string
	for op := range opScopes {
		if want, _, err := scopeFor(op, "a"); err == nil && slices.Contains(strings.Fields(want), scope.All(scope.Admin)) {
			all = append(all, op)
		}
	}
	slices.Sort(all)
	if !slices.Equal(all, []string{"git_import", "git_push", "project_group", "project_quota"}) {
		t.Errorf("piden all:admin: %v", all)
	}
	if _, _, err := scopeFor("borralo_todo", "a"); err == nil {
		t.Error("una operación sin fila no se envía")
	}
	if _, _, err := scopeFor("land", "a b:admin"); err == nil {
		t.Error("un nombre de proyecto raro no entra en el alcance")
	}
}

// Todo lo que jighub sabe enviar es del servidor. El cliente solo envía lo registrado en estos conjuntos, así que esto cubre
// también los nombres que se armen al vuelo; la lista del servidor es internal/jigdops.
func TestOperacionesDelServidor(t *testing.T) {
	for name, set := range map[string][]string{"readOnlyOps": slices.Collect(maps.Keys(readOnlyOps)), "writeOps": slices.Collect(maps.Keys(writeOps)), "opScopes": slices.Collect(maps.Keys(opScopes))} {
		for _, op := range set {
			if !jigdops.Allowed(op) {
				t.Errorf("%s registra «%s», que no es una operación del servidor", name, op)
			}
		}
	}
	// El cliente no la envía ni aunque alguien la registre.
	writeOps["start"] = true
	defer delete(writeOps, "start")
	err := New(filepath.Join(t.TempDir(), "no-hay")).send(context.Background(), "start", nil, nil)
	if err == nil || errors.Is(err, ErrUnavailable) {
		t.Errorf("«start» llegó a enviarse: %v", err)
	}
}
