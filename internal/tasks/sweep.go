package tasks

// El reloj de las tareas (lo llama la cola): seguir las ejecuciones vivas, lanzar lo automático y borrar lo vencido.

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// orphanAge es cuánto espera el barrido antes de quitar lo que ya no es de nadie.
const orphanAge = 24 * time.Hour

// inOrg deja ctx en la organización del proyecto, como una tarea propia de jighub.
func (s *Runs) inOrg(ctx context.Context, id uuid.UUID) (context.Context, store.Project, error) {
	p, err := s.q.GetProjectByID(rls.Maintenance(ctx, "tareas: solo para saber de qué organización es el proyecto"), id) // idioma: no (registro)
	if err != nil {
		return ctx, p, err
	}
	return authz.AsSystem(rls.WithOrg(ctx, p.OrgID)), p, nil
}

// Tick sigue las ejecuciones vivas y lanza lo que toque. Un proyecto que falla no frena a los demás.
func (s *Runs) Tick(ctx context.Context) error {
	all := rls.Maintenance(ctx, "tareas: seguir las ejecuciones de todas las organizaciones") // idioma: no (registro)
	active, err := s.q.ListActiveTaskRuns(all, 500)
	if err != nil {
		return err
	}
	for _, run := range active {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		rctx, p, err := s.inOrg(ctx, run.ProjectID)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err == nil && p.JigdDoubtMs == nil && p.JigdUnlinkedName == nil {
			if err = s.DropReverted(rctx, p, run); err == nil {
				// Releída: DropReverted pudo terminarla.
				if run, err = s.q.GetTaskRun(rctx, run.ID); err == nil {
					_, err = s.Refresh(rctx, p, run, 10*time.Second)
				}
			}
		}
		if err != nil {
			slog.WarnContext(ctx, "tareas: no se pudo seguir una ejecución", "ejecución", run.ID, "error", err)
		}
	}
	ids, err := s.q.ListTaskProjects(all)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		rctx, p, err := s.inOrg(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err == nil {
			err = s.Trigger(rctx, p, time.Now())
		}
		if err != nil {
			slog.WarnContext(ctx, "tareas: no se pudo mirar qué lanzar", "proyecto", p.Slug, "error", err)
		}
	}
	return nil
}

// Clean borra los archivos y las ejecuciones que pasaron del plazo de su proyecto y las carpetas que ya no son de nadie.
func (s *Runs) Clean(ctx context.Context) error {
	ctx = rls.Maintenance(ctx, "tareas: borrar lo vencido de todas las organizaciones") // idioma: no (registro)
	now := time.Now()
	files, err := s.q.ListExpiredTaskFiles(ctx, store.ListExpiredTaskFilesParams{Now: stamp(now), DefaultDays: DefaultFileDays, MaxRows: 500})
	if err != nil {
		return err
	}
	for _, f := range files {
		if s.DataDir != "" {
			if err := os.Remove(filepath.Join(s.runDir(f.ProjectID, f.RunID), f.ID.String())); err != nil && !errors.Is(err, fs.ErrNotExist) {
				slog.WarnContext(ctx, "tareas: no se pudo borrar un archivo vencido", "archivo", f.ID, "error", err)
				continue
			}
		}
		if err := s.q.DeleteTaskFile(ctx, f.ID); err != nil {
			return err
		}
	}
	old, err := s.q.DeleteOldTaskRuns(ctx, store.DeleteOldTaskRunsParams{Now: stamp(now), DefaultDays: DefaultRunDays})
	if err != nil {
		return err
	}
	if s.DataDir == "" {
		return nil
	}
	for _, r := range old {
		if err := os.RemoveAll(s.runDir(r.ProjectID, r.ID)); err != nil {
			slog.WarnContext(ctx, "tareas: no se pudo borrar la carpeta de una ejecución", "ejecución", r.ID, "error", err)
		}
	}
	return s.sweepDirs(ctx, now.Add(-orphanAge))
}

// RemoveProjectFiles borra del disco los archivos de las ejecuciones de un proyecto ya borrado. Solo toca DataDir/runs/<id>.
func (s *Runs) RemoveProjectFiles(id uuid.UUID) {
	if s.DataDir == "" || id == uuid.Nil {
		return
	}
	if err := os.RemoveAll(filepath.Join(s.DataDir, "runs", id.String())); err != nil {
		slog.Warn("tareas: no se pudieron borrar los archivos de un proyecto borrado", "proyecto", id, "error", err)
	}
}

// sweepDirs quita las carpetas de ejecuciones que ya no existen (su proyecto se borró en cascada) y los archivos a medias. Nunca
// sale de DataDir/runs ni sigue enlaces.
func (s *Runs) sweepDirs(ctx context.Context, old time.Time) error {
	root := filepath.Join(s.DataDir, "runs")
	dirs, err := os.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	projects, err := s.q.ListAllProjects(ctx)
	// Ningún proyecto en la base: puede ser la base equivocada. No se borra nada.
	if err != nil || len(projects) == 0 {
		return err
	}
	live := make(map[uuid.UUID]bool, len(projects))
	for _, p := range projects {
		live[p.ID] = true
	}
	stale := func(e fs.DirEntry) bool {
		info, err := e.Info()
		return err == nil && info.ModTime().Before(old)
	}
	for _, d := range dirs {
		if err := ctx.Err(); err != nil {
			return err
		}
		project, err := uuid.Parse(d.Name())
		if err != nil || !d.IsDir() || d.Name() != project.String() {
			continue
		}
		dir := filepath.Join(root, d.Name())
		if !live[project] {
			if stale(d) {
				if err := os.RemoveAll(dir); err != nil {
					slog.WarnContext(ctx, "tareas: no se pudieron borrar los archivos de un proyecto borrado", "proyecto", project, "error", err)
				}
			}
			continue
		}
		runs, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, r := range runs {
			run, err := uuid.Parse(r.Name())
			if err != nil || !r.IsDir() || r.Name() != run.String() {
				continue
			}
			sub := filepath.Join(dir, r.Name())
			if _, err := s.q.GetTaskRun(ctx, run); errors.Is(err, pgx.ErrNoRows) && stale(r) {
				_ = os.RemoveAll(sub)
				continue
			}
			parts, err := filepath.Glob(filepath.Join(sub, "*.part"))
			if err != nil {
				continue
			}
			for _, part := range parts {
				if info, err := os.Lstat(part); err == nil && info.Mode().IsRegular() && info.ModTime().Before(old) {
					_ = os.Remove(part)
				}
			}
		}
	}
	return nil
}
