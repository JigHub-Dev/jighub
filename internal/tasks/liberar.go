package tasks

// Liberar espacio a mano: borrar las ejecuciones terminadas antiguas, o solo sus archivos (docs/diseno/TAREAS-EN-RUNNERS.md,
// «Liberar espacio»). Es para siempre y lo hace una persona que administra, con su sesión; un token solo mira cuánto saldría.

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/purgados"
	"jighub/internal/store"
)

// freeBatch es cuántas ejecuciones se llevan de una vez; con más, se repite.
const freeBatch = 500

// Cleanup es lo que se borraría o se borró: las terminadas pedidas hace más de Days días (con FilesOnly, solo sus archivos y solo
// las que tienen).
type Cleanup struct {
	Days                int
	FilesOnly           bool
	Runs, Files         int
	FileBytes, LogBytes int64
}

// Bytes es lo que se libera: con FilesOnly el registro se queda.
func (c Cleanup) Bytes() int64 {
	if c.FilesOnly {
		return c.FileBytes
	}
	return c.FileBytes + c.LogBytes
}

// Batch es cuántas ejecuciones se llevan de una vez.
func (Cleanup) Batch() int { return freeBatch }

func checkDays(days int) error {
	if days < 0 || days > MaxRunDays {
		return invalid("Los días van de 0 a 365.")
	}
	return nil
}

func cutoff(days int) time.Time { return time.Now().Add(-time.Duration(days) * 24 * time.Hour) }

func sumCleanup(ctx context.Context, q *store.Queries, project uuid.UUID, before time.Time, days int, filesOnly bool) (Cleanup, error) {
	n, err := q.SumCleanupTaskRuns(ctx, store.SumCleanupTaskRunsParams{ProjectID: project, Before: stamp(before), FilesOnly: filesOnly})
	return Cleanup{Days: days, FilesOnly: filesOnly, Runs: int(n.Runs), Files: int(n.Files), FileBytes: n.FileBytes, LogBytes: n.LogBytes}, err
}

// CleanupPreview dice cuánto saldría, sin borrar nada ni mirar permisos: quien llama ya comprobó que se administra el proyecto.
func (s *Runs) CleanupPreview(ctx context.Context, p store.Project, days int, filesOnly bool) (Cleanup, error) {
	if err := checkDays(days); err != nil {
		return Cleanup{}, err
	}
	return sumCleanup(ctx, s.q, p.ID, cutoff(days), days, filesOnly)
}

// Free borra hasta freeBatch ejecuciones de lo que dice CleanupPreview, las más viejas primero, y devuelve lo borrado. Las
// ejecuciones enteras se anotan como eliminadas (un respaldo no las devuelve); los archivos sueltos no, como los que borra el
// reloj al vencer.
func (s *Runs) Free(ctx context.Context, p store.Project, actor authz.Actor, ip string, days int, filesOnly bool) (Cleanup, error) {
	var out Cleanup
	if !s.Secrets.CanAdmin(ctx, actor, p) {
		return out, forbidden("Libera espacio una persona que administra el proyecto.")
	}
	if err := checkDays(days); err != nil {
		return out, err
	}
	var runs []uuid.UUID
	var files []store.DeleteTaskRunFilesRow
	err := s.inTx(ctx, func(q *store.Queries) error {
		if err := q.LockTaskRuns(ctx, p.ID); err != nil {
			return err
		}
		before := cutoff(days)
		had, err := sumCleanup(ctx, q, p.ID, before, days, filesOnly)
		if err != nil || had.Runs == 0 {
			return err
		}
		runs, err = q.ListCleanupTaskRuns(ctx, store.ListCleanupTaskRunsParams{ProjectID: p.ID, Before: stamp(before), FilesOnly: filesOnly, MaxRows: freeBatch})
		if err != nil {
			return err
		}
		var gone []purgados.Entry
		if filesOnly {
			if files, err = q.DeleteTaskRunFiles(ctx, runs); err != nil {
				return err
			}
		} else {
			for _, id := range runs {
				if _, err := q.DeleteTaskRun(ctx, store.DeleteTaskRunParams{ID: id, ProjectID: p.ID}); err != nil {
					return err
				}
				gone = append(gone, purgados.NewRow(purgados.Run, p.ID, id))
			}
		}
		left, err := sumCleanup(ctx, q, p.ID, before, days, filesOnly)
		if err != nil {
			return err
		}
		out = Cleanup{Days: days, FilesOnly: filesOnly, Runs: len(runs), Files: had.Files - left.Files,
			FileBytes: had.FileBytes - left.FileBytes, LogBytes: had.LogBytes - left.LogBytes}
		if filesOnly {
			out.LogBytes = 0
		}
		if err := audit.Write(ctx, q, event(p, actor, audit.TaskRunsFreed, "project", p.ID.String(), ip,
			map[string]any{"dias": days, "solo_archivos": filesOnly, "ejecuciones": out.Runs, "archivos": out.Files, "bytes": out.Bytes()})); err != nil {
			return err
		}
		return s.Purged.Record(ctx, q, gone...) // lo último antes de confirmar
	})
	if err != nil {
		return Cleanup{}, err
	}
	if s.DataDir == "" {
		return out, nil
	}
	// Lo que no se pueda quitar del disco lo recoge el barrido (las carpetas) o queda sin fila, sin contar.
	if filesOnly {
		for _, f := range files {
			if err := os.Remove(filepath.Join(s.runDir(p.ID, f.RunID), f.ID.String())); err != nil && !errors.Is(err, fs.ErrNotExist) {
				slog.WarnContext(ctx, "tareas: no se pudo borrar un archivo", "archivo", f.ID, "error", err)
			}
		}
		return out, nil
	}
	for _, id := range runs {
		if err := os.RemoveAll(s.runDir(p.ID, id)); err != nil {
			slog.WarnContext(ctx, "tareas: no se pudo borrar la carpeta de una ejecución", "ejecución", id, "error", err)
		}
	}
	return out, nil
}
