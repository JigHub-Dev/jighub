package web

import (
	"fmt"
	"strings"

	"jighub/internal/onboarding"
)

// La guía para empezar tiene páginas que solo valen en algunas instalaciones (cabecera «solo:»): las de «nube» salen en la nube y las
// de «remoto» además piden que jigd tenga dirección pública.

// withGuide añade a la documentación de la nube las páginas con «solo:», con sus huecos rellenos.
func withGuide(cloud *Help, only []helpFile, site, remote string) (*Help, error) {
	fill := strings.NewReplacer("{{ordenes}}", helpCycle(site, remote), "{{runner}}", helpRunner(remote))
	out := &Help{bySlug: map[string]*HelpPage{}}
	add := func(p *HelpPage) {
		out.Pages = append(out.Pages, p)
		out.bySlug[p.Slug] = p
	}
	for _, p := range cloud.Pages {
		add(p)
	}
	for _, f := range only {
		p, err := parseHelp(f.slug, fill.Replace(f.raw))
		if err != nil {
			return nil, fmt.Errorf("ayuda/%s: %w", f.slug, err)
		}
		if p.Only == "nube" || remote != "" {
			add(p)
		}
	}
	out.arrange()
	return out, nil
}

// helpRunner es cómo se pone una máquina a probar (ayuda/pruebas-propias.md). Sin dirección a la que entrar desde fuera no
// se puede registrar ninguna.
func helpRunner(remote string) string {
	if remote == "" {
		return "Esta instalación todavía no deja conectar máquinas desde fuera."
	}
	return "Necesitas `jig` en esa máquina, administrar el proyecto y la verificación encendida en su `jig.toml` (`[verify]`).\n\n" +
		"```sh\njig runner login " + remote + "\njig runner\n```\n\n" +
		"`jig runner login` te da un código que apruebas en [Conectar una máquina](/dispositivo); ahí eliges qué proyectos puede probar. " +
		"Mientras `jig runner` está en marcha, prueba lo que entra; con la máquina apagada queda sin probar hasta que vuelva. " +
		"Si Verificación dice que los cambios esperan que alguien apruebe probarlos, revísalos y pulsa «Aprobar y probar» (hace falta poder aprobar en el proyecto). " +
		"La aprobación llega hasta el cambio que se muestra; lo que entre después vuelve a esperar.\n\n" +
		"El código que prueba un runner todavía no está aislado: córrelo con un usuario del sistema aparte, sin tus claves ni tus archivos."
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
