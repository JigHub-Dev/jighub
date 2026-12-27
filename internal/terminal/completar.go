package terminal

import (
	"slices"
	"strings"

	"jighub/internal/terminalid"
)

// Completar con el tabulador. El guion se arma de la tabla de órdenes, así que no se queda atrás: palabras de la orden y, detrás, sus
// opciones. Los argumentos (proyectos, números, archivos) los completa el intérprete como siempre.

func ordenesCompletar() []orden {
	return []orden{
		{ruta: "completar", args: "<bash|zsh|fish>", n: 1, sinJSON: true, hacer: (*peticion).completar,
			ayuda: "El guion que completa las órdenes y opciones con el tabulador. Añade a ~/.bashrc: source <(" + terminalid.Nombre + " completar bash)\n" +
				"Con el bash 3.2 que trae macOS esa forma no carga nada, y no avisa: pon en ~/.bash_profile eval \"$(" + terminalid.Nombre + " completar bash)\"\n" +
				"En zsh, a ~/.zshrc: source <(" + terminalid.Nombre + " completar zsh)\nEn fish: " + terminalid.Nombre + " completar fish > ~/.config/fish/completions/" + terminalid.Nombre + ".fish"},
	}
}

func (p *peticion) completar() error {
	switch p.args[0] {
	case "bash":
	case "fish":
		p.di("%s", guionFish(terminalid.Nombre, p.ordenesSegun()))
		return nil
	case "zsh":
		p.di("autoload -Uz compinit bashcompinit; (( $+functions[compdef] )) || compinit; bashcompinit")
	default:
		return uso("Es «completar bash», «completar zsh» o «completar fish».")
	}
	p.di("%s", guionCompletar(terminalid.Nombre, ordenes()))
	return nil
}

// siguientes es lo que puede venir detrás de cada comienzo de orden (palabras y opciones) y esos comienzos en orden.
func siguientes(todas []orden) (map[string][]string, []string) {
	siguen := map[string][]string{}
	for _, o := range todas {
		ruta := ""
		for _, palabra := range strings.Fields(o.ruta) {
			if !slices.Contains(siguen[ruta], palabra) {
				siguen[ruta] = append(siguen[ruta], palabra)
			}
			ruta = strings.TrimSpace(ruta + " " + palabra)
		}
		for _, op := range append(slices.Concat(o.marcas, o.valores), "servidor") {
			if op == "o" {
				siguen[ruta] = append(siguen[ruta], "-o")
				continue
			}
			siguen[ruta] = append(siguen[ruta], "--"+op)
		}
		if !o.sinJSON {
			siguen[ruta] = append(siguen[ruta], "--json", "--campos")
		}
	}
	rutas := make([]string, 0, len(siguen))
	for r := range siguen {
		rutas = append(rutas, r)
	}
	slices.Sort(rutas)
	return siguen, rutas
}

// guionCompletar es la función de bash (zsh la entiende con bashcompinit). Las rutas y las opciones son de la tabla: letras y guiones.
func guionCompletar(nombre string, todas []orden) string {
	siguen, rutas := siguientes(todas)
	funcion := "_" + nombre + "_completar"
	var b strings.Builder
	b.WriteString(funcion + "() {\n  local cur=\"${COMP_WORDS[COMP_CWORD]}\" ruta=\"\" sig=\"\" i\n")
	b.WriteString("  for ((i=1; i<COMP_CWORD; i++)); do\n    case \"${ruta:+$ruta }${COMP_WORDS[i]}\" in\n")
	for _, r := range rutas {
		if r != "" {
			b.WriteString("      \"" + r + "\") ruta=\"${ruta:+$ruta }${COMP_WORDS[i]}\" ;;\n")
		}
	}
	b.WriteString("      *) break ;;\n    esac\n  done\n  case \"$ruta\" in\n")
	for _, r := range rutas {
		b.WriteString("    \"" + r + "\") sig=\"" + strings.Join(siguen[r], " ") + "\" ;;\n")
	}
	b.WriteString("  esac\n  COMPREPLY=($(compgen -W \"$sig\" -- \"$cur\"))\n}\ncomplete -o default -F " + funcion + " " + nombre)
	return b.String()
}
