package jigdauth

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/onboarding"
	"jighub/internal/rls"
	"jighub/internal/scope"
)

// El token de `git_import` lleva `all:admin` porque un jigd que solo aloja no lee una carpeta suya por red con menos (jig @321).
// Vale para todo en jigd, así que no sale de jighub y solo se firma aquí, para una petición concreta que se comprueba contra la
// base: ni el proyecto ni la carpeta ni la persona se toman de quien llama.

// FolderTTL es lo que vive ese token, y el de `git_push` (espejar.go). jigd mira la caducidad al recibir la petición y otra vez al terminar de leer su cuerpo (unos
// cientos de bytes), no mientras importa: una importación de 45 minutos termina con el token ya caducado. Además admite su
// `leeway_s` (5 s). Lo que cubre es el envío y el desfase de relojes entre jighub y jigd.
const FolderTTL = 30 * time.Second

// gitImport dice si se firma `all:admin` para r: el alcance es el de `git_import` sobre el proyecto de una importación en marcha
// (o acabada mal, que se está comprobando), que jighub ya apuntó que va a pedir; la carpeta es el clon de esa importación; y quien
// la pidió puede hoy crear proyectos en la organización. Se vuelve a mirar en cada firma, también en los reintentos.
func (i *Issuer) gitImport(ctx context.Context, r jigd.TokenRequest) error {
	refused := refuse(r, "jighub solo importa lo que alguien pidió importar y mientras siga pudiendo")
	ask := r.GitImport
	if r.Handle != "" || r.ActAs != "" || r.Retired != "" || r.Withdraw || i.Accounts == nil || i.Authz == nil ||
		i.ImportDir == "" || ask.ID == uuid.Nil || ask.Repo != jigd.ImportRepoDir(i.ImportDir, ask.ID) {
		return refused
	}
	read := rls.Maintenance(ctx, "emisor de tokens hacia jigd")
	imp, err := i.Accounts.GetImport(read, ask.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return refused
	}
	if err != nil {
		return fmt.Errorf("%w: no se pudo leer la importación: %w", jigd.ErrUnavailable, err)
	}
	name := imp.JigdProject
	if r.Scope != scope.Project(name, scope.Create)+" "+scope.Project(name, scope.Admin)+" "+scope.All(scope.Admin) ||
		!scope.ValidProject(name) || imp.RequestedBy == nil {
		return refused
	}
	switch imp.State {
	case onboarding.StImporting, onboarding.StFailed, onboarding.StCanceled:
	default:
		return refused
	}
	// Una petición en nombre de otra cuenta no usa la importación ajena. Las tareas de jighub (deshacer lo que quedó) no son de nadie.
	if actor, ok := authz.ActorFrom(ctx); !authz.IsSystem(ctx) && (!ok || actor.ID != *imp.RequestedBy) {
		return refused
	}
	write, err := i.Accounts.GetImportWrite(read, ask.ID)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && write.JigdProject != name {
		return refused
	}
	if err != nil {
		return fmt.Errorf("%w: no se pudo leer la importación: %w", jigd.ErrUnavailable, err)
	}
	err = i.Authz.Recheck(read, imp.RequestedBy, authz.OrgProjectCreate, authz.OrgRes(imp.OrgID))
	if errors.Is(err, authz.ErrRevoked) {
		return refused
	}
	if err != nil {
		return fmt.Errorf("%w: no se pudo comprobar el permiso: %w", jigd.ErrUnavailable, err)
	}
	reach, err := authz.CheckReachJigd(ctx, authz.Actor{ID: *imp.RequestedBy})
	if err != nil {
		return fmt.Errorf("%w: %w", jigd.ErrUnavailable, err)
	}
	if !reach {
		return refuse(r, authz.CodeClosed)
	}
	return nil
}
