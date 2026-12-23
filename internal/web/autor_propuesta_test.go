package web

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

// En la página de una propuesta, quien la abrió se da por probado sin consultar nada.
func TestEsDelCarrilElAutorDeLaPropuestaQueSeVe(t *testing.T) {
	id := uuid.New()
	s := &Server{}
	ctx := context.WithValue(context.Background(), claveProyecto{}, vbase.ProjectRef{})
	if !s.esDelCarril(conAutorDePropuesta(ctx, id), store.User{ID: id}, "robot") {
		t.Errorf("la propia propuesta no muestra responsable")
	}
}
