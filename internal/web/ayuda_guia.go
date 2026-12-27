package web

import (
	"fmt"
	"strings"

	"jighub/internal/onboarding"
	"jighub/internal/web/vistas/vcomunidad"
)

// La guía para empezar tiene páginas que solo valen en algunas instalaciones (cabecera «solo:»): las de «nube» salen en la nube y las
// de «remoto» además piden que jigd tenga dirección pública. La de «sitios», con dominio de sitios (withSitesHelp).

// withGuide añade a la documentación de la nube las páginas con «solo:», con sus huecos rellenos.
// start son los huecos de «Empieza aquí» (helpStart).
func withGuide(cloud *vcomunidad.Help, only []vcomunidad.HelpFile, site, remote, caps string, start []string) (*vcomunidad.Help, error) {
	fill := strings.NewReplacer(append([]string{"{{ordenes}}", helpCycle(site, remote), "{{runner}}", helpRunner(remote), "{{subir}}", helpUpload(site, remote), "{{subir_git}}", helpGitUpload(remote), "{{topes}}", caps}, start...)...)
	out := &vcomunidad.Help{BySlug: map[string]*vcomunidad.HelpPage{}}
	add := func(p *vcomunidad.HelpPage) {
		out.Pages = append(out.Pages, p)
		out.BySlug[p.Slug] = p
	}
	for _, p := range cloud.Pages {
		add(p)
	}
	for _, f := range only {
		p, err := parseHelp(f.Slug, fill.Replace(f.Raw))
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
func helpRunner(remote string) string {
	if remote == "" {
		return onboarding.NoJigAddressAny
	}
	return "Necesitas `jig` en esa máquina, administrar el proyecto y la verificación encendida en su `jig.toml` (`[verify]`).\n\n" + // idioma: no
		"```sh\njig runner login " + remote + "\njig runner\n```\n\n" +
		"`jig runner login` te da un código que apruebas en [Conectar una máquina](/dispositivo); ahí eliges qué proyectos puede probar. " + // idioma: no
		"Mientras `jig runner` está en marcha, prueba lo que entra; con la máquina apagada queda sin probar hasta que vuelva.\n\n" + // idioma: no
		"Un runner no aísla nada: ejecuta el código del proyecto con todos los permisos del usuario que lo corre. Úsalo en una máquina dedicada, sin tus claves ni tus archivos." // idioma: no
}

// helpCycle son las órdenes de instalar, entrar y hacer el primer cambio (ayuda/tu-maquina.md), las mismas de los primeros pasos.
func helpCycle(site, remote string) string {
	if remote == "" {
		return ""
	}
	var b strings.Builder
	for _, st := range onboarding.RemoteSteps(site, remote, "/mi-organizacion/mi-proyecto", "mi-organizacion.mi-proyecto") {
		b.WriteString("## " + st.Title + "\n\n```sh\n" + st.Command + "\n```\n\n")
		if st.Note != "" {
			b.WriteString(st.Note + "\n\n")
		}
	}
	return b.String()
}

// withSitesHelp añade la página del sitio web del proyecto, que solo existe con JIGHUB_SITES_DOMAIN.
func withSitesHelp(base *vcomunidad.Help, only []vcomunidad.HelpFile) (*vcomunidad.Help, error) {
	out := &vcomunidad.Help{BySlug: map[string]*vcomunidad.HelpPage{}}
	add := func(p *vcomunidad.HelpPage) {
		out.Pages = append(out.Pages, p)
		out.BySlug[p.Slug] = p
	}
	for _, p := range base.Pages {
		add(p)
	}
	for _, f := range only {
		p, err := parseHelp(f.Slug, f.Raw)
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
