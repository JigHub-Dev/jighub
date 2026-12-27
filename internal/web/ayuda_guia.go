package web

import (
	"fmt"
	"strings"

	"jighub/internal/idioma"
	"jighub/internal/onboarding"
	"jighub/internal/web/vistas/vcomunidad"
)

// La guía para empezar tiene páginas que solo valen en algunas instalaciones (cabecera «solo:»): las de «nube» salen en la nube y las
// de «remoto» además piden que jigd tenga dirección pública. La de «sitios», con dominio de sitios (withSitesHelp).

// withGuide añade a la documentación de la nube las páginas con «solo:», con sus huecos rellenos en el idioma de cada una.
func withGuide(cloud *vcomunidad.Help, only []vcomunidad.HelpFile, remote string, fill func(idioma.Lengua) *strings.Replacer) (*vcomunidad.Help, error) {
	out := &vcomunidad.Help{Lang: cloud.Lang, BySlug: map[string]*vcomunidad.HelpPage{}}
	add := func(p *vcomunidad.HelpPage) {
		out.Pages = append(out.Pages, p)
		out.BySlug[p.Slug] = p
	}
	for _, p := range cloud.Pages {
		add(p)
	}
	for _, f := range only {
		p, err := parseHelpFrom(f.Slug+".md", f.Slug, fill(f.Lang).Replace(f.Raw), f.Lang)
		if err != nil {
			return nil, fmt.Errorf("ayuda/%s: %w", f.Slug, err)
		}
		if p.Only == "nube" || p.Only == "remoto" && remote != "" {
			add(p)
		}
	}
	out.Arrange()
	return out, nil
}

// helpRunner es cómo se pone una máquina a probar (ayuda/pruebas-propias.md). Sin dirección a la que entrar desde fuera no
// se puede registrar ninguna.
func helpRunner(remote string, lang idioma.Lengua) string {
	if remote == "" {
		return helpNoAddress(lang)
	}
	if lang == idioma.EN {
		return "You need `jig` on that machine, to administer the project, and verification turned on in its `jig.toml` (`[verify]`).\n\n" +
			"```sh\njig runner login " + remote + "\njig runner\n```\n\n" +
			"`jig runner login` gives you a code that you approve in [Connect a machine](/dispositivo); there you choose which projects it can test. " +
			"While `jig runner` is running, it tests what lands; with the machine off, it stays untested until it comes back.\n\n" +
			"A runner isolates nothing: it runs the project's code with all the permissions of the user running it. Use it on a dedicated machine, without your keys or your files."
	}
	return "Necesitas `jig` en esa máquina, administrar el proyecto y la verificación encendida en su `jig.toml` (`[verify]`).\n\n" + // idioma: no
		"```sh\njig runner login " + remote + "\njig runner\n```\n\n" +
		"`jig runner login` te da un código que apruebas en [Conectar una máquina](/dispositivo); ahí eliges qué proyectos puede probar. " + // idioma: no
		"Mientras `jig runner` está en marcha, prueba lo que entra; con la máquina apagada queda sin probar hasta que vuelva.\n\n" + // idioma: no
		"Un runner no aísla nada: ejecuta el código del proyecto con todos los permisos del usuario que lo corre. Úsalo en una máquina dedicada, sin tus claves ni tus archivos." // idioma: no
}

// helpCycle son las órdenes de instalar, entrar y hacer el primer cambio (ayuda/tu-maquina.md), las mismas de los primeros pasos.
func helpCycle(site, remote string, lang idioma.Lengua) string {
	if remote == "" {
		return ""
	}
	var b strings.Builder
	page := helpText(lang, "/mi-organizacion/mi-proyecto", "/my-org/my-project") // idioma: no
	for _, st := range onboarding.RemoteStepsIn(helpCtx(lang), site, remote, page, helpProject(lang)) {
		b.WriteString("## " + st.Title + "\n\n```sh\n" + st.Command + "\n```\n\n")
		if st.Note != "" {
			b.WriteString(st.Note + "\n\n")
		}
	}
	return b.String()
}

// withSitesHelp añade la página del sitio web del proyecto, que solo existe con JIGHUB_SITES_DOMAIN.
func withSitesHelp(base *vcomunidad.Help, only []vcomunidad.HelpFile) (*vcomunidad.Help, error) {
	out := &vcomunidad.Help{Lang: base.Lang, BySlug: map[string]*vcomunidad.HelpPage{}}
	add := func(p *vcomunidad.HelpPage) {
		out.Pages = append(out.Pages, p)
		out.BySlug[p.Slug] = p
	}
	for _, p := range base.Pages {
		add(p)
	}
	for _, f := range only {
		p, err := parseHelpFrom(f.Slug+".md", f.Slug, f.Raw, f.Lang)
		if err != nil {
			return nil, fmt.Errorf("ayuda/%s: %w", f.Slug, err)
		}
		if p.Only == "sitios" {
			add(p)
		}
	}
	out.Arrange()
	return out, nil
}
