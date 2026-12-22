package onboarding

// Step es un paso de «Primeros pasos»: un comando que se copia tal cual.
type Step struct {
	Title   string
	Command string // vacío si el paso solo se explica
	Note    string
}

// Guide son los primeros pasos de un proyecto: cómo trabajar con jig, cómo usar el puente con git y, si el proyecto no tiene `jig.toml`,
// el que se sugiere. Los comandos llevan el nombre real del proyecto en jig.
type Guide struct {
	Work   []Step
	Git    []Step
	Config *Config // nil si el proyecto ya tiene jig.toml
}

// Config es el `jig.toml` sugerido para un proyecto que aún no lo tiene.
type Config struct {
	Lang    Lang
	Content string
	Steps   []Step
}

// FirstSteps arma la guía de un proyecto de jigd. `lang` y `hasJigToml` salen de lo que se detectó al importar (o de lo elegido al crear).
// Todo lo que dice existe hoy en jig; el acceso remoto de la CLI (jigd por red) todavía no, así que los comandos asumen la misma máquina.
func FirstSteps(jigdProject string, lang Lang, hasJigToml bool) Guide {
	g := Guide{
		Work: []Step{
			{Title: "Prepara tu terminal", Command: "export PATH=~/.jig/bin:$PATH JIG_AGENT=tu-nombre",
				Note: "JIG_AGENT es quien firma tus cambios. Un agente de IA pone el suyo; una persona, su usuario."},
			{Title: "Pide una carpeta para la tarea y entra en ella", Command: "cd \"$(jig start \"describe la tarea\" --project " + jigdProject + " | head -1)\"",
				Note: "jig start crea tu carpeta y su primera línea es la ruta. Trabaja solo ahí. jig instala en ella, fuera del tronco, el kit para agentes (AGENTS.md, reglas y hooks de Claude Code)."},
			{Title: "Mira qué llevas", Command: "jig status", Note: "Dentro de tu carpeta. «jig diff» muestra el borrador."},
			{Title: "Entra el cambio al tronco", Command: "jig land \"por qué lo haces\"",
				Note: "jig corre el check del proyecto, lo une con lo de los demás y lo entra como @N. Si el proyecto tiene quien lo pruebe, las pruebas largas corren después de entrar: «unir primero, probar después»."},
			{Title: "Libera la carpeta al terminar", Command: "jig release"},
			{Title: "Deja el kit para todos tus proyectos", Command: "jig agent-kit install --global",
				Note: "Una vez por máquina. Instala en ~/.claude las instrucciones de jig para Claude Code."},
		},
		Git: []Step{
			{Title: "Instala el puente (una vez por máquina)", Command: "ln -s ~/.jig/bin/jig /usr/local/bin/git-remote-jig",
				Note: "git-remote-jig es el mismo binario jig con otro nombre; git lo busca en el PATH cuando la dirección empieza por jig::."},
			{Title: "Clona con git", Command: "git clone jig::" + jigdProject,
				Note: "Solo existe la rama main. El servidor mantiene un espejo git con una confirmación por cada @N."},
			{Title: "Empuja con git", Command: "git push origin main",
				Note: "Cada confirmación entra como su propio land, con su check. Si el tronco avanzó, git fetch y git rebase origin/main primero."},
		},
	}
	if !hasJigToml {
		c := &Config{Lang: lang, Content: JigToml(lang)}
		c.Steps = []Step{
			{Title: "Pide una carpeta", Command: "jig start \"jig.toml inicial\" --project " + jigdProject},
			{Title: "Crea jig.toml en la raíz de tu carpeta con el contenido de arriba", Note: "Ajusta check y test a tu proyecto. Sin check, jig land no prueba nada antes de entrar."},
			{Title: "Entra el cambio", Command: "jig land \"jig.toml inicial\""},
		}
		g.Config = c
	}
	return g
}
