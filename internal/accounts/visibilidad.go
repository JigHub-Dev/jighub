package accounts

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/hechos"
	"jighub/internal/idioma"
	"jighub/internal/politica"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// El orden entre jighub y jig (docs/DECISIONES.md «jig nunca más abierto que jighub»): cerrar no se rechaza, abrir sí. Al
// cerrar, jighub guarda el cambio y apunta en la misma transacción lo que jig tiene que cerrar; si jig no contesta se reintenta
// en segundos. Al abrir, jighub guarda, jig se abre al final y, si no puede, se deshace. Todo se escribe con `ApplyVisibility`.
//
// A jig no se le llama con una transacción abierta. Para que dos escrituras no se crucen hay un turno por proyecto de jig
// (jig_visibility_turns): solo quien lo tiene escribe y da un cierre por confirmado, y vuelve a leer las filas tras escribir.

// Plazos con los que se llama a jig. turnTTL cubre lo que puede tardar quien tiene el turno: uno vencido es de un proceso que
// murió. turnPoll es cada cuánto mira quien lo espera.
const (
	sinkTimeout  = 10 * time.Second
	applyTimeout = 20 * time.Second
	turnTTL      = applyTimeout + sinkTimeout
	turnPoll     = 50 * time.Millisecond
)

var errVisibilityBusy = idioma.NuevoError(textos.OrgEVisibilidadOcupada)

// jigSlow es cuánto tarda un fallo para dar a jig por colgado y no esperarle proyecto tras proyecto.
const jigSlow = 2 * time.Second

// allPublic es la regla de jig, que tiene un solo interruptor: público solo si lo es en todas las filas.
func allPublic(rows []string) bool {
	return len(rows) > 0 && !slices.ContainsFunc(rows, func(v string) bool { return v != authz.VisPublic })
}

// JigPublic dice si, según las filas que hoy registran ese proyecto, todas lo quieren público en jig (el interruptor de la
// instalación va aparte: politica.PublicReads).
func (s *Service) JigPublic(ctx context.Context, jigdProject string) (bool, error) {
	rows, err := s.q.ListJigdProjectVisibility(rls.Maintenance(ctx, "visibilidad: jig tiene un solo interruptor para todo el que registró el proyecto"), jigdProject) // idioma: no
	return allPublic(rows), err
}

// verifyBeforeOpening comprueba, si alguna fila quiere el proyecto público, que jig sigue teniendo el que se registró
// (identidad.go). verified es falso si no hizo falta: entonces no se abre.
func (s *Service) verifyBeforeOpening(ctx context.Context, jigdProject string) (verified bool, err error) {
	rows, err := s.q.ListProjectsByJigdName(ctx, jigdProject)
	if err != nil || !slices.ContainsFunc(rows, func(p store.Project) bool { return p.Visibility == authz.VisPublic }) {
		return false, err
	}
	if err := s.CheckJigIdentity(ctx, jigdProject); err != nil {
		return false, err
	}
	return true, nil
}

// ApplyVisibility escribe en jig lo que jighub dice de un proyecto de jig; es lo único que lo abre allí, y solo con el
// interruptor de «clonar sin cuenta» encendido (lecturas.go). Si lo registran varias
// organizaciones, solo es público cuando lo es en todas. Devuelve lo último que mandó. Si otra escritura del mismo proyecto está
// en marcha, la espera. Un cierre que jig no confirma queda pendiente. No se llama con una transacción abierta.
func (s *Service) ApplyVisibility(ctx context.Context, actor, jigdProject string) (public bool, err error) {
	return s.applyVisibility(ctx, actor, jigdProject, true)
}

// applyVisibility es ApplyVisibility; sin wait, un proyecto con el turno tomado se deja como está.
func (s *Service) applyVisibility(ctx context.Context, actor, jigdProject string, wait bool) (public bool, err error) {
	if s.Sink == nil {
		return false, nil
	}
	ctx, cancel := context.WithTimeout(rls.Maintenance(ctx, "visibilidad: jig tiene un solo interruptor para todo el que registró el proyecto"), applyTimeout) // idioma: no
	defer cancel()
	// En la duda no se abre, pero lo que haya que cerrar se cierra igual.
	verified, verr := s.verifyBeforeOpening(ctx, jigdProject)
	holder := uuid.New()
	defer s.releaseTurn(context.WithoutCancel(ctx), jigdProject, holder)
	public, sent, open, err := s.writeVisibility(ctx, actor, jigdProject, holder, wait, verified, verr != nil)
	if err != nil && sent {
		bg := context.WithoutCancel(ctx)
		switch {
		case !open: // no se sabe cómo quedó jig: que haya algo pendiente, sin cambiar lo que ya apuntó la base
			s.CheckLater(bg, jigdProject)
		case s.sinkPublic(bg, actor, jigdProject, false) != nil: // pudo abrirlo sin contestar y no se deja cerrar
			s.CloseFailed(bg, jigdProject)
		}
	}
	return public, errors.Join(verr, err)
}

// writeVisibility lee las filas, escribe en jig y vuelve a leer hasta que lo mandado es lo que dicen: un cambio guardado
// mientras jig contestaba se escribe aquí mismo. sent: se llegó a mandar algo; open: jig pudo quedar abierto por ello.
func (s *Service) writeVisibility(ctx context.Context, actor, jigdProject string, holder uuid.UUID, wait, verified, doubt bool) (public, sent, open bool, err error) {
	for {
		// Antes de cada lectura, para que el plazo del turno cuente desde aquí.
		if err = s.takeTurn(ctx, jigdProject, holder, wait); err != nil {
			return
		}
		// Antes de leer las filas: un cierre apuntado desde aquí cambia de versión y no se borra con esta confirmación.
		var seen int64
		if seen, err = s.q.PendingCloseVersion(ctx, jigdProject); err != nil {
			return
		}
		var rows []string
		if rows, err = s.q.ListJigdProjectVisibility(ctx, jigdProject); err != nil {
			return
		}
		// Se lee con el turno tomado: un interruptor apagado entretanto no se pisa.
		var reads bool
		if reads, err = politica.PublicReads(ctx, s.q); err != nil {
			return
		}
		if doubt && reads && allPublic(rows) {
			return // no hay nada que cerrar, y abrir no se abre sin comprobar: jig se deja como está
		}
		public = reads && verified && allPublic(rows)
		publicProject := s.publicProject(verified, doubt, rows)
		sent, open = true, open || public
		if err = s.sinkAccess(ctx, actor, jigdProject, public, publicProject); err != nil {
			return
		}
		open = public
		if rows, err = s.q.ListJigdProjectVisibility(ctx, jigdProject); err != nil {
			return
		}
		if reads, err = politica.PublicReads(ctx, s.q); err != nil {
			return
		}
		if public == (reads && verified && allPublic(rows)) && (publicProject == nil || *publicProject == (verified && allPublic(rows))) {
			err = s.q.DeletePendingClose(ctx, store.DeletePendingCloseParams{JigdProject: jigdProject, Version: seen})
			return
		}
	}
}

// takeTurn toma, o renueva, el turno de escribir en jig ese proyecto. Entre un intento y otro no se retiene ninguna conexión.
func (s *Service) takeTurn(ctx context.Context, jigdProject string, holder uuid.UUID, wait bool) error {
	for {
		n, err := s.q.TakeVisibilityTurn(ctx, store.TakeVisibilityTurnParams{JigdProject: jigdProject, Holder: holder, TtlMs: turnTTL.Milliseconds()})
		if err != nil || n > 0 {
			return err
		}
		if !wait {
			return errVisibilityBusy
		}
		select {
		case <-ctx.Done():
			return errVisibilityBusy
		case <-time.After(turnPoll):
		}
	}
}

func (s *Service) releaseTurn(ctx context.Context, jigdProject string, holder uuid.UUID) {
	ctx, cancel := context.WithTimeout(ctx, sinkTimeout)
	defer cancel()
	if err := s.q.ReleaseVisibilityTurn(ctx, store.ReleaseVisibilityTurnParams{JigdProject: jigdProject, Holder: holder}); err != nil {
		slog.WarnContext(ctx, "visibilidad: no se pudo soltar el turno; vence solo", "proyecto", jigdProject, "error", err)
	}
}

// CloseFailed apunta un cierre que se sabe sin hacer: jig está, o pudo quedar, abierto de más.
func (s *Service) CloseFailed(ctx context.Context, jigdProject string) {
	if err := s.q.AddPendingClose(ctx, jigdProject); err != nil {
		slog.ErrorContext(ctx, "visibilidad: no se pudo apuntar el cierre pendiente; lo corregirá el mantenimiento", "proyecto", jigdProject, "error", err)
	}
}

// RetryPendingCloses cierra en jig lo que quedó pendiente, empezando por lo más antiguo. Devuelve cuántos siguen así. Uno con el
// turno tomado queda para la siguiente pasada, sin contar como fallo: no retrasa a los demás.
func (s *Service) RetryPendingCloses(ctx context.Context) (left int, err error) {
	if s.Sink == nil {
		return 0, nil
	}
	names, err := s.q.ListPendingCloses(ctx)
	if err != nil {
		return 0, err
	}
	for _, name := range names {
		if _, aerr := s.applyVisibility(ctx, "", name, false); aerr != nil {
			left++
			if !errors.Is(aerr, errVisibilityBusy) {
				err = aerr
			}
		}
	}
	return left, err
}

// ClosePending dice si jighub ya cerró ese proyecto de jig y jig todavía no lo ha confirmado.
func (s *Service) ClosePending(ctx context.Context, jigdProject string) bool {
	pending, err := s.q.IsClosePending(ctx, jigdProject)
	if err != nil {
		slog.ErrorContext(ctx, "visibilidad: no se pudo leer los cierres pendientes", "error", err)
	}
	return pending
}

// CheckLater apunta que hay que confirmar en jig un proyecto que no es público, sin sacarlo de los tokens.
func (s *Service) CheckLater(ctx context.Context, jigdProject string) {
	if err := s.q.AddPendingCheck(ctx, jigdProject); err != nil {
		slog.ErrorContext(ctx, "visibilidad: no se pudo apuntar la comprobación en jig", "proyecto", jigdProject, "error", err)
	}
}

// ConfirmClosed confirma al momento en jig lo que un alta o una bajada acaba de dejar apuntado, sin esperar a la pasada: la
// primera pantalla no avisa de lo que ya está cerrado. Si jig no contesta queda apuntado.
func (s *Service) ConfirmClosed(ctx context.Context, jigdProject string) {
	s.recordNew(ctx, jigdProject)
	s.confirmClosed(ctx, jigdProject)
}

// confirmClosed es ConfirmClosed; hung dice que jig tardó en fallar.
func (s *Service) confirmClosed(ctx context.Context, jigdProject string) (hung bool) {
	ctx = authz.AsSystem(context.WithoutCancel(ctx))
	if s.Sink == nil || !s.ClosePending(ctx, jigdProject) {
		return false
	}
	start := time.Now()
	if _, err := s.ApplyVisibility(ctx, "", jigdProject); err != nil {
		slog.WarnContext(ctx, "visibilidad: jig no confirmó el cierre; se reintenta en segundos", "proyecto", jigdProject, "error", err)
		return time.Since(start) >= jigSlow
	}
	return false
}

// AnyClosePending dice si queda algún cierre sin confirmar.
func (s *Service) AnyClosePending(ctx context.Context) bool {
	names, err := s.q.ListCutoffCloses(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "visibilidad: no se pudo leer los cierres pendientes", "error", err)
	}
	return len(names) > 0
}

func (s *Service) sinkPublic(ctx context.Context, actor, jigdProject string, public bool) error {
	ctx, cancel := context.WithTimeout(ctx, sinkTimeout)
	defer cancel()
	return s.Sink.SetPublic(ctx, actor, jigdProject, public)
}

// withdraw devuelve un proyecto a `to` cuando jig no aceptó abrirlo. Si alguien lo cambió entretanto, manda ese cambio.
func (s *Service) withdraw(ctx context.Context, c Caller, p store.Project, to string) {
	ctx = context.WithoutCancel(ctx)
	err := s.tx(ctx, &p.OrgID, func(q *store.Queries) error {
		cur, err := q.LockProjectVisibility(ctx, p.ID)
		if err != nil || cur.Visibility != authz.VisPublic {
			return err
		}
		if _, err := q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: p.ID, Visibility: to}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &p.OrgID, Action: audit.ProjectVisibility, ResourceKind: "project", ResourceID: p.Slug, IP: c.IP,
			Detail: map[string]any{"antes": authz.VisPublic, "después": to, "porque": "jig no aceptó hacerlo público"}}.By(c.Actor)) // idioma: no (auditoría)
	})
	if err != nil {
		slog.ErrorContext(ctx, "visibilidad: jighub quedó público y jig no; lo abrirá la sincronización", "proyecto", p.JigdProject, "error", err)
	}
}

// closeInJig cierra en jig un proyecto que jighub acaba de cerrar y sus copias, que bajan con él. La lista de copias se lee
// después del cambio: alcanza también la que se abrió mientras tanto. Al primer fallo no se espera más a jig: la base ya apuntó
// lo que bajó (`jighub_apunta_cierre`). Las copias van como sistema: quien cambió el original no tiene por qué mandar en ellas.
// hung dice que jig tardó en fallar.
func (s *Service) closeInJig(ctx context.Context, actor string, origin uuid.UUID, jigdProject string) (hung bool) {
	if s.Sink == nil {
		return false
	}
	copies, err := s.q.ListCopyJigdProjects(rls.Maintenance(ctx, "visibilidad: las copias que bajan con su original"), origin) // idioma: no
	if err != nil {
		slog.ErrorContext(ctx, "visibilidad: no se pudieron leer las copias", "proyecto", jigdProject, "error", err)
	}
	for i, name := range append([]string{jigdProject}, copies...) {
		if i > 0 {
			ctx, actor = authz.AsSystem(ctx), ""
		}
		start := time.Now()
		if _, err := s.ApplyVisibility(ctx, actor, name); err != nil {
			slog.WarnContext(ctx, "visibilidad: jig no confirmó el cierre; se reintenta en segundos", "proyecto", name, "error", err)
			return time.Since(start) >= jigSlow
		}
	}
	return false
}

// auditCopies anota en cada organización las copias que eran públicas y bajaron con su original.
func (s *Service) auditCopies(ctx context.Context, public []store.ListPublicCopiesRow, visibility string) {
	for _, c := range public {
		s.au.Log(rls.WithOrg(ctx, c.OrgID), audit.Event{OrgID: &c.OrgID, ActorKind: "system", Action: audit.ProjectVisibility, ResourceKind: "project", ResourceID: c.Slug,
			Detail: map[string]any{"antes": authz.VisPublic, "después": visibility, "porque": "su original dejó de ser público"}}) // idioma: no (auditoría)
		// Sin actor: quien cambió el original puede no tener nada que ver con la organización de la copia.
		now, err := s.q.GetProjectByID(rls.WithOrg(ctx, c.OrgID), c.ID)
		if err != nil {
			slog.WarnContext(ctx, "visibilidad: no se pudo leer la copia para apuntar su cambio", "proyecto", c.Slug, "error", err)
			continue
		}
		if now.Visibility != authz.VisPublic {
			hechos.Anotar(ctx, s.q, now, hechos.Visibility, authz.Anonymous(), map[string]any{"from": authz.VisPublic, "to": now.Visibility})
			hechos.AvisarVisibilidad(ctx, s.q, now, authz.Anonymous(), authz.VisPublic)
		}
	}
}
