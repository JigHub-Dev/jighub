package accounts

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// Un proyecto de jighub pertenece para siempre a un solo proyecto de jig: lo que guarda (autoría, pruebas, revisiones, issues,
// @N, incidentes, espejos) es de ese, y mezclarlo con otro juntaría dos historias, quizá de dos organizaciones. Se reconoce por
// el identificador que da jig (`project_info.project_id`, que no se reutiliza) y, si falta, por la fecha de creación. Cuando no
// cuadra, la fila queda en duda: privada, solo la ven sus dueños, jighub no lee ni escribe ese nombre en jig y ningún token lo
// lleva. Quien es dueño la puede desligar. Volver a enlazar (solo la administración de la instalación) solo vale si jig tiene
// otra vez el mismo proyecto; para otro se crea un proyecto nuevo en jighub. La huella anotada no se borra nunca (la base lo
// impide) y el espejo queda pausado hasta que alguien lo reanude.
// Al decidir el enlace solo se borran las cachés de lo leído de jig, que se rehacen.

// replacedPrefix, seguido del id de la fila, es el nombre de jig de una fila desligada.
const replacedPrefix = "reemplazado-"

// identitySkew es cuánto más nuevo que la fila puede ser el proyecto de jig cuando todavía no se anotó cuál registró: jigd puede
// estar en otra máquina con otro reloj. Se anota al registrar, así que solo cuenta para filas viejas o registradas con jig caído.
const identitySkew = 10 * time.Second

// otherProject es lo que se contesta a quien quiere enlazar con un proyecto de jig que no es el suyo.
const otherProject = "No se enlazó: el «%s» que hay ahora en jig es otro proyecto. Este registro pertenece para siempre al proyecto de jig con el que nació. Para usar el de ahora, crea un proyecto nuevo en jighub."

// errInDoubt es lo que se contesta a quien intenta abrir un proyecto en duda.
var errInDoubt = invalid("En jig este proyecto se borró y se volvió a crear por fuera de jighub. Primero hay que decidir si es el mismo o es otro.")

// Replaced dice si ese nombre de jig es el de una fila desligada.
func Replaced(jigdProject string) bool {
	id, ok := strings.CutPrefix(jigdProject, replacedPrefix)
	return ok && uuid.Validate(id) == nil
}

// SameJigProject dice si el proyecto de jig creado en createdMs es el que registró p. Con 0 jig no lo dice y no se juzga.
func SameJigProject(p store.Project, createdMs int64) bool {
	switch {
	case createdMs == 0:
		return true
	case p.JigdCreatedMs != nil:
		return *p.JigdCreatedMs == createdMs
	}
	return !time.UnixMilli(createdMs).After(p.CreatedAt.Time.Add(identitySkew))
}

// JigPrint es con lo que se reconoce un proyecto de jig: su identificador, si jig lo da, y si no su fecha de creación.
type JigPrint struct {
	ID        string
	CreatedMs int64
}

// SameJigPrint dice si el proyecto de jig con esa huella es el que registró p. Manda el identificador cuando los dos lo tienen.
func SameJigPrint(p store.Project, pr JigPrint) bool {
	if pr.ID != "" && p.JigdProjectID != nil {
		return *p.JigdProjectID == pr.ID
	}
	return SameJigProject(p, pr.CreatedMs)
}

// jigIdentity es lo que el Sink puede decir además de la visibilidad.
type jigIdentity interface {
	Identify(ctx context.Context, jigdProject string) (JigPrint, error)
}

// jigPrint pregunta a jig por el proyecto que hoy tiene ese nombre; vacía si no tiene ninguno o no se sabe.
func (s *Service) jigPrint(ctx context.Context, jigdProject string) (JigPrint, error) {
	jig, ok := s.Sink.(jigIdentity)
	if !ok {
		return JigPrint{}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, sinkTimeout)
	defer cancel()
	return jig.Identify(ctx, jigdProject)
}

// JigNow mira el proyecto que hoy tiene ese nombre: su fecha de creación (0: no hay ninguno) y si es el de la fila p.
func (s *Service) JigNow(ctx context.Context, p store.Project, jigdProject string) (createdMs int64, same bool, err error) {
	pr, err := s.jigPrint(ctx, jigdProject)
	if err != nil || pr.CreatedMs == 0 {
		return 0, false, err
	}
	return pr.CreatedMs, SameJigPrint(p, pr), nil
}

// RecordJigIdentity anota qué proyecto de jig registra una fila recién hecha, sin juzgar fechas: es el que se acaba de registrar.
// Si jig no contesta queda sin anotar y lo hará la comprobación.
func (s *Service) RecordJigIdentity(ctx context.Context, p store.Project) {
	pr, err := s.jigPrint(ctx, p.JigdProject)
	if err != nil || pr == (JigPrint{}) {
		return
	}
	err = s.tx(rls.WithOrg(ctx, p.OrgID), &p.OrgID, func(q *store.Queries) error {
		return q.SetProjectJigdCreated(ctx, store.SetProjectJigdCreatedParams{ID: p.ID, CreatedMs: pr.CreatedMs, ProjectID: pr.ID})
	})
	if err != nil {
		slog.WarnContext(ctx, "identidad en jig: no se pudo anotar; lo hará la comprobación", "proyecto_de_jig", p.JigdProject, "error", err)
	}
}

// recordNew anota la identidad de las filas recién registradas con ese nombre: toda alta pasa por aquí (ConfirmClosed).
func (s *Service) recordNew(ctx context.Context, jigdProject string) {
	rows, err := s.q.ListProjectsByJigdName(rls.Maintenance(ctx, "identidad en jig: el alta que se acaba de hacer"), jigdProject)
	if err != nil {
		return
	}
	for _, p := range rows {
		if p.JigdCreatedMs == nil && p.JigdDoubtMs == nil && time.Since(p.CreatedAt.Time) < time.Minute {
			s.RecordJigIdentity(ctx, p)
		}
	}
	if len(rows) > 1 { // un nombre que ya tenía fila: que la vieja no espere a la siguiente comparación
		if err := s.CheckJigIdentity(ctx, jigdProject); err != nil && !isInDoubt(err) {
			slog.WarnContext(ctx, "identidad en jig: no se pudo comparar tras el alta", "proyecto_de_jig", jigdProject, "error", err)
		}
	}
}

// Forget hace olvidar a las cachés de este proceso lo leído de jig: un nombre cambió de proyecto o una fila quedó en duda.
func (s *Service) Forget() {
	if sink, ok := s.Sink.(interface{ Forget() }); ok {
		sink.Forget()
	}
}

// RefreshHeld le dice al cliente de jig de este proceso qué nombres están en duda, para que no lea ni escriba en ellos.
func (s *Service) RefreshHeld(ctx context.Context) {
	sink, ok := s.Sink.(interface{ SetHeld(names []string) })
	if !ok {
		return
	}
	names, err := s.q.ListHeldJigdNames(rls.Maintenance(ctx, "identidad en jig: el nombre de jig es de toda la instalación"))
	if err != nil {
		slog.ErrorContext(ctx, "identidad en jig: no se pudieron leer los proyectos en duda", "error", err)
		return
	}
	sink.SetHeld(names)
}

// CheckJigIdentity compara las filas de un nombre de jig con el proyecto que jig tiene hoy. Solo lo llaman las acciones que ya
// escriben en jig (abrir, dar de alta un nombre repetido): entrar, pedir un token y leer usan lo que dejó apuntado la
// comparación (comparacion.go). Devuelve error si no se pudo comprobar o si dejó en duda la única fila del nombre. Llama a jig:
// nunca con una transacción abierta.
func (s *Service) CheckJigIdentity(ctx context.Context, jigdProject string) error {
	if _, ok := s.Sink.(jigIdentity); !ok || Replaced(jigdProject) {
		return nil
	}
	ctx = rls.Maintenance(ctx, "identidad en jig: el nombre de jig es de toda la instalación")
	rows, err := s.q.ListProjectsByJigdName(ctx, jigdProject)
	if err != nil || len(rows) == 0 {
		return err
	}
	pr, err := s.jigPrint(ctx, jigdProject)
	if err != nil {
		return fmt.Errorf("no se pudo comprobar qué proyecto tiene jig: %w", err)
	}
	return s.judge(context.WithoutCancel(ctx), jigdProject, rows, pr)
}

// judge anota qué proyecto de jig registraron las filas de un nombre y deja en duda las que registraron otro. pr es la huella
// del que jig tiene ahora (vacía: no se sabe y no se juzga).
func (s *Service) judge(ctx context.Context, jigdProject string, rows []store.Project, pr JigPrint) error {
	if pr == (JigPrint{}) {
		return nil
	}
	// Las cerradas al restaurar no se juzgan: ni se sueltan solas ni cuentan como dueñas del nombre.
	rows = slices.DeleteFunc(slices.Clone(rows), func(p store.Project) bool { return p.RestoreClosedAt.Valid })
	created := pr.CreatedMs
	// taken: otra fila sí registró el proyecto de ahora, así que el nombre no se bloquea; solo la fila vieja.
	taken := slices.ContainsFunc(rows, func(p store.Project) bool { return SameJigPrint(p, pr) })
	held, changed := false, false
	for _, p := range rows {
		var err error
		same := SameJigPrint(p, pr)
		switch {
		case same && p.JigdDoubtMs != nil: // volvió el proyecto que se registró (restaurado desde un respaldo)
			err = s.release(ctx, audit.Event{ActorKind: "system"}, p, jigdProject, pr)
			changed = true
		case same && (p.JigdCreatedMs == nil && created != 0 || p.JigdProjectID == nil && pr.ID != ""):
			err = s.tx(ctx, &p.OrgID, func(q *store.Queries) error {
				return q.SetProjectJigdCreated(ctx, store.SetProjectJigdCreatedParams{ID: p.ID, CreatedMs: created, ProjectID: pr.ID})
			})
		case same:
		case p.JigdDoubtMs == nil:
			err = s.hold(ctx, p, created, taken)
			held, changed = true, true
		case *p.JigdDoubtMs != created || p.JigdDoubtTaken != taken: // volvió a cambiar: se decide sobre el de ahora
			err = s.tx(ctx, &p.OrgID, func(q *store.Queries) error {
				return q.SeeProjectDoubt(ctx, store.SeeProjectDoubtParams{ID: p.ID, SeenMs: created, Taken: taken})
			})
			changed = true
		}
		if err != nil {
			return err
		}
	}
	if changed {
		s.RefreshHeld(ctx)
		s.Forget()
	}
	if held {
		s.CloseFailed(ctx, jigdProject)
		if !taken {
			return errInDoubt
		}
	}
	return nil
}

// jigEvents son las clases de evento que salen de lo que se lee en jig. Las migraciones 20261231452500, 20261231458000
// («clave»), 20261231461000 (despliegues) y 20261231641000 («dependencia») repiten la lista para no guardar ninguno en una fila
// desligada.
var jigEvents = []string{"land", "incidente", "incidente-cerrado", "reversion", "reparacion", "reparo", "parado", "atascado", "aprobacion", "decision", "resumen-tarea", "clave",
	"dependencia",                // fallos conocidos en los archivos de bloqueo (internal/deps)
	"verify.green", "verify.red", // estas dos las anota el puente de webhooks para GET …/events
	"historia",                 // la subida de historia git (internal/live/historia.go; migración 20261231677000)
	"tarea-espera",             // nombra tareas y archivos de jig.toml (migración 20261231447000)
	"tarea-fallo",              // nombra la tarea y el @N que se ejecutó (migración 20261231447100)
	"despliegue", "deployment"} // apuntan @N de ese proyecto (sus filas salen con PurgeDeploymentsSince)

// purge quita lo que jighub guardó leído de jig para la fila (nada de lo que escribió una persona). Solo al desligar: quedar en
// duda no borra nada, porque puede ser el mismo proyecto. El resto de cachés (path_touch, blame_cache, project_figures…) las
// borra el disparador de `projects` (migración 20261231452500), que además no deja guardar nada leído de jig en la fila desligada.
func purge(ctx context.Context, q *store.Queries, project uuid.UUID, since int64) error {
	for _, del := range []func(context.Context, uuid.UUID) error{
		q.PurgeCodeFiles, q.PurgeCodeIndexState, q.PurgeSymbolFiles, q.PurgeSymbolDefs, q.PurgeTrunkIndex, q.PurgeTrunkIndexState, q.PurgePathCurrent,
		q.PurgeProposalUndos, q.PurgeGallery, q.PurgeFacets, q.PurgeDepsAlerts, q.PurgeDepsFiles, q.PurgeDepsState,
	} {
		if err := del(ctx, project); err != nil {
			return err
		}
	}
	if err := q.PurgeAuthorshipSince(ctx, store.PurgeAuthorshipSinceParams{ProjectID: project, SinceMs: since}); err != nil {
		return err
	}
	if err := q.PurgeVerifyRunsSince(ctx, store.PurgeVerifyRunsSinceParams{ProjectID: project, SinceMs: since}); err != nil {
		return err
	}
	// Los despliegues apuntados desde entonces hablan de @N de otro proyecto. Los entornos y lo anterior se quedan.
	if err := q.PurgeDeploymentsSince(ctx, store.PurgeDeploymentsSinceParams{ProjectID: project, SinceMs: since}); err != nil {
		return err
	}
	if err := q.PurgeJigNoticesSince(ctx, store.PurgeJigNoticesSinceParams{ProjectID: project, Kinds: jigEvents, SinceMs: since}); err != nil {
		return err
	}
	return q.PurgeJigEventsSince(ctx, store.PurgeJigEventsSinceParams{ProjectID: project, Kinds: jigEvents, SinceMs: since})
}

// PurgeReplaced quita todo lo leído de jig para una fila que pasa a otro proyecto de jig (internal/cambiomotor).
func PurgeReplaced(ctx context.Context, q *store.Queries, project uuid.UUID) error {
	return purge(ctx, q, project, 0)
}

// hold deja una fila en duda: privada, con sus copias por debajo y recordando cómo estaba.
func (s *Service) hold(ctx context.Context, p store.Project, created int64, taken bool) error {
	var copies []store.ListPublicCopiesRow
	if p.Visibility == authz.VisPublic {
		var err error
		if copies, err = s.q.ListPublicCopies(ctx, p.ID); err != nil {
			return err
		}
	}
	var held int64
	err := s.tx(ctx, &p.OrgID, func(q *store.Queries) (err error) {
		held, err = q.HoldProject(ctx, store.HoldProjectParams{ID: p.ID, JigdProject: p.JigdProject, SeenMs: created, Taken: taken})
		if err != nil || held == 0 {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &p.OrgID, ActorKind: "system", Action: audit.ProjectJigDoubt, ResourceKind: "project", ResourceID: p.Slug,
			Detail: map[string]any{"antes": p.Visibility, "después": authz.VisPrivate, "proyecto_de_jig": p.JigdProject, "creado_en_jig_ms": created}})
	})
	if err != nil || held == 0 {
		return err
	}
	slog.WarnContext(ctx, "identidad en jig: el proyecto se volvió a crear por fuera; la fila queda en duda", "proyecto_de_jig", p.JigdProject, "id", p.ID)
	s.auditCopies(ctx, copies, authz.VisPrivate)
	if s.OnDoubt != nil {
		s.OnDoubt(ctx, p, created, taken)
	}
	return nil
}

// release vuelve a enlazar la fila con su proyecto de jig, que hoy es `name` con la huella pr (ya comprobada), y la saca de la
// duda o de desligada. Sigue privada.
func (s *Service) release(ctx context.Context, ev audit.Event, p store.Project, name string, pr JigPrint) error {
	ev.OrgID, ev.Action, ev.ResourceKind, ev.ResourceID = &p.OrgID, audit.ProjectJigRelinked, "project", p.Slug
	ev.Detail = map[string]any{"proyecto_de_jig": name, "creado_en_jig_ms": pr.CreatedMs}
	err := s.tx(ctx, &p.OrgID, func(q *store.Queries) error {
		n, err := q.ReleaseProject(ctx, store.ReleaseProjectParams{ID: p.ID, JigdProject: name, CreatedMs: pr.CreatedMs, ProjectID: pr.ID})
		if err != nil || n == 0 {
			return err
		}
		if err := q.ForgetReviewNotes(ctx, p.ID); err != nil {
			return err
		}
		return audit.Write(ctx, q, ev)
	})
	if isUnique(err) {
		return conflict("La organización ya tiene registrado el proyecto de jig «%s».", name)
	}
	return err
}

// RelinkJigProject es «es el mismo proyecto»: vuelve a enlazar una fila en duda o desligada con lo que jig tiene hoy, que debe ser
// lo que la persona vio (seen) y el mismo proyecto de la fila. Solo la administración de la instalación, con su sesión. El
// proyecto sigue privado (abrirlo se vuelve a pedir) y el espejo, pausado.
func (s *Service) RelinkJigProject(ctx context.Context, c Caller, p store.Project, seen int64) error {
	if !c.Actor.Admin || !c.Actor.IsHuman() || c.Actor.Token != nil {
		s.au.Log(ctx, audit.Event{OrgID: &p.OrgID, Action: audit.AccessDenied, ResourceKind: "project", ResourceID: p.Slug, Result: audit.Denied, IP: c.IP,
			Detail: map[string]any{"acción": "volver a enlazar con jig"}}.By(c.Actor))
		return forbidden("Volver a enlazar lo decide la administración de la instalación.")
	}
	name := p.JigdProject
	switch {
	case p.JigdUnlinkedName != nil:
		name = *p.JigdUnlinkedName
	case p.JigdDoubtMs == nil:
		return conflict("No hay nada que decidir en este proyecto.")
	}
	pr, err := s.jigPrint(ctx, name)
	created := pr.CreatedMs
	if err != nil {
		return invalid("jig no contesta: no se cambió nada.")
	}
	if created == 0 {
		return conflict("jig no tiene ahora ningún proyecto «%s».", name)
	}
	if created != seen {
		return conflict("El proyecto de jig volvió a cambiar. Revisa y decide otra vez.")
	}
	if !SameJigPrint(p, pr) {
		return conflict(otherProject, name)
	}
	if err := s.release(ctx, audit.Event{IP: c.IP}.By(c.Actor), p, name, pr); err != nil {
		return err
	}
	s.RefreshHeld(ctx)
	s.Forget()
	s.CheckLater(ctx, name)
	s.ConfirmClosed(ctx, name)
	return nil
}

// UnlinkJigProject es «es otro proyecto»: la fila deja de apuntar a él y recuerda el nombre. No da acceso a nada, así que lo
// decide quien es dueño.
func (s *Service) UnlinkJigProject(ctx context.Context, c Caller, p store.Project, seen int64) error {
	if err := s.must(ctx, c, authz.ProjectArchive, authz.ProjectRes(p), &p.OrgID, "project", p.Slug); err != nil {
		return err
	}
	if p.JigdDoubtMs == nil {
		return conflict("No hay nada que decidir en este proyecto.")
	}
	if *p.JigdDoubtMs != seen {
		return conflict("El proyecto de jig volvió a cambiar. Revisa y decide otra vez.")
	}
	err := s.tx(ctx, &p.OrgID, func(q *store.Queries) error {
		n, err := q.UnlinkProject(ctx, store.UnlinkProjectParams{ID: p.ID, OldName: p.JigdProject, NewName: replacedPrefix + p.ID.String()})
		if err != nil {
			return err
		}
		if n == 0 {
			return conflict("Otra persona ya lo decidió.")
		}
		if err := purge(ctx, q, p.ID, seen); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &p.OrgID, Action: audit.ProjectJigUnlinked, ResourceKind: "project", ResourceID: p.Slug, IP: c.IP,
			Detail: map[string]any{"proyecto_de_jig": p.JigdProject, "creado_en_jig_ms": seen}}.By(c.Actor))
	})
	if err != nil {
		return err
	}
	s.RefreshHeld(ctx)
	s.Forget()
	s.CloseFailed(context.WithoutCancel(ctx), p.JigdProject) // el de jig queda cerrado hasta que las filas que sí son suyas digan otra cosa
	return nil
}

// isInDoubt dice si el error es el de un proyecto en duda.
func isInDoubt(err error) bool { return errors.Is(err, errInDoubt) }
