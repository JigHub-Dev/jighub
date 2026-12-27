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

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/codesearch"
	"jighub/internal/hechos"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/purgados"
	"jighub/internal/reservas"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// ---- archivar y borrar ----

// Archive deja un proyecto como solo lectura (o lo reabre). Es una marca de jighub: jig sigue aceptando `land` de quien tenga acceso por
// su protocolo, así que para detener de verdad el trabajo hay que quitar los permisos de escritura.
func (s *Service) Archive(ctx context.Context, c accounts.Caller, p store.Project, archive bool) (store.Project, error) {
	if !s.Authz.Can(ctx, c.Actor, authz.ProjectArchive, authz.ProjectRes(p)) {
		return p, s.denied(ctx, c, p, authz.ProjectArchive)
	}
	var out store.Project
	act, msg := ActProjectArchive, textos.EntregaFYaArchivado
	err := s.tx(ctx, &p.OrgID, func(q *store.Queries) (err error) {
		by := c.Actor.ID
		if archive {
			out, err = q.ArchiveProject(ctx, store.ArchiveProjectParams{ID: p.ID, ArchivedBy: &by})
		} else {
			act, msg = ActProjectRestore, textos.EntregaFNoArchivado
			if out, err = q.UnarchiveProject(ctx, p.ID); err == nil {
				err = q.ResetProposalStaleNotices(ctx, p.ID)
			}
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return textos.EntregaFFijo(conflict("%s", msg.En(idioma.ES)), msg)
		}
		if err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &p.OrgID, Action: act, ResourceKind: "project", ResourceID: p.Slug, IP: c.IP}.By(c.Actor))
	})
	if err != nil {
		return p, err
	}
	kind := hechos.Archived
	if !archive {
		kind = hechos.Reopened
	}
	hechos.Anotar(ctx, s.Q, out, kind, c.Actor, nil)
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
		return none, dichoF(func(ctx context.Context) string { return textos.EntregaFBorrarEscribe.T(ctx, p.Slug) }, invalid)
	}
	ctx = context.WithoutCancel(ctx) // cerrar la pestaña no corta el borrado a medias
	// Un nombre borrado y vuelto a crear en jig por fuera es otro proyecto: borrar este registro no se lo puede llevar.
	info, err := s.JD.ProjectInfo(ctx, p.JigdProject)
	if err != nil && !jigd.IsNotFound(err) {
		slog.Warn("borrar proyecto: no se pudo comprobar qué hay en jig", "proyecto", p.JigdProject, "error", err)
		return none, textos.EntregaFFijo(conflict("%s", textos.EntregaFNoBorradoSinRespuesta.En(idioma.ES)), textos.EntregaFNoBorradoSinRespuesta)
	}
	del, err := s.confirmSeen(ctx, p, info, seen)
	if err != nil {
		return none, err
	}
	if p.JigdDoubtMs != nil || !accounts.SameJigPrint(p, accounts.JigPrint{ID: info.ProjectID, CreatedMs: info.CreatedUnixMs}) {
		return none, dichoF(func(ctx context.Context) string { return textos.EntregaFRecreado.T(ctx, p.JigdProject) }, conflict)
	}
	rows, err := s.Q.ListProjectsByJigdName(rls.Maintenance(ctx, "borrar en jig afecta a toda organización que lo tenga registrado"), p.JigdProject) // idioma: no, motivo interno de RLS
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
			return none, dichoF(func(ctx context.Context) string { return textos.EntregaFOtraOrgRegistrado.T(ctx, p.JigdProject) }, conflict)
		}
	}
	// El id confirmado se anota antes de borrar: si jig borra y jighub no llega a terminar, jig ya no lo da y la pantalla no
	// tendría qué mandar al repetir.
	for _, row := range unnoted {
		err := s.tx(rls.WithOrg(ctx, row.OrgID), &row.OrgID, func(q *store.Queries) error {
			return q.SetProjectJigdCreated(rls.WithOrg(ctx, row.OrgID), store.SetProjectJigdCreatedParams{ID: row.ID, CreatedMs: info.CreatedUnixMs, ProjectID: info.ProjectID})
		})
		if err != nil {
			return none, textos.EntregaFCon(fmt.Errorf("%s%w", textos.EntregaFNoBorradoAnotarProyecto.T(textos.EntregaAES(), p.JigdProject), err), func(ctx context.Context) string {
				return textos.EntregaFNoBorradoAnotarProyecto.T(ctx, p.JigdProject) + idioma.Mensaje(ctx, err)
			})
		}
	}
	// Quién pagará la copia se anota antes de borrar: después ya no habría forma segura de saberlo. El `id` de la petición sale de
	// la anotación, así que repetir un borrado cortado recibe de jig la misma respuesta, con la copia.
	jctx := jigd.WithIdentity(del, jigd.Identity{Handle: c.Actor.Handle})
	var note store.DeletedBackup
	var fresh bool
	if s.Space != nil {
		if note, fresh, err = s.Space.ExpectCopy(ctx, p); err != nil {
			return none, textos.EntregaFCon(fmt.Errorf("%s%w", textos.EntregaFNoBorradoAnotarCopia.T(textos.EntregaAES(), p.JigdProject), err), func(ctx context.Context) string {
				return textos.EntregaFNoBorradoAnotarCopia.T(ctx, p.JigdProject) + idioma.Mensaje(ctx, err)
			})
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
			return res, textos.EntregaFCon(fmt.Errorf("%s%w", textos.EntregaFBorradoSinCopia.T(textos.EntregaAES(), p.JigdProject), err), func(ctx context.Context) string {
				return textos.EntregaFBorradoSinCopia.T(ctx, p.JigdProject) + idioma.Mensaje(ctx, err)
			})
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
	// Con jig por red, los tokens ya entregados para este nombre lo alcanzan hasta que caducan: nadie lo vuelve a usar antes.
	if n, ok := s.JD.(interface{ CanStream() bool }); ok && n.CanStream() {
		detail[reservas.CoolingDetail] = true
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
			return res, textos.EntregaFCon(fmt.Errorf("%s%w", textos.EntregaFBorradoSinQuitar.T(textos.EntregaAES(), p.JigdProject, res.Backup.String()), err), func(ctx context.Context) string {
				return textos.EntregaFBorradoSinQuitar.T(ctx, p.JigdProject, res.Backup.String()) + idioma.Mensaje(ctx, err)
			})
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
		return dichoF(func(ctx context.Context) string {
			return textos.EntregaFNoBorradoGente.T(ctx, p.Slug, strings.Join(folders, ", "))
		}, conflict)
	case jigd.IsBusy(err):
		return dichoF(func(ctx context.Context) string { return textos.EntregaFNoBorradoOcupado.T(ctx, p.Slug) }, conflict)
	case errors.Is(err, jigd.ErrUnavailable):
		return textos.EntregaFFijo(conflict("%s", textos.EntregaFNoSabemosSiBorro.En(idioma.ES)), textos.EntregaFNoSabemosSiBorro)
	case errors.As(err, &je) && je.Code == "Forbidden":
		slog.Error("borrar proyecto: jigd no deja a jighub borrar; el emisor necesita el alcance admin del proyecto", "proyecto", p.Slug, "error", err)
		return textos.EntregaFFijo(conflict("%s", textos.EntregaFSinPermisoBorrar.En(idioma.ES)), textos.EntregaFSinPermisoBorrar)
	case errors.As(err, &je):
		return dichoF(func(ctx context.Context) string { return textos.EntregaFNoBorradoNada.T(ctx) + jigd.PlainIn(ctx, err) }, conflict)
	}
	return fmt.Errorf("no se pudo borrar en jig: %w", err) // idioma: no, error interno
}

// confirmSeen dice si la confirmación todavía vale para p: lo que el dueño vio (`seen`) es el proyecto que hoy tiene el nombre,
// según `info` y según jighub, y si jig sabe comprobarlo, viene el id. Devuelve el contexto con lo que jig comprobará al borrar.
func (s *Service) confirmSeen(ctx context.Context, p store.Project, info jigd.Info, seen string) (context.Context, error) {
	if seen != "" && (info.ProjectID != "" && info.ProjectID != seen || p.JigdProjectID != nil && *p.JigdProjectID != seen) {
		return ctx, anotherByThatName(p)
	}
	del, err := s.JD.ExpectProject(ctx, seen)
	if errors.Is(err, jigd.ErrNoExpectedID) {
		return ctx, textos.EntregaFFijo(conflict("%s", textos.EntregaFNoBorradoSinVisto.En(idioma.ES)), textos.EntregaFNoBorradoSinVisto)
	} else if err != nil {
		slog.Warn("borrar proyecto: no se pudo preguntar qué comprueba jig", "proyecto", p.JigdProject, "error", err)
		return ctx, textos.EntregaFFijo(conflict("%s", textos.EntregaFNoBorradoSinRespuesta.En(idioma.ES)), textos.EntregaFNoBorradoSinRespuesta)
	}
	return del, nil
}

// CheckSeen hace sin borrar nada la comprobación de `seen` que hace Delete. Es para quien borra varios seguidos: se miran todos
// antes, y si la confirmación de uno ya no vale no cae ninguno.
func (s *Service) CheckSeen(ctx context.Context, p store.Project, seen string) error {
	info, err := s.JD.ProjectInfo(ctx, p.JigdProject)
	if err != nil && !jigd.IsNotFound(err) {
		slog.Warn("borrar proyecto: no se pudo comprobar qué hay en jig", "proyecto", p.JigdProject, "error", err)
		return textos.EntregaFFijo(conflict("%s", textos.EntregaFNoBorradoSinRespuesta.En(idioma.ES)), textos.EntregaFNoBorradoSinRespuesta)
	}
	_, err = s.confirmSeen(ctx, p, info, seen)
	return err
}

func anotherByThatName(p store.Project) error {
	return dichoF(func(ctx context.Context) string { return textos.EntregaFOtroConEseNombre.T(ctx, p.JigdProject) }, conflict)
}

func (s *Service) denied(ctx context.Context, c accounts.Caller, p store.Project, act authz.Action) error {
	_ = audit.Record(ctx, s.Q, audit.Event{OrgID: &p.OrgID, Action: audit.AccessDenied, ResourceKind: "project", ResourceID: p.Slug, Result: audit.Denied, IP: c.IP,
		Detail: map[string]any{"acción": string(act)}}.By(c.Actor)) // idioma: no (clave de auditoría)
	return textos.EntregaFFijo(forbidden(textos.EntregaFSoloDueno.En(idioma.ES)), textos.EntregaFSoloDueno)
}

// Sweep limpia lo que un corte dejó en la carpeta de trabajo y deshace las altas desde plantilla que no terminaron. Lo corre la
// cola.
func (s *Service) Sweep(ctx context.Context) {
	s.sweepWorkDir()
	if s.SweepFiles != nil {
		s.SweepFiles(ctx)
	}
	s.sweepWrites(ctx) // lo último: borrar en jig es lento y no puede dejar sin correr lo demás
}

// sweepWorkDir borra de importaciones/ todo lo que no sea el repositorio temporal de un envío en marcha. Manda lo que hay en la
// carpeta: así no queda nada fuera, por mucho que haya.
func (s *Service) sweepWorkDir() {
	_ = os.RemoveAll(filepath.Join(s.WorkDir, "espejos")) // clones de cuando había espejos entrantes: nadie más los borra
	root := filepath.Join(s.WorkDir, "importaciones")
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), pushDirPrefix) { // un envío en marcha
			if fi, err := e.Info(); err == nil && time.Since(fi.ModTime()) < pushLeftover {
				continue
			}
		}
		_ = os.RemoveAll(filepath.Join(root, e.Name())) // de un enlace se borra él, no a donde apunta
	}
}
