package web

import (
	"context"
	"strings"

	"jighub/internal/config"
	"jighub/internal/idioma"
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
func helpFromYourMachine(site, remote string, lang idioma.Lengua) string {
	if remote == "" {
		return helpNoAddress(lang)
	}
	ctx := helpCtx(lang)
	var commands []string
	for _, st := range onboarding.RemoteStepsIn(ctx, site, remote, "", "") {
		commands = append(commands, st.Command)
	}
	page := helpText(lang, "/organización/proyecto", "/organization/project") // idioma: no
	name := helpText(lang, "organización.proyecto", "organization.project")   // idioma: no
	clone := onboarding.RemoteStepsIn(ctx, site, remote, page, name)[len(commands)].Command
	return helpText(lang, "Se instala `jig` y se entra una vez por máquina:", "Install `jig` and sign in once per machine:") + // idioma: no
		"\n\n```sh\n" + strings.Join(commands, "\n") + "\n```\n\n" +
		helpText(lang, "La línea del `PATH` vale solo para esa terminal: añádela a `~/.zshrc` (zsh) o `~/.bashrc` (bash; en Mac, `~/.bash_profile`); en fish es `fish_add_path ~/.jig/bin`.", // idioma: no
			"The `PATH` line only lasts for that terminal: add it to `~/.zshrc` (zsh) or `~/.bashrc` (bash; on a Mac, `~/.bash_profile`); in fish it is `fish_add_path ~/.jig/bin`.") +
		"\n\n" +
		helpText(lang, "`jig login` te da un código que apruebas en [Conectar una máquina](/dispositivo). Después, cada proyecto se trae una vez:", // idioma: no
			"`jig login` gives you a code that you approve in [Connect a machine](/dispositivo). After that, you bring each project over once:") +
		"\n\n```sh\n" + clone + "\n```\n\n" +
		helpText(lang, "Sus primeros pasos traen esta orden con el nombre puesto y el ciclo de siempre (`jig start`, `jig sync`, `jig land`, `jig release`).", // idioma: no
			"The project's getting started page has this command with the name filled in, and the usual cycle (`jig start`, `jig sync`, `jig land`, `jig release`).")
}

// cloudHelp es la documentación de la nube: la misma, con «Conectar jig» cambiada por lo que ahí se puede hacer.
func cloudHelp(base *vcomunidad.Help, site, remote string) (*vcomunidad.Help, error) {
	raw, src, err := helpRaw("conectar-jig.nube.md", base.Lang)
	if err != nil {
		return nil, err
	}
	page, err := parseHelpFrom("conectar-jig.nube.md", "conectar-jig", strings.Replace(raw, "{{maquina}}", helpFromYourMachine(site, remote, src), 1), src)
	if err != nil {
		return nil, err
	}
	return base.WithPage(page), nil
}
