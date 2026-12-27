package web

import (
	"fmt"
	"strings"

	"jighub/docs"
	"jighub/internal/idioma"
	"jighub/internal/onboarding"
	"jighub/internal/web/vistas/vcomunidad"
)

// La ayuda no ofrece lo que esta instalación tiene apagado: migrar, la foto de perfil, subir un repositorio (sin jigd publicado), y en la nube
// las pruebas y (sin jigd publicado) trabajar con jig desde la máquina de la persona. Se cambian esos trozos de las páginas que lo cuentan. Cada trozo tiene
// que seguir en su archivo; TestAyudaPorInstalacion falla si alguien lo reescribe y aquí no.

// helpState es lo que cambia la ayuda de una instalación a otra. Upload son las órdenes para subir un repositorio
// (ayuda/traer-repositorio.md) y caps sus topes; en es lo mismo para las páginas escritas en inglés.
// Install son las órdenes de instalar jig (ayuda/clonar-sin-cuenta.md), iguales en los dos.
type helpState struct {
	Cloud, Remote, migrateOpen, photo bool
	Upload, UploadGit, caps, Install  string
	en                                helpFill
}

// helpFill son los huecos que rellena la instalación.
type helpFill struct{ maquina, upload, uploadGit, caps string }

// installLink es la frase de «Clonar sin cuenta» que manda a otra página por las órdenes de instalar: donde se sabe la
// dirección, van ahí mismo.
var installLink = map[idioma.Lengua]string{
	idioma.ES: " Las órdenes, en [Conectar jig con esta instalación](/ayuda/conectar-jig).", // idioma: no
	idioma.EN: " The commands are in [Connecting jig to this installation](/ayuda/conectar-jig).",
}

// uploadFromHere es lo que dicen las páginas sobre traer código; noRemote va en su lugar sin la dirección de jig para la red.
const uploadFromHere = "El servidor no descarga repositorios de otro sitio: el código lo subes tú desde tu computadora, con su historia. " + // idioma: no
	"Abre [Nuevo proyecto](/nuevo), deja marcada **Voy a subir un repositorio que ya tengo** y al crearlo salen las órdenes." // idioma: no

const noRemote = "Traer un repositorio con su historia va por jig. " + onboarding.NoJigAddressAny // idioma: no

const uploadWithout = " Mientras tanto, crea el proyecto y sube tu carpeta con «Subir archivos»: entra sin su historia." // idioma: no

const noAddressEN = "The jig address for the network is missing: ask whoever runs the installation for it (it is the JIGHUB_JIGD_PUBLIC_URL setting)."

const noRemoteEN = "Bringing a repository with its history goes through jig. " + noAddressEN

const uploadWithoutEN = " In the meantime, create the project and upload your folder with “Upload files”: it comes in without its history."

// helpNoAddress avisa de que falta la dirección de jig para la red.
func helpNoAddress(lang idioma.Lengua) string {
	return helpText(lang, onboarding.NoJigAddressAny, noAddressEN)
}

// testsElsewhere vale con runner y sin él: cómo quedan los cambios lo cuenta la página de pruebas.
const testsElsewhere = "En esta instalación el servidor no ejecuta las pruebas de tu proyecto. Cómo quedan los cambios, en [Pruebas de tu proyecto](/ayuda/pruebas-propias)." // idioma: no

const testsElsewhereEN = "On this installation the server does not run your project's tests. What happens to your changes is explained in [your project's tests](/ayuda/pruebas-propias)."

func helpTestsElsewhere(lang idioma.Lengua) string {
	return helpText(lang, testsElsewhere, testsElsewhereEN)
}

// helpSwap cambia un trozo de una página: Old por new o, si hay line, la primera línea que contiene todo lo de line (con new
// vacío se quita con su línea en blanco). En las páginas en inglés se reconoce la línea por lo que no se traduce (enlaces y
// órdenes), no por su redacción.
type helpSwap struct {
	Old, new string
	line     []string
}

// helpNoRemote son los trozos que cambian con jig cerrado por red: no se puede subir un repositorio.
var helpNoRemote = map[idioma.Lengua]map[string][]helpSwap{
	idioma.ES: {
		"crear-proyecto": {
			{Old: "resumen: Empieza un proyecto vacío, desde una plantilla o con el repositorio que ya tienes.", new: "resumen: Empieza un proyecto vacío o desde una plantilla."}, // idioma: no
			{Old: uploadFromHere, new: noRemote + uploadWithout},
		},
		"empezar":      {{Old: "[Crea un proyecto o trae el que ya tienes](/ayuda/crear-proyecto)", new: "[Crea un proyecto](/ayuda/crear-proyecto)"}},               // idioma: no
		"conectar-jig": {{Old: "- [Crea un proyecto](/nuevo) o [trae el repositorio que ya tienes](/nuevo) con su historia.", new: "- [Crea un proyecto](/nuevo)."}}, // idioma: no
	},
	idioma.EN: {
		"crear-proyecto": {
			{line: []string{"resumen: "}, new: "resumen: Start an empty project or one from a template."},
			{line: []string{"](/nuevo)", "**"}, new: noRemoteEN + uploadWithoutEN},
		},
		"empezar":      {{line: []string{"](/ayuda/crear-proyecto)"}, new: "1. [Create a project](/ayuda/crear-proyecto)."}},
		"conectar-jig": {{line: []string{"- [", "](/nuevo)"}, new: "- [Create a project](/nuevo)."}},
	},
}

// apply hace el cambio en raw; false si ya no está lo que cambia.
func (w helpSwap) apply(raw string) (string, bool) {
	if w.line == nil {
		return strings.Replace(raw, w.Old, w.new, 1), strings.Contains(raw, w.Old)
	}
	lines := strings.Split(raw, "\n")
next:
	for i, l := range lines {
		for _, has := range w.line {
			if !strings.Contains(l, has) {
				continue next
			}
		}
		switch {
		case w.new != "":
			lines[i] = w.new
		case i+1 < len(lines) && lines[i+1] == "":
			lines = append(lines[:i], lines[i+2:]...)
		default:
			lines = append(lines[:i], lines[i+1:]...)
		}
		return strings.Join(lines, "\n"), true
	}
	return raw, false
}

func swapHelp(slug, raw string, lang idioma.Lengua) (string, error) {
	for _, w := range helpNoRemote[lang][slug] {
		out, ok := w.apply(raw)
		if !ok {
			return "", fmt.Errorf("ayuda/%s (%s): ya no tiene «%s%s»", slug, lang, w.Old, strings.Join(w.line, " ")) // idioma: no
		}
		raw = out
	}
	return raw, nil
}

// withoutMigrate quita el párrafo de migrar, que empieza por start; en inglés es la línea que enlaza la pantalla de migrar.
func withoutMigrate(slug, raw, start string, lang idioma.Lengua) (string, error) {
	missing := fmt.Errorf("ayuda/%s (%s): ya no tiene el párrafo de migrar", slug, lang) // idioma: no
	if lang == idioma.EN {
		out, ok := helpSwap{line: []string{"](/migrar/github)"}}.apply(raw)
		if !ok {
			return "", missing
		}
		return out, nil
	}
	before, after, ok := strings.Cut(raw, start)
	if !ok {
		return "", missing
	}
	_, rest, _ := strings.Cut(after, "\n") // el párrafo es una línea
	return before + "\n" + rest, nil
}

// withoutPhoto cambia lo que la página de comunidad dice de subir la foto de perfil.
func withoutPhoto(raw string, lang idioma.Lengua) (string, error) {
	missing := fmt.Errorf("ayuda/comunidad (%s): ya no tiene el párrafo de la foto", lang) // idioma: no
	if lang == idioma.EN {
		out, ok := helpSwap{line: []string{"jh perfil foto "}, new: "Uploading a profile photo is coming later: for now your initials are shown. " +
			"Images from other servers are not linked. Hiding your profile: `jh perfil editar --oculto si`, only a person."}.apply(raw)
		if !ok {
			return "", missing
		}
		return out, nil
	}
	a, z := strings.Index(raw, "La foto se sube como archivo"), strings.Index(raw, "No se enlazan imágenes de otros servidores.") // idioma: no
	if a < 0 || z < a {
		return "", missing
	}
	return raw[:a] + "Subir una foto de perfil llegará más adelante: por ahora salen las iniciales. " + raw[z:], nil // idioma: no
}

// installHelp adapta la ayuda ya montada a la instalación. maquina rellena la página de la nube, en español.
func installHelp(base *vcomunidad.Help, st helpState, maquina string) (*vcomunidad.Help, error) {
	out := base
	fill := map[idioma.Lengua]*strings.Replacer{}
	for lang, f := range map[idioma.Lengua]helpFill{idioma.ES: {maquina, st.Upload, st.UploadGit, st.caps}, idioma.EN: st.en} {
		fill[lang] = strings.NewReplacer("{{maquina}}", f.maquina, "{{subir}}", f.upload, "{{subir_git}}", f.uploadGit, "{{topes}}", f.caps)
	}
	type source struct {
		name, text string
		lang       idioma.Lengua
	}
	read := func(name string) (source, error) {
		text, lang, err := helpRaw(name, base.Lang)
		return source{name, text, lang}, err
	}
	parse := func(slug string, s source) (*vcomunidad.HelpPage, error) {
		return parseHelpFrom(s.name, slug, fill[s.lang].Replace(s.text), s.lang)
	}
	edited := map[string]source{} // página → su texto ya cambiado
	if !st.Remote {
		for slug := range helpNoRemote[idioma.ES] {
			name := slug + ".md"
			if slug == "conectar-jig" {
				if !st.Cloud {
					continue
				}
				name = slug + ".nube.md"
			}
			s, err := read(name)
			if err != nil {
				return nil, err
			}
			if s.text, err = swapHelp(slug, s.text, s.lang); err != nil {
				return nil, err
			}
			edited[slug] = s
		}
	}
	if !st.migrateOpen {
		s, ok := edited["crear-proyecto"]
		if !ok {
			var err error
			if s, err = read("crear-proyecto.md"); err != nil {
				return nil, err
			}
		}
		var err error
		if s.text, err = withoutMigrate("crear-proyecto", s.text, "\n\nPara traer además", s.lang); err != nil { // idioma: no
			return nil, err
		}
		edited["crear-proyecto"] = s
	}
	if st.Remote { // «Primeros pasos» enlaza la página de subir: en la instalación propia no viene montada
		s, err := read("traer-repositorio.md")
		if err != nil {
			return nil, err
		}
		edited["traer-repositorio"] = s
	}
	if st.Remote && st.Install != "" {
		s, err := read("clonar-sin-cuenta.md")
		if err != nil {
			return nil, err
		}
		link := installLink[s.lang]
		if !strings.Contains(s.text, link) {
			return nil, fmt.Errorf("ayuda/clonar-sin-cuenta (%s): ya no tiene «%s»", s.lang, link) // idioma: no
		}
		s.text = strings.Replace(s.text, link, "\n\n   ```sh\n   "+strings.ReplaceAll(st.Install, "\n", "\n   ")+"\n   ```\n", 1)
		edited["clonar-sin-cuenta"] = s
	}
	for slug, s := range edited {
		page, err := parse(slug, s)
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
		s, err := read("discusiones.md")
		if err != nil {
			return nil, err
		}
		if s.text, err = withoutMigrate("discusiones", s.text, "\n\nSi el proyecto viene de GitHub, sus discusiones", s.lang); err != nil { // idioma: no
			return nil, err
		}
		page, err := parse("discusiones", s)
		if err != nil {
			return nil, err
		}
		out = out.WithPage(page)
	}
	if !st.Remote { // el código y la ayuda la enlazan (un puntero de Git LFS): dice qué falta en vez de dar 404
		page, err := parseHelp("traer-repositorio", helpText(base.Lang,
			"---\ntitulo: Traer un repositorio de tu computadora\nresumen: Lo que falta en esta instalación para subir un repositorio con su historia.\ngrupo: Empezar\norden: 5\n---\n\n"+noRemote+uploadWithout+"\n",       // idioma: no
			"---\ntitulo: Bringing a repository from your computer\nresumen: What this installation is missing to upload a repository with its history.\ngrupo: Empezar\norden: 5\n---\n\n"+noRemoteEN+uploadWithoutEN+"\n")) // idioma: no
		if err != nil {
			return nil, err
		}
		out = out.Adding(page)
	}
	if !st.photo {
		s, err := read("comunidad.md")
		if err != nil {
			return nil, err
		}
		if s.text, err = withoutPhoto(s.text, s.lang); err != nil {
			return nil, err
		}
		page, err := parse("comunidad", s)
		if err != nil {
			return nil, err
		}
		out = out.WithPage(page)
	}
	// En la nube no se ejecutan pruebas, y sin jigd publicado tampoco se trabaja desde la máquina: se avisa donde se cuenta.
	if st.Cloud {
		for _, slug := range []string{"tronco", "enjambre", "enjambre-de-noche", "orquestar-un-enjambre", "issues"} {
			s, err := read(slug + ".md")
			if err != nil {
				return nil, err
			}
			notice := "> " + helpTestsElsewhere(s.lang)
			if !st.Remote {
				notice += " " + helpNoAddress(s.lang)
			}
			head, body, ok := strings.Cut(s.text, "\n---\n")
			if !ok {
				return nil, fmt.Errorf("ayuda/%s: sin cabecera", slug) // idioma: no
			}
			page, err := parseHelpFrom(s.name, slug, head+"\n---\n\n"+notice+"\n"+body, s.lang)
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
	text, lang := guideSource(guide, docs.GuiaGitHub, base.Lang)
	body, err := guideFor(text, st, lang)
	if err != nil {
		return nil, err
	}
	if lang != base.Lang {
		body = "\n" + helpUntranslated() + body
	}
	page, err := parseHelp(guide, fmt.Sprintf("---\ntitulo: %s\nresumen: %s\ngrupo: %s\norden: %d\n---\n%s", old.Title, old.Summary, old.Group, old.Order, body))
	if err != nil {
		return nil, err
	}
	return out.WithPage(page), nil
}

// guidePhrases son los trozos de la guía de GitHub, en un idioma, que cambian según la instalación.
type guidePhrases struct {
	migration, rest, restNow                string
	code, codeHead, flatten, uploadFirst    string
	merge, mergeLead, actions, actionsNow   string
	machine, byWeb, byJig, keepGit, team    string
	below, connect, connectCloud, gitRemote string
	commands, uploadStep, createStep        string
}

var helpGuide = map[idioma.Lengua]guidePhrases{
	idioma.ES: {
		migration: "Migración asistida", rest: "**Lo demás**", // idioma: no
		restNow: "**Issues.** Se importan desde `/{org}/{proyecto}/issues/importar`; los pull requests no.", // idioma: no
		code:    "Traer el código", codeHead: "## Traer el código",                                          // idioma: no
		flatten:     " Al subir tu repositorio, las fusiones de git se aplanan en un solo cambio.",                // idioma: no
		uploadFirst: " Sube antes el código, para que las versiones y los pull requests cuelguen de su `@N`.",     // idioma: no
		merge:       "- **«Unir primero, probar después».**", mergeLead: "- **«Unir primero, probar después».** ", // idioma: no
		actions:    "| GitHub Actions |",
		actionsNow: "| GitHub Actions | `check`, `[verify]` y `@verde` | El servidor no ejecuta las pruebas. Ver [Pruebas de tu proyecto](/ayuda/pruebas-propias). |", // idioma: no
		machine:    "## Trabajar desde tu máquina",                                                                                                                    // idioma: no
		byWeb:      " Hoy los cambios entran desde la web: sube archivos o usa el editor.",                                                                            // idioma: no
		byJig:      "Sigue [Trabajar desde tu máquina, con tus agentes](/ayuda/tu-maquina): instala `jig`, entra con tu cuenta y haz el primer cambio.",               // idioma: no
		keepGit:    "Seguir usando git mientras tanto", team: "Migrar un equipo con agentes, paso a paso",                                                             // idioma: no
		below: " (abajo)", connect: "[Conectar jig con esta instalación](/ayuda/conectar-jig)", connectCloud: "[Trabajar en tus proyectos](/ayuda/conectar-jig)", // idioma: no
		gitRemote: "| `git remote add` y `git clone url` |", commands: "De git a jig: tabla de comandos", uploadStep: "2. **Sube el proyecto**", // idioma: no
		createStep: "2. **Crea el proyecto** en [Nuevo proyecto](/nuevo), sube tu carpeta con «Subir archivos» y abre su «Primeros pasos». La historia de git no viene.", // idioma: no
	},
	idioma.EN: {
		migration: "Assisted migration", rest: "**Everything else**",
		restNow: "**Issues.** You import them from `/{org}/{proyecto}/issues/importar`; pull requests are not imported.",
		code:    "Bringing your code", codeHead: "## Bringing your code",
		flatten:     " When you upload your repository, git merges are flattened into a single change.",
		uploadFirst: " Upload the code first, so that releases and pull requests hang from their `@N`.",
		merge:       "- **“Merge first, test later.”**", mergeLead: "- **“Merge first, test later.”** ",
		actions:    "| GitHub Actions |",
		actionsNow: "| GitHub Actions | `check`, `[verify]` and `@verde` | The server does not run tests. See [your project's tests](/ayuda/pruebas-propias). |",
		machine:    "## Working from your machine",
		byWeb:      " For now, changes land from the web: upload files or use the editor.",
		byJig:      "Follow [working from your machine, with your agents](/ayuda/tu-maquina): install `jig`, sign in with your account and make your first change.",
		keepGit:    "Keep using git in the meantime", team: "Moving a team with agents, step by step",
		below: " (below)", connect: "[Connect jig to this installation](/ayuda/conectar-jig)", connectCloud: "[Work on your projects](/ayuda/conectar-jig)",
		gitRemote: "| `git remote add` and `git clone url` |", commands: "From git to jig: command table", uploadStep: "2. **Upload the project**",
		createStep: "2. **Create the project** in [New project](/nuevo), upload your folder with “Upload files” and open its “Getting started”. The git history does not come along.",
	},
}

// guideFor quita de la guía de GitHub, escrita en lang y ya sin título, lo que la instalación no tiene: un apartado entero o una
// frase se cambian por lo que sí funciona.
func guideFor(body string, st helpState, lang idioma.Lengua) (string, error) {
	g := helpGuide[lang]
	var missing error
	// line cambia la línea entera que empieza por start.
	line := func(start, repl string) {
		a := strings.Index(body, "\n"+start)
		if a < 0 {
			missing = fmt.Errorf("guía de GitHub (%s): ya no tiene «%s»", lang, start) // idioma: no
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
			missing = fmt.Errorf("guía de GitHub (%s): ya no tiene el apartado «%s»", lang, title) // idioma: no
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
			missing = fmt.Errorf("guía de GitHub (%s): ya no tiene «%s»", lang, old) // idioma: no
		}
		body = strings.Replace(body, old, repl, 1)
	}
	if !st.migrateOpen {
		section(g.migration, "")
		line(g.rest, g.restNow) // apuntaba al apartado quitado
	}
	if !st.Remote {
		section(g.code, g.codeHead+"\n\n"+helpText(lang, noRemote+uploadWithout, noRemoteEN+uploadWithoutEN)+"\n")
		phrase(g.flatten, "")
		if st.migrateOpen {
			phrase(g.uploadFirst, "")
		}
	}
	if st.Cloud {
		line(g.merge, g.mergeLead+helpTestsElsewhere(lang))
		line(g.actions, g.actionsNow)
		machine := g.machine + "\n\n" + helpNoAddress(lang) + g.byWeb + "\n"
		if st.Remote {
			machine = g.machine + "\n\n" + g.byJig + "\n"
		}
		section(g.keepGit, machine+"\n")
		section(g.team, "")
		phrase(g.below, "")               // apuntaba al apartado que se acaba de quitar
		phrase(g.connect, g.connectCloud) // su título en la nube
		if st.Remote {
			line(g.gitRemote, "") // el puente git-remote-jig no se ofrece aquí
		} else {
			section(g.commands, "")
		}
	} else if !st.Remote {
		line(g.uploadStep, g.createStep)
	}
	return body, missing
}
