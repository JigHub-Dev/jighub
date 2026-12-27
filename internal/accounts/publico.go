package accounts

import (
	"context"
	"log/slog"
	"time"

	"jighub/internal/authz"
	"jighub/internal/rls"
)

// Decirle a jig qué proyectos son públicos (`public_project`, jig 309) para que `land` avise de un secreto. No abre ninguna
// lectura: eso es `public` y el interruptor «clonar sin cuenta». Viaja en toda escritura de la visibilidad
// (ApplyVisibility); lo que llega a ser público sin pasar por ella, y los que ya lo eran, los recoge SyncPublicProjects.

// accessSink es el Sink que además sabe mandar `public_project`. Un jig que no lo conoce ignora el dato.
type accessSink interface {
	SetAccess(ctx context.Context, actor, jigdProject string, public, publicProject bool) error
}

// publicProject es lo que toca mandar como `public_project` con esas filas; nil si no se manda: el Sink no sabe, o la fila
// que lo quiere público no se pudo comprobar.
func (s *Service) publicProject(verified, doubt bool, rows []string) *bool {
	if _, ok := s.Sink.(accessSink); !ok || doubt && allPublic(rows) {
		return nil
	}
	public := verified && allPublic(rows)
	return &public
}

// sinkAccess es sinkPublic llevando además `public_project` cuando toca.
func (s *Service) sinkAccess(ctx context.Context, actor, jigdProject string, public bool, publicProject *bool) error {
	sink, ok := s.Sink.(accessSink)
	if !ok || publicProject == nil {
		return s.sinkPublic(ctx, actor, jigdProject, public)
	}
	ctx, cancel := context.WithTimeout(ctx, sinkTimeout)
	defer cancel()
	if err := sink.SetAccess(ctx, actor, jigdProject, public, *publicProject); err != nil {
		return err
	}
	s.told.Store(jigdProject, *publicProject)
	return nil
}

// TellPublic es ConfirmClosed para un alta pública: la escribe en jig al momento, sin esperar a SyncPublicProjects, para que
// el primer `land` ya avise de un secreto. Un jig que no contesta no rompe el alta: queda apuntado y se repite en segundos
// (RetryPendingCloses). Se apunta aquí porque no todo fallo lo deja apuntado, por ejemplo uno tras el que sí se pudo cerrar.
func (s *Service) TellPublic(ctx context.Context, jigdProject string) {
	ctx = authz.AsSystem(context.WithoutCancel(ctx))
	s.recordNew(ctx, jigdProject)
	if _, err := s.ApplyVisibility(ctx, "", jigdProject); err != nil {
		slog.WarnContext(ctx, "visibilidad: jig no supo si el proyecto es público; se reintenta", "proyecto", jigdProject, "error", err)
		s.CheckLater(ctx, jigdProject)
	}
}

// SyncPublicProjects escribe en jig los proyectos cuyo `public_project` no es el último que este proceso mandó: al arrancar,
// todos los públicos; después, solo lo que cambia. Lo que falla se reintenta en la vuelta siguiente.
func (s *Service) SyncPublicProjects(ctx context.Context) {
	if _, ok := s.Sink.(accessSink); !ok {
		return
	}
	ctx = authz.AsSystem(ctx)
	projects, err := s.q.ListAllProjects(rls.Maintenance(ctx, "visibilidad: decir a jig qué proyectos son públicos")) // idioma: no, interno
	if err != nil {
		slog.ErrorContext(ctx, "visibilidad: no se pudieron leer los proyectos", "error", err)
		return
	}
	seen := map[string]bool{}
	for _, p := range projects {
		name := p.JigdProject
		if ctx.Err() != nil {
			return
		}
		told, known := s.told.Load(name)
		if seen[name] || Replaced(name) || p.JigdDoubtMs != nil || p.Visibility != authz.VisPublic && told != true {
			continue
		}
		seen[name] = true
		want, err := s.JigPublic(ctx, name)
		if err != nil || known && told == want {
			continue
		}
		start := time.Now()
		if _, err := s.ApplyVisibility(ctx, "", name); err != nil {
			slog.WarnContext(ctx, "visibilidad: jig no supo si el proyecto es público; se reintenta", "proyecto", name, "error", err)
			if time.Since(start) >= jigSlow { // con jig colgado no se espera proyecto tras proyecto
				return
			}
		}
	}
}
