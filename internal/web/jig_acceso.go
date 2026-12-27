package web

import (
	"context"
	"strings"

	"jighub/internal/config"
	"jighub/internal/onboarding"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcomunidad"
)

func (s *Server) jigFolders() bool { return s.cfg.Mode != config.ModeCloud }

func (s *Server) jigAccess() vbase.JigAccess {
	remote := s.cfg.JigdRemoteURL()
	if s.jigFolders() {
		return vbase.JigAccess{Upload: remote != ""}
	}
	return vbase.JigAccess{NoFolders: true, Remote: remote, Site: s.cfg.BaseURL, Upload: remote != ""}
}

func withJigAccess(ctx context.Context, a vbase.JigAccess) context.Context {
	return context.WithValue(ctx, vbase.KeyJigAccess{}, a)
}

// helpFromYourMachine rellena el hueco de la ayuda de la nube (ayuda/conectar-jig.nube.md).
func helpFromYourMachine(site, remote string) string {
	if remote == "" {
		return onboarding.NoJigAddressAny
	}
	var commands []string
	for _, st := range onboarding.RemoteSteps(site, remote, "", "") {
		commands = append(commands, st.Command)
	}
	clone := onboarding.RemoteSteps(site, remote, "/organización/proyecto", "organización.proyecto")[len(commands)].Command // idioma: no (va dentro de la ayuda, que está en español)
	return "Se instala `jig` y se entra una vez por máquina:\n\n```sh\n" + strings.Join(commands, "\n") + "\n```\n\n" +     // idioma: no (va dentro de la ayuda, que está en español)
		"`jig login` te da un código que apruebas en [Conectar una máquina](/dispositivo). Después, cada proyecto se trae una vez:\n\n" + // idioma: no (va dentro de la ayuda, que está en español)
		"```sh\n" + clone + "\n```\n\n" +
		"Sus primeros pasos traen esta orden con el nombre puesto y el ciclo de siempre (`jig start`, `jig sync`, `jig land`, `jig release`)." // idioma: no (va dentro de la ayuda, que está en español)
}

// cloudHelp es la documentación de la nube: la misma, con «Conectar jig» cambiada por lo que ahí se puede hacer.
func cloudHelp(base *vcomunidad.Help, site, remote string) (*vcomunidad.Help, error) {
	raw, err := helpFS.ReadFile("ayuda/conectar-jig.nube.md")
	if err != nil {
		return nil, err
	}
	page, err := parseHelp("conectar-jig", strings.Replace(string(raw), "{{maquina}}", helpFromYourMachine(site, remote), 1))
	if err != nil {
		return nil, err
	}
	return base.WithPage(page), nil
}
