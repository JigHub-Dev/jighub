package onboarding

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/codesearch"
	"jighub/internal/jigd"
	"jighub/internal/purgados"
	"jighub/internal/quota"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// CanSeeImport dice si esa cuenta puede ver (y manejar) una importación: quien la pidió y quien puede crear proyectos en la organización.
func (s *Service) CanSeeImport(ctx context.Context, actor authz.Actor, imp store.ProjectImport) bool {
	if actor.IsAnonymous() {
		return false
	}
	if imp.RequestedBy != nil && *imp.RequestedBy == actor.ID {
		return true
	}
	return s.Authz.Can(ctx, actor, authz.OrgProjectCreate, authz.OrgRes(imp.OrgID))
}

func (s *Service) loadManaged(ctx context.Context, c accounts.Caller, id uuid.UUID) (store.ProjectImport, error) {
	imp, err := s.Q.GetImport(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !s.CanSeeImport(ctx, c.Actor, imp)) {
		return store.ProjectImport{}, &accounts.Error{Kind: accounts.KindNotFound, Msg: "Esa importación no existe."}
	}
	return imp, err
}

// Resume vuelve a poner en la cola una importación que falló. Si falló por el token, `token` trae uno nuevo. Sigue donde se quedó:
// un clon completo no se baja otra vez.
func (s *Service) Resume(ctx context.Context, c accounts.Caller, id uuid.UUID, token string) (store.ProjectImport, error) {
	if err := s.gitImport(); err != nil {
		return store.ProjectImport{}, err
	}
	imp, err := s.loadManaged(ctx, c, id)
	if err != nil {
		return imp, err
	}
	if imp.State != StFailed {
		return imp, conflict("Solo se reanuda una importación que falló.")
	}
	if s.Enqueue == nil {
		return imp, errors.New("la cola de trabajos no está conectada")
	}
	token, err = cleanToken(token)
	if err != nil {
		return imp, err
	}
	if imp.SshPublicKey != "" {
		if token != "" {
			return imp, invalid("Por ssh no se usa token.")
		}
		if imp.SshKeySealed == nil {
			return imp, conflict("La llave de esta importación ya se borró. Empieza una importación nueva.")
		}
	}
	var sealed []byte
	var expires pgtype.Timestamptz
	if token != "" {
		if sealed, err = s.seal(id, token); err != nil {
			return imp, err
		}
		expires = pgtype.Timestamptz{Time: s.now().Add(tokenTTL), Valid: true}
	}
	keep, back, err := s.spendDaily(ctx, c.Actor.ID)
	if err != nil {
		return imp, err
	}
	defer back()
	source := imp.SourceUrl
	if token != "" { // un token nuevo sobre una dirección que quizá se guardó sin «.git», cuando aún no había con qué preguntar
		if u, err := s.Policy.Check(ctx, source); err == nil {
			if full := s.Policy.withGitSuffix(ctx, u, token, "git-upload-pack"); full != u {
				source = Remote(full)
			}
		}
	}
	ctx = rls.WithOrg(ctx, imp.OrgID)
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return imp, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "SELECT set_config('jighub.org_id', $1, true)", imp.OrgID.String()); err != nil {
		return imp, err
	}
	q := store.New(tx)
	// Una importación fallida no ocupa plaza ni nombre: al reanudarla vuelve a pedirlos. La que aún tiene algo escrito en jig ya
	// ocupa su plaza.
	slots := 1
	if _, err := q.GetImportWrite(ctx, id); err == nil {
		slots = 0
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return imp, err
	}
	if err := s.Quota.Check(ctx, q, imp.OrgID, quota.Projects, slots); err != nil {
		_ = tx.Rollback(ctx)
		return imp, s.quotaRefused(ctx, c, err)
	}
	if held, err := q.ReservationLive(ctx, store.ReservationLiveParams{OrgID: imp.OrgID, Slug: imp.Slug, JigdProject: imp.JigdProject}); err != nil {
		return imp, err
	} else if held {
		return imp, conflict("Se está creando otro proyecto con el nombre «%s». Espera a que termine o elige otro.", imp.Slug)
	}
	out, err := q.ResumeImport(ctx, store.ResumeImportParams{ID: id, TokenSealed: sealed, TokenExpiresAt: expires})
	if errors.Is(err, pgx.ErrNoRows) {
		return imp, conflict("Esa importación ya no está en estado de reanudar.")
	}
	if err != nil {
		return imp, err
	}
	if source != imp.SourceUrl {
		if _, err := tx.Exec(ctx, "UPDATE project_imports SET source_url = $2 WHERE id = $1", id, source); err != nil {
			return imp, err
		}
		out.SourceUrl = source
	}
	if err := audit.Write(ctx, q, audit.Event{OrgID: &imp.OrgID, Action: "project.import.resumed", ResourceKind: "import", ResourceID: id.String(), IP: c.IP,
		Detail: map[string]any{"con_token_nuevo": token != ""}}.By(c.Actor)); err != nil {
		return imp, err
	}
	if err := s.Enqueue(ctx, tx, id); err != nil {
		return imp, err
	}
	if err := tx.Commit(ctx); err != nil {
		return out, err
	}
	keep()
	return out, nil
}

// LaunchImport pone en la cola una importación por ssh cuando ya se pegó su clave pública en el servidor de git.
func (s *Service) LaunchImport(ctx context.Context, c accounts.Caller, id uuid.UUID) error {
	if err := s.gitImport(); err != nil {
		return err
	}
	imp, err := s.loadManaged(ctx, c, id)
	if err != nil {
		return err
	}
	if imp.State != StAwaitingKey {
		return conflict("Esa importación ya no está esperando la llave.")
	}
	if s.Enqueue == nil {
		return errors.New("la cola de trabajos no está conectada")
	}
	ctx = rls.WithOrg(ctx, imp.OrgID)
	org, err := s.Q.GetOrg(ctx, imp.OrgID)
	if err != nil {
		return err
	}
	if err := s.mayCreate(ctx, c, org); err != nil {
		return err
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "SELECT set_config('jighub.org_id', $1, true)", imp.OrgID.String()); err != nil {
		return err
	}
	q := store.New(tx)
	if _, err := q.LaunchImport(ctx, id); errors.Is(err, pgx.ErrNoRows) {
		return conflict("Esa importación ya no está esperando la llave.")
	} else if err != nil {
		return err
	}
	if err := audit.Write(ctx, q, audit.Event{OrgID: &imp.OrgID, Action: ActImportLaunched, ResourceKind: "import", ResourceID: id.String(), IP: c.IP}.By(c.Actor)); err != nil {
		return err
	}
	if err := s.Enqueue(ctx, tx, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Cancel detiene una importación que todavía no empezó a escribir en jig (o descarta una por ssh que falló, borrando su llave). Una vez
// que jig escribe, ya no se puede cancelar: se haría a medias y el proyecto quedaría en jig sin registro en jighub.
func (s *Service) Cancel(ctx context.Context, c accounts.Caller, id uuid.UUID) error {
	imp, err := s.loadManaged(ctx, c, id)
	if err != nil {
		return err
	}
	switch imp.State {
	case StAwaitingKey, StQueued, StCloning:
	case StFailed:
		return s.discard(ctx, c, imp)
	case StImporting, StRegistering:
		return conflict("jig ya está escribiendo el proyecto: no se puede cancelar a medias. Termina en un momento.")
	default:
		return conflict("Esa importación ya terminó.")
	}
	if _, err := s.Q.RequestImportCancel(ctx, id); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return conflict("Esa importación ya terminó.")
		}
		return err
	}
	if imp.State == StQueued || imp.State == StAwaitingKey {
		s.finishFail(ctx, imp, &Failure{Code: CodeCanceled, Permanent: true, Msg: "Importación cancelada."})
	}
	return nil
}

// discard cierra una importación por ssh que falló: borra su llave y lo que se haya traído.
func (s *Service) discard(ctx context.Context, c accounts.Caller, imp store.ProjectImport) error {
	ctx = rls.WithOrg(ctx, imp.OrgID)
	if _, err := s.Q.DiscardImport(ctx, imp.ID); errors.Is(err, pgx.ErrNoRows) {
		return conflict("Esa importación ya terminó.")
	} else if err != nil {
		return err
	}
	s.dropClone(ctx, imp.ID)
	return audit.Record(ctx, s.Q, audit.Event{OrgID: &imp.OrgID, Action: ActImportCanceled, ResourceKind: "import", ResourceID: imp.ID.String(), IP: c.IP}.By(c.Actor))
}

// Authors son los autores de la historia con la cuenta que los reclama por un correo verificado.
type Authors struct {
	Rows    []store.ListImportAuthorsRow
	Matched int
}

// ImportAuthors lista los autores de una importación y cuántos ya corresponden a una cuenta.
func (s *Service) ImportAuthors(ctx context.Context, id uuid.UUID) (Authors, error) {
	rows, err := s.Q.ListImportAuthors(ctx, id)
	out := Authors{Rows: rows}
	for _, r := range rows {
		if r.UserID != nil {
			out.Matched++
		}
	}
	return out, err
}

// ---- archivar y borrar ----

// Archive deja un proyecto como solo lectura (o lo reabre). Es una marca de jighub: jig sigue aceptando `land` de quien tenga acceso por
// su protocolo, así que para detener de verdad el trabajo hay que quitar los permisos de escritura.
func (s *Service) Archive(ctx context.Context, c accounts.Caller, p store.Project, archive bool) (store.Project, error) {
	if !s.Authz.Can(ctx, c.Actor, authz.ProjectVisibility, authz.ProjectRes(p)) {
		return p, s.denied(ctx, c, p, authz.ProjectVisibility)
	}
	var out store.Project
	act, msg := ActProjectArchive, "El proyecto ya está archivado."
	err := s.tx(ctx, &p.OrgID, func(q *store.Queries) (err error) {
		by := c.Actor.ID
		if archive {
			out, err = q.ArchiveProject(ctx, store.ArchiveProjectParams{ID: p.ID, ArchivedBy: &by})
		} else {
			act, msg = ActProjectRestore, "El proyecto no está archivado."
			out, err = q.UnarchiveProject(ctx, p.ID)
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return conflict("%s", msg)
		}
		if err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &p.OrgID, Action: act, ResourceKind: "project", ResourceID: p.Slug, IP: c.IP}.By(c.Actor))
	})
	if err != nil {
		return p, err
	}
	return out, nil
}

// Delete borra el proyecto en jig (con su historia, tras el respaldo que toma jig si le cabe) y en jighub (con todo lo que guarda sobre él: índice,
// conversación, issues, etiquetas, accesos), si quien pide es dueño de la organización y escribió el nombre. No hay vuelta atrás. jig va
// primero: si se niega, no cambia nada; si borra y jighub falla después, repetir lo termina.
//
// seen es el id de jig del proyecto que el dueño vio al confirmar; viaja con esa confirmación y no se lee aquí. Si ya no es el
// de ese nombre no se borra nada. A jig se le manda solo ese id, sin las puntas que manda el deshacer de una importación: el
// dueño quiere borrar ese proyecto tenga lo que tenga (docs/DECISIONES.md).
func (s *Service) Delete(ctx context.Context, c accounts.Caller, p store.Project, typed, seen string) (jigd.Deleted, error) {
	var none jigd.Deleted
	if !s.Authz.Can(ctx, c.Actor, authz.ProjectDelete, authz.ProjectRes(p)) {
		return none, s.denied(ctx, c, p, authz.ProjectDelete)
	}
	if strings.TrimSpace(typed) != p.Slug {
		return none, invalid("Para borrar, escribe el nombre del proyecto exactamente: «%s».", p.Slug)
	}
	ctx = context.WithoutCancel(ctx) // cerrar la pestaña no corta el borrado a medias
	// Un nombre borrado y vuelto a crear en jig por fuera es otro proyecto: borrar este registro no se lo puede llevar.
	info, err := s.JD.ProjectInfo(ctx, p.JigdProject)
	if err != nil && !jigd.IsNotFound(err) {
		slog.Warn("borrar proyecto: no se pudo comprobar qué hay en jig", "proyecto", p.JigdProject, "error", err)
		return none, conflict("No se borró nada: el proyecto no contesta. Vuelve a intentarlo en unos minutos.")
	}
	del, err := s.confirmSeen(ctx, p, info, seen)
	if err != nil {
		return none, err
	}
	if p.JigdDoubtMs != nil || !accounts.SameJigPrint(p, accounts.JigPrint{ID: info.ProjectID, CreatedMs: info.CreatedUnixMs}) {
		return none, conflict("No se borró nada: «%s» de jig se volvió a crear por fuera de jighub. Primero hay que decidir si es el mismo proyecto o es otro.", p.JigdProject)
	}
	rows, err := s.Q.ListProjectsByJigdName(rls.Maintenance(ctx, "borrar en jig afecta a toda organización que lo tenga registrado"), p.JigdProject)
	if err != nil {
		return none, err
	}
	// Las filas de este mismo proyecto de jig. Una en duda, o que registró el de antes, ni se borra ni manda sobre el de ahora.
	ours := map[uuid.UUID][]uuid.UUID{}
	jigIDs := map[uuid.UUID]string{} // por fila, para la lista de lo eliminado
	var unnoted []store.Project      // las que aún no tienen anotado el id de jig
	for _, row := range rows {
		if row.JigdDoubtMs == nil && accounts.SameJigPrint(row, accounts.JigPrint{ID: info.ProjectID, CreatedMs: info.CreatedUnixMs}) {
			ours[row.OrgID] = append(ours[row.OrgID], row.ID)
			jigIDs[row.ID] = info.ProjectID
			if row.JigdProjectID != nil { // jig puede no tenerlo ya
				jigIDs[row.ID] = *row.JigdProjectID
			} else if info.ProjectID != "" {
				unnoted = append(unnoted, row)
			}
		}
	}
	// En jig es un solo proyecto aunque lo tengan registrado varias organizaciones: hace falta ser dueño de todas.
	for org := range ours {
		if org != p.OrgID && !s.Authz.Can(rls.WithOrg(ctx, org), c.Actor, authz.OrgSettings, authz.OrgRes(org)) {
			return none, conflict("Otra organización también tiene registrado «%s» de jig: solo puede borrarlo quien sea dueño de las dos.", p.JigdProject)
		}
	}
	// El id confirmado se anota antes de borrar: si jig borra y jighub no llega a terminar, jig ya no lo da y la pantalla no
	// tendría qué mandar al repetir.
	for _, row := range unnoted {
		err := s.tx(rls.WithOrg(ctx, row.OrgID), &row.OrgID, func(q *store.Queries) error {
			return q.SetProjectJigdCreated(rls.WithOrg(ctx, row.OrgID), store.SetProjectJigdCreatedParams{ID: row.ID, CreatedMs: info.CreatedUnixMs, ProjectID: info.ProjectID})
		})
		if err != nil {
			return none, fmt.Errorf("no se borró «%s»: no se pudo anotar qué proyecto de jig es: %w", p.JigdProject, err)
		}
	}
	// Quién pagará la copia se anota antes de borrar: después ya no habría forma segura de saberlo. El `id` de la petición sale de
	// la anotación, así que repetir un borrado cortado recibe de jig la misma respuesta, con la copia.
	jctx := jigd.WithIdentity(del, jigd.Identity{Handle: c.Actor.Handle})
	var note store.DeletedBackup
	var fresh bool
	if s.Space != nil {
		if note, fresh, err = s.Space.ExpectCopy(ctx, p); err != nil {
			return none, fmt.Errorf("no se borró «%s»: no se pudo anotar quién pagará su copia: %w", p.JigdProject, err)
		}
		jctx = jigd.WithRequestID(jctx, "borrar-"+note.ID.String())
	}
	res, err := s.JD.ProjectDelete(jctx, p.JigdProject, p.JigdProject, c.Actor.Handle)
	gone := jigd.IsNotFound(err) || jigd.ExpectedGone(err) // ya lo borró un intento anterior
	if err != nil && !gone {
		var je *jigd.Error
		// jig contestó que no, o la petición no llegó a salir: no hay copia.
		if fresh && (errors.As(err, &je) || errors.Is(err, jigd.ErrUnavailable)) && !jigd.MaybeDone(err) {
			if derr := s.Space.DropCopy(ctx, note.ID); derr != nil {
				slog.Warn("queda anotada una copia que jig no llegó a hacer", "proyecto", p.JigdProject, "error", derr)
			}
		}
		return none, deleteRefused(p, err)
	}
	// Un proyecto nuevo con este nombre no hereda la lista de archivos, ni siquiera de una lectura que termine después.
	codesearch.Forget(p.JigdProject)
	defer codesearch.Forget(p.JigdProject)
	if s.Space != nil && !gone {
		var err error
		switch {
		case res.BackupSkipped != "":
			err = s.Space.DropCopy(ctx, note.ID)
		case res.Backup.Confirmed() && res.Backup.ExpiresMs > 0: // sin caducidad no se sabría cuál es: no la paga nadie
			err = s.Space.ConfirmCopy(ctx, note, *res.Backup.Bytes, res.Backup.ExpiresMs)
		}
		if err != nil { // jighub conserva el proyecto, y su nombre, hasta que quede anotada
			return res, fmt.Errorf("jig ya borró «%s» pero jighub no pudo anotar su copia; repite el borrado: %w", p.JigdProject, err)
		}
	}
	slog.Warn("proyecto borrado en jig", "proyecto", p.JigdProject, "respaldo", res.Backup.String(), "avisos", res.Warnings, "por", c.Actor.Handle)
	detail := map[string]any{"jigd": p.JigdProject, "respaldo": res.Backup.String()}
	if res.BackupSkipped != "" {
		detail["sin_respaldo"] = res.BackupSkipped
	}
	if len(res.Warnings) > 0 {
		detail["restos_en_jig"] = res.Warnings
	}
	if gone {
		detail["jigd_ya_no_lo_tenia"] = true
	}
	for org, ids := range ours {
		err := s.tx(rls.WithOrg(ctx, org), &org, func(q *store.Queries) error {
			deleted, err := q.DeleteProjectsByJigdName(ctx, store.DeleteProjectsByJigdNameParams{OrgID: org, JigdProject: p.JigdProject, Ids: ids})
			if err != nil {
				return err
			}
			var listed []purgados.Entry
			for _, row := range deleted {
				if err := audit.Write(ctx, q, audit.Event{OrgID: &org, Action: ActProjectDeleted, ResourceKind: "project", ResourceID: row.Slug, IP: c.IP, Detail: detail}.By(c.Actor)); err != nil {
					return err
				}
				listed = append(listed, purgados.NewProjectGone(row.ID, jigIDs[row.ID]))
			}
			// Al final: si no se puede apuntar, no se borra (un respaldo anterior lo devolvería).
			return s.Purged.Record(ctx, q, listed...)
		})
		if err != nil {
			return res, fmt.Errorf("jig ya borró «%s» (respaldo en %s) pero jighub no pudo quitarlo; repite el borrado: %w", p.JigdProject, res.Backup, err)
		}
	}
	if s.RemoveFiles != nil {
		s.RemoveFiles(p.ID) // los de otras organizaciones que lo tenían registrado los recoge el barrido
	}
	return res, nil
}

// deleteRefused explica por qué jig no borró y qué hacer. En todos los casos en que jig contesta, no cambió nada.
func deleteRefused(p store.Project, err error) error {
	var je *jigd.Error
	var shut *jigd.ClosedGate
	switch folders := jigd.BusyFolders(err); {
	case errors.As(err, &shut): // congelado: antes que el Forbidden, que habla de permisos
		return conflict("%s", shut.Motivo)
	case jigd.DeleteRefusal(err) == "project_mismatch":
		return anotherByThatName(p)
	case len(folders) > 0:
		return conflict("No se borró nada: hay gente o agentes trabajando en «%s» (%s). Espera a que terminen y vuelve a intentarlo. Si al liberar una carpeta dice que no cabe, quita antes de ella los archivos nuevos.", p.Slug, strings.Join(folders, ", "))
	case jigd.IsBusy(err):
		return conflict("No se borró nada: «%s» está ocupado probando u ordenando sus cambios. Vuelve a intentarlo en unos minutos.", p.Slug)
	case errors.Is(err, jigd.ErrUnavailable):
		return conflict("El proyecto no contestó y no sabemos si llegó a borrarse. Vuelve a intentarlo: si ya estaba borrado, desaparecerá de la lista.")
	case errors.As(err, &je) && je.Code == "Forbidden":
		slog.Error("borrar proyecto: jigd no deja a jighub borrar; el emisor necesita el alcance admin del proyecto (docs/PROYECTOS.md)", "proyecto", p.Slug, "error", err)
		return conflict("No se borró nada: esta instalación no tiene permiso para borrar proyectos. Avisa a quien la administra.")
	case errors.As(err, &je):
		return conflict("No se borró nada. %s", jigd.Plain(err))
	}
	return fmt.Errorf("no se pudo borrar en jig: %w", err)
}

// confirmSeen dice si la confirmación todavía vale para p: lo que el dueño vio (`seen`) es el proyecto que hoy tiene el nombre,
// según `info` y según jighub, y si jig sabe comprobarlo, viene el id. Devuelve el contexto con lo que jig comprobará al borrar.
func (s *Service) confirmSeen(ctx context.Context, p store.Project, info jigd.Info, seen string) (context.Context, error) {
	if seen != "" && (info.ProjectID != "" && info.ProjectID != seen || p.JigdProjectID != nil && *p.JigdProjectID != seen) {
		return ctx, anotherByThatName(p)
	}
	del, err := s.JD.ExpectProject(ctx, seen)
	if errors.Is(err, jigd.ErrNoExpectedID) {
		return ctx, conflict("No se borró nada: la confirmación no dice qué proyecto viste. Vuelve a abrir esta página y confirma otra vez.")
	} else if err != nil {
		slog.Warn("borrar proyecto: no se pudo preguntar qué comprueba jig", "proyecto", p.JigdProject, "error", err)
		return ctx, conflict("No se borró nada: el proyecto no contesta. Vuelve a intentarlo en unos minutos.")
	}
	return del, nil
}

// CheckSeen hace sin borrar nada la comprobación de `seen` que hace Delete. Es para quien borra varios seguidos: se miran todos
// antes, y si la confirmación de uno ya no vale no cae ninguno.
func (s *Service) CheckSeen(ctx context.Context, p store.Project, seen string) error {
	info, err := s.JD.ProjectInfo(ctx, p.JigdProject)
	if err != nil && !jigd.IsNotFound(err) {
		slog.Warn("borrar proyecto: no se pudo comprobar qué hay en jig", "proyecto", p.JigdProject, "error", err)
		return conflict("No se borró nada: el proyecto no contesta. Vuelve a intentarlo en unos minutos.")
	}
	_, err = s.confirmSeen(ctx, p, info, seen)
	return err
}

func anotherByThatName(p store.Project) error {
	return conflict("No se borró nada: en jig hay ahora otro proyecto con el nombre «%s», no el que viste al confirmar.", p.JigdProject)
}

func (s *Service) denied(ctx context.Context, c accounts.Caller, p store.Project, act authz.Action) error {
	_ = audit.Record(ctx, s.Q, audit.Event{OrgID: &p.OrgID, Action: audit.AccessDenied, ResourceKind: "project", ResourceID: p.Slug, Result: audit.Denied, IP: c.IP,
		Detail: map[string]any{"acción": string(act)}}.By(c.Actor))
	return forbidden("Solo quien es dueño del proyecto puede hacer eso, y tiene que ser una persona.")
}

// Sweep borra los tokens y llaves vencidos o ya inútiles y las carpetas de trabajo de importaciones terminadas hace más de un día, y
// descarta las que llevan un día esperando que se pegue su llave. Lo corre la cola.
func (s *Service) Sweep(ctx context.Context) {
	stale, err := s.Q.ListImportsAwaitingKeySince(ctx, pgtype.Timestamptz{Time: s.now().Add(-keyWait), Valid: true})
	if err != nil {
		slog.Warn("importar: no se pudo mirar las que esperan llave", "error", err)
	}
	for _, imp := range stale {
		s.finishFail(ctx, imp, &Failure{Code: CodeCanceled, Permanent: true, Msg: "Pasó un día sin añadir la clave pública: la importación se descartó."})
	}
	if _, err := s.Q.PurgeImportKeys(ctx); err != nil {
		slog.Warn("importar: no se pudieron purgar las llaves", "error", err)
	}
	if n, err := s.Q.PurgeImportTokens(ctx); err != nil {
		slog.Warn("importar: no se pudieron purgar los tokens", "error", err)
	} else if n > 0 {
		slog.Info("importar: tokens borrados", "cantidad", n)
	}
	s.sweepImports(ctx) // respeta el clon de lo que todavía hay que demostrar
	s.sweepMirrors(ctx)
	if s.SweepFiles != nil {
		s.SweepFiles(ctx)
	}
	s.sweepWrites(ctx) // lo último: borrar en jig es lento y no puede dejar sin correr lo demás
}

// sweepImports borra de importaciones/ todo lo que no sea de una importación viva (sin terminar, o fallida hace menos de un día).
// Manda lo que hay en la carpeta y no una lista de terminadas: así no queda nada fuera, por muchas que haya.
func (s *Service) sweepImports(ctx context.Context) {
	root := filepath.Join(s.WorkDir, "importaciones")
	entries, err := os.ReadDir(root) // antes de preguntar cuáles viven: la fila existe antes que su carpeta
	if err != nil {
		return
	}
	live, err := s.Q.ListLiveImportIDs(ctx)
	if err != nil {
		return
	}
	keep := map[string]bool{}
	for _, id := range live {
		keep[id.String()] = true
	}
	for _, e := range entries {
		if keep[e.Name()] {
			continue
		}
		if id, err := uuid.Parse(e.Name()); err == nil && id.String() == e.Name() {
			s.dropClone(ctx, id)
			continue
		}
		if strings.HasPrefix(e.Name(), wikiDirPrefix) { // una wiki que se está leyendo; la que quedó de un corte sale después
			if fi, err := e.Info(); err == nil && time.Since(fi.ModTime()) < time.Hour {
				continue
			}
		}
		if strings.HasPrefix(e.Name(), pushDirPrefix) { // un envío en marcha
			if fi, err := e.Info(); err == nil && time.Since(fi.ModTime()) < pushLeftover {
				continue
			}
		}
		_ = os.RemoveAll(filepath.Join(root, e.Name())) // de un enlace se borra él, no a donde apunta
	}
}

// sweepMirrors borra los clones de espejos que ya no existen (se desactivaron o su proyecto se borró).
func (s *Service) sweepMirrors(ctx context.Context) {
	live, err := s.Q.ListMirrorIDs(ctx)
	if err != nil {
		return
	}
	keep := map[string]bool{}
	for _, id := range live {
		keep[id.String()+".git"] = true
	}
	entries, err := os.ReadDir(filepath.Join(s.WorkDir, "espejos"))
	if err != nil {
		return
	}
	for _, e := range entries {
		if !keep[e.Name()] {
			_ = os.RemoveAll(filepath.Join(s.WorkDir, "espejos", e.Name()))
		}
	}
}
