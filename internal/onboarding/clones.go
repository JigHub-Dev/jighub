package onboarding

// Los clones de git que jighub guarda en su disco cuentan en el tope del dueño (internal/espacio): antes de bajar se aparta lo
// que pueden llegar a ocupar y la bajada se corta ahí.

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/quota"
	"jighub/internal/rls"
	"jighub/internal/store"
)

const (
	// cloneKept es cuánto se guarda el clon de una importación que falló, para reanudar sin volver a bajarlo.
	cloneKept = 25 * time.Hour
	// mirrorStep es lo más que un espejo que ya existe crece en una corrida, si su clon es menor que esto.
	mirrorStep = 1 << 30
)

// Lo que queda libre puede ser poco por el tope del dueño o por el de la instalación: no se culpa a la cuenta.
const noRoomForClone = "No queda sitio para bajar el repositorio: el servidor tiene poco libre o la cuenta del dueño está en su tope (Ajustes → Espacio). Vuelve a intentarlo más tarde."

// cloneRoom aparta para el clon de la importación lo que le queda libre al dueño, hasta el tope de la instalación, y devuelve el
// máximo que puede ocupar (0: sin tope). El apartado lo suelta quien llama (Unhold).
func (s *Service) cloneRoom(ctx context.Context, org, id uuid.UUID) (int64, error) {
	limit := s.MaxRepoBytes
	if s.Space == nil {
		return limit, nil
	}
	if err := s.Space.Unhold(ctx, id); err != nil { // lo de un intento anterior se aparta de nuevo
		return 0, err
	}
	free, limited, err := s.Space.Free(ctx, org)
	if err != nil || !limited {
		return limit, err
	}
	if limit <= 0 || free < limit {
		limit = free
	}
	if limit <= 0 {
		return 0, &Failure{Code: CodeQuota, Permanent: true, Msg: noRoomForClone}
	}
	err = s.Space.Hold(ctx, org, id, limit)
	var full *quota.Exceeded
	if errors.As(err, &full) && full.Installation {
		return 0, &Failure{Code: CodeQuota, Permanent: true, Msg: "No se importó nada: " + full.Error() + "."}
	}
	if errors.As(err, &full) {
		return 0, &Failure{Code: CodeQuota, Permanent: true, Msg: noRoomForClone}
	}
	return limit, err
}

// holdClone hace que el clon que se queda de una importación sin terminar cuente en el tope del dueño; si no le cabe, se borra.
func (s *Service) holdClone(ctx context.Context, imp store.ProjectImport) {
	if s.Space == nil {
		return
	}
	dir := s.repoDir(imp.ID)
	if !CloneDone(dir) {
		return
	}
	if err := s.Space.HoldFor(ctx, imp.OrgID, imp.ID, dirSize(filepath.Dir(dir)), cloneKept); err != nil {
		if s.unproven(ctx, imp.ID) {
			return
		}
		slog.InfoContext(ctx, "importar: el clon no cabe en el espacio del dueño y se borra", "importación", imp.ID, "error", err)
		_ = os.RemoveAll(filepath.Dir(dir))
	}
}

// unproven dice si lo que la importación pidió escribir en jig sigue sin identificar: demostrar que es suyo necesita su clon, así
// que mientras tanto no se borra. Si no se puede mirar, se da por que sí.
func (s *Service) unproven(ctx context.Context, id uuid.UUID) bool {
	w, err := s.Q.GetImportWrite(rls.Maintenance(ctx, "importar: mirar si un clon todavía hace falta"), id)
	if errors.Is(err, pgx.ErrNoRows) {
		return false
	}
	if err != nil {
		slog.WarnContext(ctx, "importar: no se pudo mirar lo apuntado; el clon se conserva", "importación", id, "error", err)
		return true
	}
	return w.MadeID == "" && w.MadeMs == 0
}

// dropClone borra lo que dejó una importación y suelta lo que tuviera apartado.
func (s *Service) dropClone(ctx context.Context, id uuid.UUID) {
	if s.unproven(ctx, id) {
		return
	}
	_ = os.RemoveAll(filepath.Dir(s.repoDir(id)))
	if s.Space != nil {
		if err := s.Space.Unhold(context.WithoutCancel(ctx), id); err != nil {
			slog.WarnContext(ctx, "importar: no se pudo soltar lo apartado; vence solo", "importación", id, "error", err)
		}
	}
}

// mirrorRoom aparta lo que puede crecer el clon de un espejo en esta corrida y devuelve el máximo que puede ocupar (0: sin tope) y
// cómo soltar lo apartado.
func (s *Service) mirrorRoom(ctx context.Context, m store.ProjectMirror, dir string) (limit int64, release func(), err error) {
	none := func() {}
	limit = s.MaxRepoBytes
	if s.Space == nil {
		return limit, none, nil
	}
	free, limited, err := s.Space.Free(ctx, m.OrgID)
	if err != nil || !limited {
		return limit, none, err
	}
	full := &Failure{Code: PauseSpace, Permanent: true, Msg: noRoomForClone}
	have := dirSize(dir)
	if limit > 0 && have >= limit {
		return limit, none, nil // ya pasa del tope de la instalación: lo dice la bajada
	}
	grow := free
	if limit > 0 {
		grow = min(grow, limit-have)
	}
	if have > 0 {
		grow = min(grow, max(have, mirrorStep))
	}
	if grow <= 0 {
		return 0, none, full
	}
	err = s.Space.Hold(ctx, m.OrgID, m.ID, grow)
	var exceeded *quota.Exceeded
	switch {
	case errors.As(err, &exceeded):
		return 0, none, full
	case err != nil:
		return 0, none, err
	}
	return have + grow, func() {
		if err := s.Space.Unhold(context.WithoutCancel(ctx), m.ID); err != nil {
			slog.WarnContext(ctx, "espejo: no se pudo soltar lo apartado; vence solo", "espejo", m.ID, "error", err)
		}
		s.Space.Rebalance(context.WithoutCancel(ctx), m.OrgID) // jig vuelve a tener su hueco antes de `git_push`
	}, nil
}

// measureMirror anota lo que ocupa el clon del espejo: desde ahí cuenta en el tope del dueño.
func (s *Service) measureMirror(ctx context.Context, id uuid.UUID, dir string) {
	err := s.Q.SetMirrorCloneBytes(context.WithoutCancel(ctx), store.SetMirrorCloneBytesParams{ID: id, CloneBytes: dirSize(dir)})
	if err != nil {
		slog.WarnContext(ctx, "espejo: no se pudo anotar cuánto ocupa su clon", "espejo", id, "error", err)
	}
}
