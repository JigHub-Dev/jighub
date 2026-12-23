package web

import (
	"context"
	"strings"

	"jighub/internal/config"
	"jighub/internal/onboarding"
)

// Qué puede hacer con jig quien lee esta instalación, para no enseñar órdenes que no le van a funcionar.
//
// En la instalación propia quien lee la web trabaja en la máquina de jigd y valen las órdenes de siempre. En la nube no: desde su equipo
// solo puede usar jig contra jigd si está expuesto, y entonces con `jig login` y `jig clone` por delante.
type jigAccess struct {
	noFolders bool   // nube: quien lee no trabaja en la máquina de jigd
	remote    string // dirección de jigd para `jig login`; vacía si no está expuesto
	site      string // dirección de jighub, que sirve el instalador de jig
	upload    bool   // jig está abierto por red: se puede traer código con `jig git upload`, que es la única vía
}

// unreachable: desde fuera todavía no hay forma de conectar jig, ni por tanto una máquina de pruebas.
func (a jigAccess) unreachable() bool { return a.noFolders && a.remote == "" }

type keyJigAccess struct{}

func (s *Server) jigFolders() bool { return s.cfg.Mode != config.ModeCloud }

func (s *Server) jigAccess() jigAccess {
	remote := s.cfg.JigdRemoteURL()
	if s.jigFolders() {
		return jigAccess{upload: remote != ""}
	}
	return jigAccess{noFolders: true, remote: remote, site: s.cfg.BaseURL, upload: remote != ""}
}

func withJigAccess(ctx context.Context, a jigAccess) context.Context {
	return context.WithValue(ctx, keyJigAccess{}, a)
}

func jigAccessOf(ctx context.Context) jigAccess {
	a, _ := ctx.Value(keyJigAccess{}).(jigAccess)
	return a
}

// jigFolders dice si se enseñan las órdenes de jig de quien trabaja en la máquina de jigd.
func jigFolders(ctx context.Context) bool { return !jigAccessOf(ctx).noFolders }

// jigRemote es la dirección de jigd a la que se entra desde otra máquina; vacía si no hay.
func jigRemote(ctx context.Context) string { return jigAccessOf(ctx).remote }

func jigSite(ctx context.Context) string { return jigAccessOf(ctx).site }

// canBringGit dice si desde aquí se puede traer un repositorio de git (subiéndolo).
func canBringGit(ctx context.Context) bool { return jigAccessOf(ctx).upload }

// jigUnreachable dice que desde fuera todavía no hay forma de conectar jig.
func jigUnreachable(ctx context.Context) bool { return jigAccessOf(ctx).unreachable() }

// helpFromYourMachine rellena el hueco de la ayuda de la nube (ayuda/conectar-jig.nube.md).
func helpFromYourMachine(site, remote string) string {
	if remote == "" {
		return "Trabajar desde tu máquina con `jig` llegará pronto."
	}
	var commands []string
	for _, st := range onboarding.RemoteSteps(site, remote, "", "") {
		commands = append(commands, st.Command)
	}
	clone := onboarding.RemoteSteps(site, remote, "/organización/proyecto", "organización.proyecto")[len(commands)].Command
	return "Se instala `jig` y se entra una vez por máquina:\n\n```sh\n" + strings.Join(commands, "\n") + "\n```\n\n" +
		"`jig login` te da un código que apruebas en [Conectar una máquina](/dispositivo). Después, cada proyecto se trae una vez:\n\n" +
		"```sh\n" + clone + "\n```\n\n" +
		"Sus primeros pasos traen esta orden con el nombre puesto y el ciclo de siempre (`jig start`, `jig sync`, `jig land`, `jig release`)."
}

// cloudHelp es la documentación de la nube: la misma, con «Conectar jig» cambiada por lo que ahí se puede hacer.
func cloudHelp(base *Help, site, remote string) (*Help, error) {
	raw, err := helpFS.ReadFile("ayuda/conectar-jig.nube.md")
	if err != nil {
		return nil, err
	}
	page, err := parseHelp("conectar-jig", strings.Replace(string(raw), "{{maquina}}", helpFromYourMachine(site, remote), 1))
	if err != nil {
		return nil, err
	}
	return base.withPage(page), nil
}

// withPage devuelve una copia de la documentación con esa página en el sitio de la que tiene su misma dirección.
func (h *Help) withPage(page *HelpPage) *Help {
	out := &Help{bySlug: map[string]*HelpPage{}}
	swap := func(p *HelpPage) *HelpPage {
		if p.Slug == page.Slug {
			return page
		}
		return p
	}
	for _, p := range h.Pages {
		p = swap(p)
		out.Pages = append(out.Pages, p)
		out.bySlug[p.Slug] = p
	}
	for _, sec := range h.Sections {
		copied := HelpSection{Title: sec.Title}
		for _, p := range sec.Pages {
			copied.Pages = append(copied.Pages, swap(p))
		}
		out.Sections = append(out.Sections, copied)
	}
	return out
}
