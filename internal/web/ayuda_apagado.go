package web

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"jighub/docs"
)

// La ayuda no ofrece lo que esta instalación tiene apagado: migrar, la foto de perfil, subir un repositorio (sin jigd publicado), y en la nube
// las pruebas y (sin jigd publicado) trabajar con jig desde la máquina de la persona. Se cambian esos trozos de las páginas que lo cuentan. Cada trozo tiene
// que seguir en su archivo; TestAyudaPorInstalacion falla si alguien lo reescribe y aquí no.

// helpState es lo que cambia la ayuda de una instalación a otra. upload son las órdenes para subir un repositorio
// (ayuda/traer-repositorio.md) y caps sus topes.
type helpState struct {
	cloud, remote, migrateOpen, photo bool
	upload, caps                      string
}

// uploadFromHere es lo que dicen las páginas sobre traer código; noRemote va en su lugar con jig cerrado por red.
const uploadFromHere = "El servidor no descarga repositorios de otro sitio: el código lo subes tú desde tu computadora, con su historia. " +
	"Abre [Nuevo proyecto](/nuevo), deja marcada **Voy a subir un repositorio que ya tengo** y al crearlo salen las órdenes."

const noRemote = "Traer un repositorio con su historia necesita que quien administra la instalación abra jig por red."

const uploadWithout = " Mientras tanto, crea el proyecto y sube tu carpeta con «Subir archivos»: entra sin su historia."

// testsElsewhere vale con runner y sin él: cómo quedan los cambios lo cuenta la página de pruebas.
const testsElsewhere = "En esta instalación el servidor no ejecuta las pruebas de tu proyecto. Cómo quedan los cambios, en [Pruebas de tu proyecto](/ayuda/pruebas-propias)."

type helpSwap struct{ old, new string }

// helpNoRemote son los trozos que cambian con jig cerrado por red: no se puede subir un repositorio.
var helpNoRemote = map[string][]helpSwap{
	"crear-proyecto": {
		{"resumen: Empieza un proyecto vacío, desde una plantilla o con el repositorio que ya tienes.", "resumen: Empieza un proyecto vacío o desde una plantilla."},
		{uploadFromHere, noRemote + uploadWithout},
	},
	"empezar":      {{"[Crea un proyecto o trae el que ya tienes](/ayuda/crear-proyecto)", "[Crea un proyecto](/ayuda/crear-proyecto)"}},
	"conectar-jig": {{"- [Crea un proyecto](/nuevo) o [trae el repositorio que ya tienes](/nuevo) con su historia.", "- [Crea un proyecto](/nuevo)."}},
}

func swapHelp(slug, raw string) (string, error) {
	for _, w := range helpNoRemote[slug] {
		if !strings.Contains(raw, w.old) {
			return "", fmt.Errorf("ayuda/%s: ya no tiene «%s»", slug, w.old)
		}
		raw = strings.Replace(raw, w.old, w.new, 1)
	}
	return raw, nil
}

// installHelp adapta la ayuda ya montada a la instalación. maquina rellena la página de la nube.
func installHelp(base *Help, st helpState, maquina string) (*Help, error) {
	out := base
	edited := map[string]string{} // página → su texto ya cambiado
	if !st.remote {
		for slug := range helpNoRemote {
			name := slug + ".md"
			if slug == "conectar-jig" {
				if !st.cloud {
					continue
				}
				name = slug + ".nube.md"
			}
			raw, err := helpRaw(name)
			if err != nil {
				return nil, err
			}
			if edited[slug], err = swapHelp(slug, raw); err != nil {
				return nil, err
			}
		}
	}
	if !st.migrateOpen {
		raw, ok := edited["crear-proyecto"]
		if !ok {
			var err error
			if raw, err = helpRaw("crear-proyecto.md"); err != nil {
				return nil, err
			}
		}
		before, after, ok := strings.Cut(raw, "\n\nPara traer además")
		if !ok {
			return nil, fmt.Errorf("ayuda/crear-proyecto: ya no tiene el párrafo de migrar")
		}
		_, rest, _ := strings.Cut(after, "\n") // el párrafo es una línea
		edited["crear-proyecto"] = before + "\n" + rest
	}
	if st.remote { // «Primeros pasos» enlaza la página de subir: en la instalación propia no viene montada
		raw, err := helpRaw("traer-repositorio.md")
		if err != nil {
			return nil, err
		}
		edited["traer-repositorio"] = raw
	}
	fill := strings.NewReplacer("{{maquina}}", maquina, "{{subir}}", st.upload, "{{topes}}", st.caps)
	for slug, text := range edited {
		page, err := parseHelp(slug, fill.Replace(text))
		if err != nil {
			return nil, err
		}
		out = out.withPage(page)
	}
	if !st.migrateOpen {
		raw, err := helpRaw("discusiones.md")
		if err != nil {
			return nil, err
		}
		before, after, ok := strings.Cut(raw, "\n\nSi el proyecto viene de GitHub, sus discusiones")
		if !ok {
			return nil, fmt.Errorf("ayuda/discusiones: ya no tiene el párrafo de migrar")
		}
		_, rest, _ := strings.Cut(after, "\n") // el párrafo es una línea
		page, err := parseHelp("discusiones", before+"\n"+rest)
		if err != nil {
			return nil, err
		}
		out = out.withPage(page)
	}
	if !st.remote { // el código y la ayuda la enlazan (un puntero de Git LFS): dice qué falta en vez de dar 404
		page, err := parseHelp("traer-repositorio", "---\ntitulo: Traer un repositorio de tu computadora\nresumen: Lo que falta en esta instalación para subir un repositorio con su historia.\ngrupo: Empezar\norden: 5\n---\n\n"+noRemote+uploadWithout+"\n")
		if err != nil {
			return nil, err
		}
		out = out.adding(page)
	}
	if !st.photo {
		raw, err := helpRaw("comunidad.md")
		if err != nil {
			return nil, err
		}
		a, z := strings.Index(raw, "La foto se sube como archivo"), strings.Index(raw, "No se enlazan imágenes de otros servidores.")
		if a < 0 || z < a {
			return nil, fmt.Errorf("ayuda/comunidad: ya no tiene el párrafo de la foto")
		}
		page, err := parseHelp("comunidad", raw[:a]+"Subir una foto de perfil llegará más adelante: por ahora salen las iniciales. "+raw[z:])
		if err != nil {
			return nil, err
		}
		out = out.withPage(page)
	}
	// En la nube no se ejecutan pruebas, y sin jigd publicado tampoco se trabaja desde la máquina: se avisa donde se cuenta.
	if st.cloud {
		notice := "> " + testsElsewhere + "\n"
		if !st.remote {
			notice = "> " + testsElsewhere + " Trabajar desde tu máquina con `jig` llegará pronto.\n"
		}
		for _, slug := range []string{"tronco", "enjambre", "enjambre-de-noche", "orquestar-un-enjambre", "issues"} {
			raw, err := helpRaw(slug + ".md")
			if err != nil {
				return nil, err
			}
			head, body, ok := strings.Cut(raw, "\n---\n")
			if !ok {
				return nil, fmt.Errorf("ayuda/%s: sin cabecera", slug)
			}
			page, err := parseHelp(slug, head+"\n---\n\n"+notice+body)
			if err != nil {
				return nil, err
			}
			out = out.withPage(page)
		}
	}
	const guide = "de-github-a-jighub"
	old := out.bySlug[guide]
	if old == nil {
		return out, nil
	}
	body, err := guideFor(docs.GuiaGitHub, st)
	if err != nil {
		return nil, err
	}
	page, err := parseHelp(guide, fmt.Sprintf("---\ntitulo: %s\nresumen: %s\ngrupo: %s\norden: %d\n---\n%s", old.Title, old.Summary, old.Group, old.Order, body))
	if err != nil {
		return nil, err
	}
	return out.withPage(page), nil
}

// adding devuelve una copia de la documentación con una página más; h no tiene ninguna con su dirección.
func (h *Help) adding(page *HelpPage) *Help {
	out := &Help{Pages: append(slices.Clone(h.Pages), page), bySlug: maps.Clone(h.bySlug), only: h.only}
	out.bySlug[page.Slug] = page
	out.arrange()
	return out
}

func helpRaw(name string) (string, error) {
	raw, err := helpFS.ReadFile("ayuda/" + name)
	// Con el nombre del programa puesto, como en LoadHelp: si no, una página adaptada enseñaría «{{terminal}}».
	return terminalName.Replace(strings.ReplaceAll(string(raw), "\r\n", "\n")), err
}

// guideFor quita de la guía de GitHub lo que la instalación no tiene: un apartado entero o una frase se cambian por lo que sí funciona.
func guideFor(guide string, st helpState) (string, error) {
	_, body, _ := strings.Cut(strings.ReplaceAll(guide, "\r\n", "\n"), "\n") // el título ya lo pone la página
	var missing error
	// line cambia la línea entera que empieza por start.
	line := func(start, repl string) {
		a := strings.Index(body, "\n"+start)
		if a < 0 {
			missing = fmt.Errorf("guía de GitHub: ya no tiene «%s»", start)
			return
		}
		z := a + 1 + strings.IndexByte(body[a+1:]+"\n", '\n')
		if repl == "" { // quitar una fila sin dejar una línea en blanco, que partiría la tabla
			body = body[:a] + body[z:]
			return
		}
		body = body[:a+1] + repl + body[z:]
	}
	section := func(title, repl string) {
		a := strings.Index(body, "\n## "+title)
		if a < 0 {
			missing = fmt.Errorf("guía de GitHub: ya no tiene el apartado «%s»", title)
			return
		}
		z := strings.Index(body[a+1:], "\n## ")
		if z < 0 {
			z = len(body) - a - 1
		}
		body = body[:a+1] + repl + body[a+1+z:]
	}
	phrase := func(old, repl string) {
		if !strings.Contains(body, old) {
			missing = fmt.Errorf("guía de GitHub: ya no tiene «%s»", old)
		}
		body = strings.Replace(body, old, repl, 1)
	}
	if !st.migrateOpen {
		section("Migración asistida", "")
		line("**Lo demás**", "**Issues.** Se importan desde `/{org}/{proyecto}/issues/importar`; los pull requests no.") // apuntaba al apartado quitado
	}
	if !st.remote {
		section("Traer el código", "## Traer el código\n\n"+noRemote+uploadWithout+"\n")
		phrase(" Al subir tu repositorio, las fusiones de git se aplanan en un solo cambio.", "")
		if st.migrateOpen {
			phrase(" Sube antes el código, para que las versiones y los pull requests cuelguen de su `@N`.", "")
		}
	}
	if st.cloud {
		line("- **«Unir primero, probar después».**", "- **«Unir primero, probar después».** "+testsElsewhere)
		line("| GitHub Actions |", "| GitHub Actions | `check`, `[verify]` y `@verde` | El servidor no ejecuta las pruebas. Ver [Pruebas de tu proyecto](/ayuda/pruebas-propias). |")
		machine := "## Trabajar desde tu máquina\n\nTrabajar desde tu máquina con `jig` llegará pronto. Hoy los cambios entran desde la web: sube archivos o usa el editor.\n"
		if st.remote {
			machine = "## Trabajar desde tu máquina\n\nSigue [Trabajar desde tu máquina, con tus agentes](/ayuda/tu-maquina): instala `jig`, entra con tu cuenta y haz el primer cambio.\n"
		}
		section("Seguir usando git mientras tanto", machine+"\n")
		section("Migrar un equipo con agentes, paso a paso", "")
		phrase(" (abajo)", "")                                                                                                 // apuntaba al apartado que se acaba de quitar
		phrase("[Conectar jig con esta instalación](/ayuda/conectar-jig)", "[Trabajar en tus proyectos](/ayuda/conectar-jig)") // su título en la nube
		if st.remote {
			line("| `git remote add` y `git clone url` |", "") // el puente git-remote-jig no se ofrece aquí
		} else {
			section("De git a jig: tabla de comandos", "")
		}
	} else if !st.remote {
		line("2. **Sube el proyecto**", "2. **Crea el proyecto** en [Nuevo proyecto](/nuevo), sube tu carpeta con «Subir archivos» y abre su «Primeros pasos». La historia de git no viene.")
	}
	return body, missing
}
