package jigdauth

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/onboarding"
	"jighub/internal/rls"
	"jighub/internal/scope"
)

// El token de `git_push` lleva `all:admin` por lo mismo que el de `git_import` (importar.go): jigd lee el clon del espejo, una
// carpeta de jighub. Tampoco sale de jighub, y la única ruta que se admite es la que jighub da a ese espejo.
//
// Vive FolderTTL. jig v300 mira la caducidad al recibir la petición; uno posterior, además en cada confirmación que escribe, así que
// internal/onboarding manda la historia por tandas.

// gitPush dice si se firma `all:admin` para r: el espejo existe, está activo y en una corrida; el alcance es el de `git_push` sobre
// su proyecto, que sigue enlazado; la carpeta es el clon de ese espejo; y quien lo activó sigue administrando el proyecto. Se
// vuelve a mirar en cada firma, una por tanda.
func (i *Issuer) gitPush(ctx context.Context, r jigd.TokenRequest) error {
	refused := refuse(r, "jighub solo trae lo de un espejo activo y mientras quien lo activó siga administrando el proyecto")
	ask := r.GitPush
	if r.Handle != "" || r.ActAs != "" || r.Retired != "" || r.Withdraw || i.Accounts == nil || i.Authz == nil ||
		i.ImportDir == "" || ask.Mirror == uuid.Nil || ask.Gitdir != jigd.MirrorRepoDir(i.ImportDir, ask.Mirror) {
		return refused
	}
	read := rls.Maintenance(ctx, "emisor de tokens hacia jigd")
	m, err := i.Accounts.GetMirror(read, ask.Mirror)
	if errors.Is(err, pgx.ErrNoRows) {
		return refused
	}
	if err != nil {
		return fmt.Errorf("%w: no se pudo leer el espejo: %w", jigd.ErrUnavailable, err)
	}
	if m.Status != onboarding.MirrorActive || !m.RunningSince.Valid || m.CreatedBy == nil {
		return refused
	}
	// La corrida escribe por quien activó el espejo: ninguna otra petición usa el suyo.
	if actor, ok := authz.ActorFrom(ctx); !ok || actor.ID != *m.CreatedBy {
		return refused
	}
	p, err := i.Accounts.GetProjectByID(read, m.ProjectID)
	if errors.Is(err, pgx.ErrNoRows) {
		return refused
	}
	if err != nil {
		return fmt.Errorf("%w: no se pudo leer el proyecto del espejo: %w", jigd.ErrUnavailable, err)
	}
	name := p.JigdProject
	if r.Scope != scope.Project(name, scope.Admin)+" "+scope.All(scope.Admin) || !scope.ValidProject(name) ||
		p.JigdDoubtMs != nil || p.JigdDoubtTaken || p.JigdUnlinkedName != nil {
		return refused
	}
	err = i.Authz.Recheck(read, m.CreatedBy, authz.ProjectSettings, authz.ProjectRes(p))
	if errors.Is(err, authz.ErrRevoked) {
		return refused
	}
	if err != nil {
		return fmt.Errorf("%w: no se pudo comprobar el permiso: %w", jigd.ErrUnavailable, err)
	}
	reach, err := authz.CheckReachJigd(ctx, authz.Actor{ID: *m.CreatedBy})
	if err != nil {
		return fmt.Errorf("%w: %w", jigd.ErrUnavailable, err)
	}
	if !reach {
		return refuse(r, authz.CodeClosed)
	}
	return nil
}
