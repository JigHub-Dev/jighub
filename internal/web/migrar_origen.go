package web

import (
	"slices"

	"jighub/internal/migrate"
	"jighub/internal/onboarding"
)

// Lo que cambia de un origen a otro en el asistente «Migrar desde …»: el vocabulario (pull request o merge request), el texto del token y,
// si el origen admite una instalación propia (GitLab), el campo de su dirección. El resto de la pantalla es el mismo para todos.

// migrateTerms son los textos propios de un origen.
type migrateTerms struct {
	Pulls       string // «pull requests» | «merge requests»
	RepoHint    string
	RepoExample string
	TokenHint   string
	ServerHint  string
}

const tokenKept = " Se guarda cifrado, se borra al terminar la migración y nunca se vuelve a mostrar."

func termsFor(origin, label string) migrateTerms {
	switch origin {
	case "gitlab":
		return migrateTerms{
			Pulls:       "merge requests",
			RepoExample: "grupo/proyecto",
			RepoHint:    "Como grupo/proyecto o grupo/subgrupo/proyecto, o con la dirección completa.",
			TokenHint: "Sin token, " + label + " aplica su límite anónimo y la migración se detiene a esperar cada vez que se agota; los proyectos privados no se ven. " +
				"Un token de acceso de solo lectura (permiso read_api) quita ese tope y trae los privados." + tokenKept,
			ServerHint: "Vacío es gitlab.com. Para una instalación propia, su dirección https, como https://git.empresa.com o, si está bajo una subruta, https://empresa.com/gitlab. Solo se conecta a direcciones públicas.",
		}
	case "gitea":
		return migrateTerms{
			Pulls:       "pull requests",
			RepoExample: "https://codeberg.org/organizacion/proyecto",
			RepoHint:    "La dirección completa del repositorio, o dueño/repo si escribes el servidor abajo.",
			TokenHint: "Sin token solo se ven los repositorios públicos. Un token de solo lectura (repositorios, issues, organizaciones y usuarios) trae los privados." +
				tokenKept,
			ServerHint: "La dirección https de la instalación, como https://codeberg.org o, si está bajo una subruta, https://empresa.com/gitea. No hace falta si arriba pegaste la dirección completa. Solo se conecta a direcciones públicas.",
		}
	case "bitbucket":
		return migrateTerms{
			Pulls:       "pull requests",
			RepoExample: "workspace/repositorio",
			RepoHint: "Como workspace/repositorio o con la dirección de bitbucket.org. Bitbucket Cloud no tiene etiquetas ni versiones, y retiró sus issues y sus wikis " +
				"en agosto de 2026: se traen los pull requests cerrados.",
			TokenHint: "Sin token solo se ven los repositorios públicos, con 60 peticiones por hora. Un API token de Atlassian o un token de acceso de solo lectura " +
				"(repositorios y pull requests) trae los privados; las app passwords ya no sirven." + tokenKept,
		}
	}
	return migrateTerms{
		Pulls:       "pull requests",
		RepoExample: "organizacion/proyecto",
		RepoHint:    "Como dueño/repo o con la dirección completa.",
		TokenHint: "Sin token, " + label + " deja 60 peticiones por hora y la migración se detiene a esperar cada vez que se agotan. Para un repositorio privado, o para ir sin esperas, " +
			"crea en GitHub (Settings, Developer settings) un token de permisos finos solo para ese repositorio, con Issues, Pull requests, Contents y Discussions en Read-only. " +
			"El estado de cada issue en Projects pide además el permiso Projects de la organización (en un token clásico, read:project)." +
			tokenKept,
	}
}

// onboardingPolicy es la política de direcciones del servicio de proyectos, o la más estricta si ese servicio no está conectado.
func (s *Server) onboardingPolicy() onboarding.Policy {
	if s.onb == nil {
		return onboarding.Policy{}
	}
	return s.onb.Policy
}

// offersIssues dice si entre las piezas están los issues: sin ellos no se pregunta por los cerrados.
func offersIssues(pieces []PieceOpt) bool {
	return slices.ContainsFunc(pieces, func(p PieceOpt) bool { return p.Key == migrate.PieceIssues })
}

// pullHint es lo que se explica de la pieza de pull requests en el formulario de cada origen.
func pullHint(origin string) string {
	word := migrate.PullWord(origin)
	return "Los unidos cuelgan del @N de su fusión, con su descripción y su conversación. Los cerrados sin unir quedan como issues cerrados con la etiqueta «" + word + "»."
}
