package web

import (
	"fmt"
	"strings"

	"jighub/docs"
)

// La ayuda no ofrece lo que esta instalación tiene apagado: importar desde git, migrar, la foto de perfil, y en la nube las pruebas y (sin jigd
// publicado) trabajar con jig desde la máquina de la persona. Se cambian esos trozos de las páginas que lo cuentan. Cada trozo tiene
// que seguir en su archivo; TestAyudaPorInstalacion falla si alguien lo reescribe y aquí no.

// helpState es lo que cambia la ayuda de una instalación a otra. upload son las órdenes para subir un repositorio
// (ayuda/traer-repositorio.md) y caps sus topes.
type helpState struct {
	cloud, remote, importOpen, migrateOpen, photo bool
	upload, caps                                  string
}

const importLater = "Importar desde git con su historia llegará más adelante."

// uploadFromHere va en vez de importLater con jig abierto por red: el código lo sube la persona.
const uploadFromHere = "El servidor no descarga repositorios de otro sitio: el código lo subes tú desde tu computadora, con su historia. " +
	"Abre [Nuevo proyecto](/nuevo), deja marcada **Voy a subir un repositorio que ya tengo** y al crearlo salen las órdenes."

// testsElsewhere vale con runner y sin él: cómo quedan los cambios lo cuenta la página de pruebas.
const testsElsewhere = "En esta instalación el servidor no ejecuta las pruebas de tu proyecto. Cómo quedan los cambios, en [Pruebas de tu proyecto](/ayuda/pruebas-propias)."

type helpSwap struct{ old, new string }

var helpImportOff = map[string][]helpSwap{
	"crear-proyecto": {
		{"resumen: Empieza uno vacío o impórtalo desde GitHub con su historia.", "resumen: Empieza un proyecto vacío o desde una plantilla."},
		// la captura del formulario enseña el enlace para importar
		{"[![Formulario de proyecto nuevo](/ayuda/img/nuevo-proyecto.jpg)](/ayuda/img/nuevo-proyecto.jpg)\n", ""},
		{"## Traerlo de GitHub\n", "## Si ya tienes el código\n\n" + importLater + " Hoy, crea el proyecto y sube tu carpeta con «Subir archivos»: entra sin su historia.\n"},
	},
	"empezar":      {{"[Crea un proyecto o tráelo de GitHub](/ayuda/crear-proyecto)", "[Crea un proyecto](/ayuda/crear-proyecto)"}},
	"conectar-jig": {{"- [Crea un proyecto](/nuevo) o [impórtalo desde git](/importar) con su historia.", "- [Crea un proyecto](/nuevo)."}},
}

// helpImportUpload son los trozos sin importar y con jig abierto por red: lo apagado es que el servidor descargue, no traer código.
var helpImportUpload = map[string][]helpSwap{
	"crear-proyecto": {
		{"resumen: Empieza uno vacío o impórtalo desde GitHub con su historia.", "resumen: Empieza un proyecto vacío, desde una plantilla o con el repositorio que ya tienes."},
		{"[![Formulario de proyecto nuevo](/ayuda/img/nuevo-proyecto.jpg)](/ayuda/img/nuevo-proyecto.jpg)\n", ""},
		{"## Traerlo de GitHub\n", "## Si ya tienes el código\n\n" + uploadFromHere + "\n"},
	},
	"conectar-jig": {{"- [Crea un proyecto](/nuevo) o [impórtalo desde git](/importar) con su historia.", "- [Crea un proyecto](/nuevo) o [trae el repositorio que ya tienes](/nuevo) con su historia."}},
	// solo existe en la nube (cabecera «solo: remoto»)
	"traer-repositorio": {{"## Las órdenes\n", "## Si tienes su dirección\n\nPuedes pegarla en **Dirección del repositorio**, en [Nuevo proyecto](/nuevo): las órdenes salen con el `git clone` delante. " +
		"Tiene que ser https, sin usuario ni clave. El servidor no se conecta a ella ni la guarda.\n\n## Las órdenes\n"}},
}

// cutAfter son los apartados que, sin importar, sobran enteros desde su título: su trozo de arriba los sustituye.
var cutAfter = map[string]bool{"crear-proyecto": true}

func withoutImport(swaps map[string][]helpSwap, slug, raw string) (string, error) {
	for i, w := range swaps[slug] {
		if !strings.Contains(raw, w.old) {
			return "", fmt.Errorf("ayuda/%s: ya no tiene «%s»", slug, w.old)
		}
		if cutAfter[slug] && i == len(swaps[slug])-1 {
			before, _, _ := strings.Cut(raw, w.old)
			return before + w.new, nil
		}
		raw = strings.Replace(raw, w.old, w.new, 1)
	}
	return raw, nil
}

// installHelp adapta la ayuda ya montada a la instalación. maquina rellena la página de la nube.
func installHelp(base *Help, st helpState, maquina string) (*Help, error) {
	out := base
	if st.importOpen && !st.migrateOpen { // sin importar, crear-proyecto ya pierde el apartado entero
		raw, err := helpRaw("crear-proyecto.md")
		if err != nil {
			return nil, err
		}
		const offer = "Para traer además issues, etiquetas y versiones, usa **Migra desde GitHub** en esa misma página. "
		if !strings.Contains(raw, offer) {
			return nil, fmt.Errorf("ayuda/crear-proyecto: ya no tiene «%s»", offer)
		}
		const whole = "\n\nPara traer de una vez **todos los repositorios"
		before, after, ok := strings.Cut(strings.Replace(raw, offer, "", 1), whole)
		if !ok {
			return nil, fmt.Errorf("ayuda/crear-proyecto: ya no tiene el párrafo de traer una cuenta")
		}
		_, rest, _ := strings.Cut(after, "\n") // el párrafo es una línea
		page, err := parseHelp("crear-proyecto", before+"\n"+rest)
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
	if !st.importOpen {
		swaps := helpImportOff
		if st.remote {
			swaps = helpImportUpload
		}
		for slug := range swaps {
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
			text, err := withoutImport(swaps, slug, raw)
			if err != nil {
				return nil, err
			}
			page, err := parseHelp(slug, strings.NewReplacer("{{maquina}}", maquina, "{{subir}}", st.upload, "{{topes}}", st.caps).Replace(text))
			if err != nil {
				return nil, err
			}
			out = out.withPage(page)
		}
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
		for _, slug := range []string{"tronco", "enjambre", "issues"} {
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

func helpRaw(name string) (string, error) {
	raw, err := helpFS.ReadFile("ayuda/" + name)
	return strings.ReplaceAll(string(raw), "\r\n", "\n"), err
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
	if !st.importOpen {
		code := importLater + " Hoy, [crea un proyecto](/nuevo) y sube tu carpeta con «Subir archivos»: entra sin su historia."
		rest := "El código todavía no se trae."
		if st.remote {
			code, rest = uploadFromHere, "El código lo subes tú desde tu computadora."
		}
		section("Traer el código con Importar", "## Traer el código\n\n"+code+"\n")
		assisted := "" // sin importar, migrar sigue sirviendo para un proyecto que ya existe
		if st.migrateOpen {
			assisted = "## Issues y versiones\n\n[Migrar desde GitHub](/migrar/github), [desde GitLab](/migrar/gitlab) o [desde Gitea o Forgejo](/migrar/gitea) trae a un proyecto que ya existe sus etiquetas, hitos, issues, versiones y pull requests cerrados. " + rest + "\n"
		}
		section("Migración asistida", assisted)
		phrase(" Al importar, las fusiones de git se aplanan en un solo cambio.", "")
	} else if !st.migrateOpen {
		section("Migración asistida", "")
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
	} else if !st.importOpen {
		step := "2. **Crea el proyecto** en [Nuevo proyecto](/nuevo), sube tu carpeta con «Subir archivos» y abre su «Primeros pasos». La historia de git no viene."
		if st.remote {
			step = "2. **Sube el proyecto**: en [Nuevo proyecto](/nuevo), deja marcada **Voy a subir un repositorio que ya tengo**; al crearlo salen las órdenes para subirlo con su historia."
		}
		line("2. **Importa el proyecto**", step)
	}
	return body, missing
}
