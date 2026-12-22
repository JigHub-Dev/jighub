package web

import (
	"context"
	"time"

	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/rls"
	"jighub/internal/runners"
	"jighub/internal/store"
)

// pruebasDe dice quién prueba lo que entra en el proyecto, con la lectura guardada de `verify_status` de las pantallas. Es lo que
// decide cuándo cierra un `fixes #N` (issues.Reconcile) y, por tanto, lo que se le puede decir a quien mira.
func (s *Server) pruebasDe(ctx context.Context, p store.Project) jigd.Pruebas {
	v, err := s.verifyFor(ctx, p)
	return jigd.QuienPrueba(ctx, v.Status(), err, runners.TestersOf(s.q), p.ID)
}

// esperaPruebas es cómo están ahora las pruebas de un proyecto en el que un `fixes` espera @verde.
type esperaPruebas struct {
	Prueba   jigd.Pruebas
	Apagadas bool      // la verificación está apagada
	Vista    time.Time // con nadie que pruebe, la última señal de su máquina; cero si no tiene
}

// veMaquina dice si quien mira puede saber desde cuándo no se conecta la máquina que prueba ese land. En el propio proyecto es
// cosa de quien es de él o puede cerrar el issue (puedeAqui); en otro, solo de quien es de ese otro: triar o cerrar aquí no
// dice nada de allí.
func (s *Server) veMaquina(ctx context.Context, ref ProjectRef, u *store.User, l issues.LandLink, puedeAqui bool) bool {
	if l.Project == "" {
		return puedeAqui || s.isMember(ctx, ref.Project, u)
	}
	p, err := s.q.ProjectByID(ctx, l.ProjectID)
	return err == nil && s.isMember(ctx, p, u)
}

// esperaDeLand lee eso del proyecto del land que nombra un issue: vacío, el del issue; si no, el de ese nombre en la misma
// organización.
func (s *Server) esperaDeLand(ctx context.Context, ref ProjectRef, slug string) esperaPruebas {
	p := ref.Project
	if slug != "" {
		var err error
		if p, err = s.q.ProjectBySlug(ctx, store.ProjectBySlugParams{OrgID: ref.Project.OrgID, Slug: slug}); err != nil {
			return esperaPruebas{}
		}
	}
	v, err := s.verifyFor(ctx, p)
	e := esperaPruebas{Prueba: jigd.QuienPrueba(ctx, v.Status(), err, runners.TestersOf(s.q), p.ID), Apagadas: err == nil && !v.Enabled}
	if e.Prueba == jigd.PruebasNadie && !e.Apagadas {
		// El registro es de la organización del proyecto y quien mira puede no ser de ella: solo sale la fecha.
		if seen, err := runners.TestersOf(s.q).LastSeen(rls.Maintenance(ctx, "¿desde cuándo no se conecta la máquina que prueba este proyecto?"), p.ID); err == nil {
			e.Vista = seen
		}
	}
	return e
}
