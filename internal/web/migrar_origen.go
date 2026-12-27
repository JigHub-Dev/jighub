package web

import (
	"context"
	"jighub/internal/migrate"
	"jighub/internal/onboarding"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vcodigo"
)

// Lo que cambia de un origen a otro en el asistente «Migrar desde …»: el vocabulario (pull request o merge request), el texto del token y,
// si el origen admite una instalación propia (GitLab), el campo de su dirección. El resto de la pantalla es el mismo para todos.

func termsFor(ctx context.Context, origin, label string) vcodigo.MigrateTerms {
	tokenKept := textos.EntregaDMigTokenKept.T(ctx)
	switch origin {
	case "gitlab":
		return vcodigo.MigrateTerms{
			Pulls:       "merge requests",
			RepoExample: textos.EntregaDMigGroupExample.T(ctx),
			RepoHint:    textos.EntregaDMigGitlabRepo.T(ctx),
			TokenHint:   textos.EntregaDMigGitlabToken.T(ctx, label) + tokenKept,
			ServerHint:  textos.EntregaDMigGitlabServer.T(ctx),
		}
	case "gitea":
		return vcodigo.MigrateTerms{
			Pulls:       "pull requests",
			RepoExample: textos.ProyectoAjustesCodebergEj.T(ctx),
			RepoHint:    textos.EntregaDMigGiteaRepo.T(ctx),
			TokenHint:   textos.EntregaDMigGiteaToken.T(ctx) + tokenKept,
			ServerHint:  textos.EntregaDMigGiteaServer.T(ctx),
		}
	case "bitbucket":
		return vcodigo.MigrateTerms{
			Pulls:       "pull requests",
			RepoExample: textos.EntregaDMigWorkspaceExample.T(ctx),
			RepoHint:    textos.EntregaDMigBitbucketRepo.T(ctx),
			TokenHint:   textos.EntregaDMigBitbucketToken.T(ctx) + tokenKept,
		}
	}
	return vcodigo.MigrateTerms{
		Pulls:       "pull requests",
		RepoExample: textos.EntregaDMigOrgExample.T(ctx),
		RepoHint:    textos.EntregaDMigGithubRepo.T(ctx),
		TokenHint:   textos.EntregaDMigGithubToken.T(ctx, label) + tokenKept,
	}
}

// onboardingPolicy es la política de direcciones del servicio de proyectos, o la más estricta si ese servicio no está conectado.
func (s *Server) onboardingPolicy() onboarding.Policy {
	if s.onb == nil {
		return onboarding.Policy{}
	}
	return s.onb.Policy
}

// pullHint es lo que se explica de la pieza de pull requests en el formulario de cada origen.
func pullHint(ctx context.Context, origin string) string {
	return textos.EntregaDMigHintPulls.T(ctx, migrate.PullWord(origin)) + " " + textos.EntregaDMigHintOpenPulls.T(ctx)
}
