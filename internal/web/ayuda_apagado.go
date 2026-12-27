package web

import (
	"fmt"
	"strings"

	"jighub/docs"
	"jighub/internal/onboarding"
	"jighub/internal/web/vistas/vcomunidad"
)

// La ayuda no ofrece lo que esta instalación tiene apagado: migrar, la foto de perfil, subir un repositorio (sin jigd publicado), y en la nube
// las pruebas y (sin jigd publicado) trabajar con jig desde la máquina de la persona. Se cambian esos trozos de las páginas que lo cuentan. Cada trozo tiene
// que seguir en su archivo; TestAyudaPorInstalacion falla si alguien lo reescribe y aquí no.

// helpState es lo que cambia la ayuda de una instalación a otra. upload son las órdenes para subir un repositorio
// (ayuda/traer-repositorio.md) y caps sus topes.
type helpState struct {
	Cloud, Remote, migrateOpen, photo bool
	Upload, UploadGit, caps           string
}

// uploadFromHere es lo que dicen las páginas sobre traer código; noRemote va en su lugar sin la dirección de jig para la red.
const uploadFromHere = "El servidor no descarga repositorios de otro sitio: el código lo subes tú desde tu computadora, con su historia. " + // idioma: no
	"Abre [Nuevo proyecto](/nuevo), deja marcada **Voy a subir un repositorio que ya tengo** y al crearlo salen las órdenes." // idioma: no

const noRemote = "Traer un repositorio con su historia va por jig. " + onboarding.NoJigAddressAny // idioma: no

const uploadWithout = " Mientras tanto, crea el proyecto y sube tu carpeta con «Subir archivos»: entra sin su historia." // idioma: no

// testsElsewhere vale con runner y sin él: cómo quedan los cambios lo cuenta la página de pruebas.
const testsElsewhere = "En esta instalación el servidor no ejecuta las pruebas de tu proyecto. Cómo quedan los cambios, en [Pruebas de tu proyecto](/ayuda/pruebas-propias)." // idioma: no

type helpSwap struct{ Old, new string }

// helpNoRemote son los trozos que cambian con jig cerrado por red: no se puede subir un repositorio.
var helpNoRemote = map[string][]helpSwap{
	"crear-proyecto": {
		{"resumen: Empieza un proyecto vacío, desde una plantilla o con el repositorio que ya tienes.", "resumen: Empieza un proyecto vacío o desde una plantilla."}, // idioma: no
		{uploadFromHere, noRemote + uploadWithout},
	},
	"empezar":      {{"[Crea un proyecto o trae el que ya tienes](/ayuda/crear-proyecto)", "[Crea un proyecto](/ayuda/crear-proyecto)"}},               // idioma: no
	"conectar-jig": {{"- [Crea un proyecto](/nuevo) o [trae el repositorio que ya tienes](/nuevo) con su historia.", "- [Crea un proyecto](/nuevo)."}}, // idioma: no
}

func swapHelp(slug, raw string) (string, error) {
	for _, w := range helpNoRemote[slug] {
		if !strings.Contains(raw, w.Old) {
			return "", fmt.Errorf("ayuda/%s: ya no tiene «%s»", slug, w.Old) // idioma: no
		}
		raw = strings.Replace(raw, w.Old, w.new, 1)
	}
	return raw, nil
}

// installHelp adapta la ayuda ya montada a la instalación. maquina rellena la página de la nube.
func installHelp(base *vcomunidad.Help, st helpState, maquina string) (*vcomunidad.Help, error) {
	out := base
	edited := map[string]string{} // página → su texto ya cambiado
	if !st.Remote {
		for slug := range helpNoRemote {
			name := slug + ".md"
			if slug == "conectar-jig" {
				if !st.Cloud {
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
		before, after, ok := strings.Cut(raw, "\n\nPara traer además") // idioma: no
		if !ok {
			return nil, fmt.Errorf("ayuda/crear-proyecto: ya no tiene el párrafo de migrar") // idioma: no
		}
		_, rest, _ := strings.Cut(after, "\n") // el párrafo es una línea
		edited["crear-proyecto"] = before + "\n" + rest
	}
	if st.Remote { // «Primeros pasos» enlaza la página de subir: en la instalación propia no viene montada
		raw, err := helpRaw("traer-repositorio.md")
		if err != nil {
			return nil, err
		}
		edited["traer-repositorio"] = raw
	}
	fill := strings.NewReplacer("{{maquina}}", maquina, "{{subir}}", st.Upload, "{{subir_git}}", st.UploadGit, "{{topes}}", st.caps)
	for slug, text := range edited {
		page, err := parseHelp(slug, fill.Replace(text))
		if err != nil {
			return nil, err
		}
		if out.BySlug[slug] == nil { // «solo: remoto» no viene montada en la instalación propia: WithPage no la añadiría
			out = out.Adding(page)
		} else {
			out = out.WithPage(page)
		}
	}
	if !st.migrateOpen {
		raw, err := helpRaw("discusiones.md")
		if err != nil {
			return nil, err
		}
		before, after, ok := strings.Cut(raw, "\n\nSi el proyecto viene de GitHub, sus discusiones") // idioma: no
		if !ok {
			return nil, fmt.Errorf("ayuda/discusiones: ya no tiene el párrafo de migrar") // idioma: no
		}
		_, rest, _ := strings.Cut(after, "\n") // el párrafo es una línea
		page, err := parseHelp("discusiones", before+"\n"+rest)
		if err != nil {
			return nil, err
		}
		out = out.WithPage(page)
	}
	if !st.Remote { // el código y la ayuda la enlazan (un puntero de Git LFS): dice qué falta en vez de dar 404
		page, err := parseHelp("traer-repositorio", "---\ntitulo: Traer un repositorio de tu computadora\nresumen: Lo que falta en esta instalación para subir un repositorio con su historia.\ngrupo: Empezar\norden: 5\n---\n\n"+noRemote+uploadWithout+"\n") // idioma: no
		if err != nil {
			return nil, err
		}
		out = out.Adding(page)
	}
	if !st.photo {
		raw, err := helpRaw("comunidad.md")
		if err != nil {
			return nil, err
		}
		a, z := strings.Index(raw, "La foto se sube como archivo"), strings.Index(raw, "No se enlazan imágenes de otros servidores.") // idioma: no
		if a < 0 || z < a {
			return nil, fmt.Errorf("ayuda/comunidad: ya no tiene el párrafo de la foto") // idioma: no
		}
		page, err := parseHelp("comunidad", raw[:a]+"Subir una foto de perfil llegará más adelante: por ahora salen las iniciales. "+raw[z:]) // idioma: no
		if err != nil {
			return nil, err
		}
		out = out.WithPage(page)
	}
	// En la nube no se ejecutan pruebas, y sin jigd publicado tampoco se trabaja desde la máquina: se avisa donde se cuenta.
	if st.Cloud {
		notice := "> " + testsElsewhere + "\n"
		if !st.Remote {
			notice = "> " + testsElsewhere + " " + onboarding.NoJigAddressAny + "\n"
		}
		for _, slug := range []string{"tronco", "enjambre", "enjambre-de-noche", "orquestar-un-enjambre", "issues"} {
			raw, err := helpRaw(slug + ".md")
			if err != nil {
				return nil, err
			}
			head, body, ok := strings.Cut(raw, "\n---\n")
			if !ok {
				return nil, fmt.Errorf("ayuda/%s: sin cabecera", slug) // idioma: no
			}
			page, err := parseHelp(slug, head+"\n---\n\n"+notice+body)
			if err != nil {
				return nil, err
			}
			out = out.WithPage(page)
		}
	}
	const guide = "de-github-a-jighub"
	old := out.BySlug[guide]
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
	return out.WithPage(page), nil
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
			missing = fmt.Errorf("guía de GitHub: ya no tiene «%s»", start) // idioma: no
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
			missing = fmt.Errorf("guía de GitHub: ya no tiene el apartado «%s»", title) // idioma: no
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
			missing = fmt.Errorf("guía de GitHub: ya no tiene «%s»", old) // idioma: no
		}
		body = strings.Replace(body, old, repl, 1)
	}
	if !st.migrateOpen {
		section("Migración asistida", "")                                                                                // idioma: no
		line("**Lo demás**", "**Issues.** Se importan desde `/{org}/{proyecto}/issues/importar`; los pull requests no.") // apuntaba al apartado quitado // idioma: no
	}
	if !st.Remote {
		section("Traer el código", "## Traer el código\n\n"+noRemote+uploadWithout+"\n")          // idioma: no
		phrase(" Al subir tu repositorio, las fusiones de git se aplanan en un solo cambio.", "") // idioma: no
		if st.migrateOpen {
			phrase(" Sube antes el código, para que las versiones y los pull requests cuelguen de su `@N`.", "") // idioma: no
		}
	}
	if st.Cloud {
		line("- **«Unir primero, probar después».**", "- **«Unir primero, probar después».** "+testsElsewhere)                                                                        // idioma: no
		line("| GitHub Actions |", "| GitHub Actions | `check`, `[verify]` y `@verde` | El servidor no ejecuta las pruebas. Ver [Pruebas de tu proyecto](/ayuda/pruebas-propias). |") // idioma: no
		machine := "## Trabajar desde tu máquina\n\n" + onboarding.NoJigAddressAny + " Hoy los cambios entran desde la web: sube archivos o usa el editor.\n"                         // idioma: no
		if st.Remote {
			machine = "## Trabajar desde tu máquina\n\nSigue [Trabajar desde tu máquina, con tus agentes](/ayuda/tu-maquina): instala `jig`, entra con tu cuenta y haz el primer cambio.\n" // idioma: no
		}
		section("Seguir usando git mientras tanto", machine+"\n")
		section("Migrar un equipo con agentes, paso a paso", "")                                                               // idioma: no
		phrase(" (abajo)", "")                                                                                                 // apuntaba al apartado que se acaba de quitar
		phrase("[Conectar jig con esta instalación](/ayuda/conectar-jig)", "[Trabajar en tus proyectos](/ayuda/conectar-jig)") // su título en la nube // idioma: no
		if st.Remote {
			line("| `git remote add` y `git clone url` |", "") // el puente git-remote-jig no se ofrece aquí // idioma: no
		} else {
			section("De git a jig: tabla de comandos", "") // idioma: no
		}
	} else if !st.Remote {
		line("2. **Sube el proyecto**", "2. **Crea el proyecto** en [Nuevo proyecto](/nuevo), sube tu carpeta con «Subir archivos» y abre su «Primeros pasos». La historia de git no viene.") // idioma: no
	}
	return body, missing
}
