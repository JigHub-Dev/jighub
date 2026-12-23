package terminal

// El tabulador en fish. Sale de la misma tabla que el de bash y, además, dice al lado de cada orden para qué es.

import (
	"slices"
	"strings"
)

func guionFish(nombre string, todas []orden) string {
	siguen, rutas := siguientes(todas)
	porRuta := map[string]orden{}
	for _, o := range todas {
		porRuta[o.ruta] = o
	}
	calcula, en := "__"+nombre+"_ruta", "__"+nombre+"_en"
	var b strings.Builder
	b.WriteString("set -g __" + nombre + "_rutas")
	for _, r := range rutas {
		if r != "" {
			b.WriteString(" '" + r + "'")
		}
	}
	// La ruta son las palabras ya escritas que forman el comienzo de una orden. Se calcula una vez por línea: fish pregunta
	// cientos de veces en cada pulsación.
	b.WriteString("\nfunction " + calcula + `
    set -l ruta
    set -l palabras (commandline -opc)
    for p in $palabras[2..]
        set -l sigue (string trim -- "$ruta $p")
        contains -- "$sigue" $__` + nombre + `_rutas; or break
        set ruta $sigue
    end
    echo $ruta
end
function ` + en + `
    set -l linea (commandline -opc)
    if not set -q __` + nombre + `_linea; or test "$linea" != "$__` + nombre + `_linea"
        set -g __` + nombre + `_linea "$linea"
        set -g __` + nombre + `_actual (` + calcula + `)
    end
    test "$__` + nombre + `_actual" = "$argv[1]"
end
set -e __` + nombre + `_linea
`)
	for _, r := range rutas {
		aqui, esOrden := porRuta[r]
		cuando := "complete -c " + nombre + " -n '" + en + " \"" + r + "\"'"
		// Donde no va ningún argumento, el tabulador no ofrece archivos.
		sinArchivos := ""
		if !esOrden || aqui.n+aqui.mas == 0 {
			sinArchivos = " -f"
		}
		for _, s := range siguen[r] {
			opcion, esOpcion := strings.CutPrefix(s, "-")
			if !esOpcion {
				b.WriteString(cuando + sinArchivos + " -a " + s)
				if o, hay := porRuta[strings.TrimSpace(r+" "+s)]; hay {
					b.WriteString(" -d " + citaFish(primeraFrase(o.ayuda)))
				}
				b.WriteString("\n")
				continue
			}
			larga, esLarga := strings.CutPrefix(opcion, "-")
			if esLarga {
				b.WriteString(cuando + " -l " + larga)
			} else {
				b.WriteString(cuando + " -s " + opcion)
				larga = opcion
			}
			if larga == "servidor" || slices.Contains(aqui.valores, larga) {
				b.WriteString(" -r")
			}
			b.WriteString("\n")
		}
		if len(siguen[r]) == 0 && sinArchivos != "" {
			b.WriteString(cuando + " -f\n")
		}
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// primeraFrase es lo que cabe al lado de una orden en la lista del tabulador.
func primeraFrase(ayuda string) string {
	s, _, _ := strings.Cut(ayuda, "\n")
	s, _, _ = strings.Cut(s, ". ")
	s = strings.TrimSuffix(s, ".")
	if r := []rune(s); len(r) > 70 {
		s = string(r[:69]) + "…"
	}
	return s
}

func citaFish(s string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(s) + "'"
}
