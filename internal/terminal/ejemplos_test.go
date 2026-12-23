package terminal

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/terminalid"
)

var (
	rePalabraEjemplo = regexp.MustCompile(`"[^"]*"|\S+`)
	reOrdenEnLinea   = regexp.MustCompile("`(" + terminalid.Nombre + " [^`]+)`")
	rePermisoEjemplo = regexp.MustCompile("`((?:project|user|org|package)\\.[a-z_.]+)`")
)

// faltaEnLaTabla dice qué tiene una orden escrita (sin el nombre del programa) que la tabla no admita; «» si está bien.
// Reparte como `correr`: gana la ruta más larga que encaja y las opciones pueden ir en cualquier sitio.
func faltaEnLaTabla(palabras []string) string {
	todas := ordenes()
	i, largo := -1, 0
	for j, o := range todas {
		if ruta := strings.Fields(o.ruta); len(ruta) > largo && len(palabras) >= len(ruta) && slices.Equal(palabras[:len(ruta)], ruta) {
			i, largo = j, len(ruta)
		}
	}
	if i < 0 {
		return "la orden no está en la tabla"
	}
	o := todas[i]
	sueltos := 0
	for resto := palabras[len(strings.Fields(o.ruta)):]; len(resto) > 0; resto = resto[1:] {
		if resto[0] == "--" { // lo de después son argumentos, aunque empiecen por --
			sueltos += len(resto) - 1
			break
		}
		nombre, opcion := strings.CutPrefix(resto[0], "--")
		if resto[0] == "-o" && slices.Contains(o.valores, "o") {
			nombre, opcion = "o", true
		}
		switch {
		case !opcion:
			sueltos++
		case slices.Contains(o.marcas, nombre) || nombre == "json" && !o.sinJSON:
		case (nombre == "servidor" || slices.Contains(o.valores, nombre)) && len(resto) > 1: // --servidor vale en todas
			resto = resto[1:]
		default:
			return "«" + o.ruta + "» no tiene --" + nombre + " o le falta el valor"
		}
	}
	if sueltos < o.n || sueltos > o.n+o.mas {
		return "sobran o faltan argumentos: " + usoDe(o)
	}
	return ""
}

// palabrasDeOrden parte lo que sigue al nombre del programa, hasta donde empieza lo que es del intérprete.
func palabrasDeOrden(s string) []string {
	var out []string
	for _, x := range rePalabraEjemplo.FindAllString(s, -1) {
		if slices.Contains([]string{"<", ">", "|", "&&", ";", "#"}, x) {
			break
		}
		out = append(out, strings.Trim(x, `"`))
	}
	return out
}

// Los ejemplos de agentes de la ayuda: cada orden y opción está en la tabla, los bloques `sh` no usan otra cosa y los
// permisos que nombran pueden ir en un token.
func TestEjemplosDeAgentesSoloUsanOrdenesDeLaTabla(t *testing.T) {
	raw, err := os.ReadFile("../web/ayuda/agentes-ejemplos.md")
	if err != nil {
		t.Fatal(err)
	}
	texto := strings.NewReplacer("{{terminal}}", terminalid.Nombre, "{{terminal_var}}", variableConfig).Replace(string(raw))
	prefijo := terminalid.Nombre + " "
	bloque, vistas := "", 0
	revisar := func(orden string) {
		vistas++
		if mal := faltaEnLaTabla(palabrasDeOrden(strings.TrimPrefix(orden, prefijo))); mal != "" {
			t.Errorf("%q: %s", orden, mal)
		}
	}
	for _, l := range strings.Split(texto, "\n") {
		l = strings.TrimSpace(l)
		if marca, es := strings.CutPrefix(l, "```"); es {
			bloque = marca
			continue
		}
		if bloque == "" {
			for _, m := range reOrdenEnLinea.FindAllStringSubmatch(l, -1) {
				revisar(m[1])
			}
			continue
		}
		if _, tras, tuberia := strings.Cut(l, "| "+prefijo); tuberia {
			revisar(prefijo + tras)
		} else if strings.HasPrefix(l, prefijo) {
			revisar(l)
		} else if bloque == "sh" && l != "" && !strings.HasPrefix(l, "export ") && !strings.HasPrefix(l, "unset ") {
			t.Errorf("los ejemplos solo usan %s: %q", terminalid.Nombre, l)
		}
	}
	if vistas < 20 {
		t.Errorf("se esperaban las órdenes de los tres ejemplos y se leyeron %d", vistas)
	}
	for _, m := range rePermisoEjemplo.FindAllStringSubmatch(texto, -1) {
		if !authz.IsTokenGrantable(authz.Action(m[1])) {
			t.Errorf("%s no puede ir en un token", m[1])
		}
	}
}

func TestEjemplosElComprobadorRechazaLoQueNoExiste(t *testing.T) {
	for _, mala := range []string{"propuesta aprobar o/p 4", "propuesta diff o/p 4 --linea 2", "issue ver o/p", "issue comentar o/p 12 --texto"} {
		if faltaEnLaTabla(palabrasDeOrden(mala)) == "" {
			t.Errorf("%q pasó", mala)
		}
	}
}

// La página de ayuda de la terminal: que lo que nombra exista lo mira ya TestLaAyudaSoloNombraOrdenesQueExisten; aquí, además,
// sus bloques `sh` son órdenes enteras, con sus argumentos y opciones, y las opciones citadas en la prosa son de su orden.
func TestEjemplosDeLaAyudaDeTerminalCasanConLaTabla(t *testing.T) {
	raw, err := os.ReadFile("../web/ayuda/terminal.md")
	if err != nil {
		t.Fatal(err)
	}
	texto := strings.NewReplacer("{{terminal}}", terminalid.Nombre, "{{terminal_var}}", variableConfig).Replace(string(raw))
	prefijo := terminalid.Nombre + " "
	bloque, enteras := "", 0
	for _, l := range strings.Split(texto, "\n") {
		l = strings.TrimSpace(l)
		if marca, es := strings.CutPrefix(l, "```"); es {
			bloque = marca
			continue
		}
		if bloque == "" {
			for _, m := range reOrdenEnLinea.FindAllStringSubmatch(l, -1) {
				if mal := opcionQueNoTiene(palabrasDeOrden(strings.TrimPrefix(m[1], prefijo))); mal != "" {
					t.Errorf("%q: %s", m[1], mal)
				}
			}
			continue
		}
		if strings.HasPrefix(l, prefijo) {
			enteras++
			if mal := faltaEnLaTabla(palabrasDeOrden(strings.TrimPrefix(l, prefijo))); mal != "" {
				t.Errorf("%q: %s", l, mal)
			}
		}
	}
	if enteras < 40 {
		t.Errorf("se leyeron pocas órdenes en los bloques: %d", enteras)
	}
}

// opcionQueNoTiene mira una orden citada en la prosa, que puede ir sin argumentos o, como en una carpeta de jig, sin el
// proyecto; «» si sus opciones son de ella.
func opcionQueNoTiene(palabras []string) string {
	var ruta, opciones []string
	for _, o := range ordenes() {
		if r := strings.Fields(o.ruta); len(r) > len(ruta) && len(palabras) >= len(r) && slices.Equal(palabras[:len(r)], r) {
			ruta, opciones = r, slices.Concat([]string{"servidor", "json"}, o.marcas, o.valores)
		}
	}
	if ruta == nil {
		return ""
	}
	for _, x := range palabras[len(ruta):] {
		if x == "--" {
			break
		}
		if nombre, es := strings.CutPrefix(x, "--"); es && !slices.Contains(opciones, nombre) {
			return "«" + strings.Join(ruta, " ") + "» no tiene --" + nombre
		}
	}
	return ""
}

// La guía de un agente que lleva un proyecto: cada orden de sus bloques va entera (argumentos y opciones) y las citadas en la
// prosa no llevan opciones que no tengan.
func TestEjemplosDeLaGuiaDelAgenteCasanConLaTabla(t *testing.T) {
	raw, err := os.ReadFile("../../docs/GUIA-AGENTE-JH.md")
	if err != nil {
		t.Fatal(err)
	}
	prefijo := terminalid.Nombre + " "
	bloque, enteras := "", 0
	for _, l := range strings.Split(string(raw), "\n") {
		l = strings.TrimSpace(l)
		if marca, es := strings.CutPrefix(l, "```"); es {
			bloque = marca
			continue
		}
		if bloque == "" {
			for _, m := range reOrdenEnLinea.FindAllStringSubmatch(l, -1) {
				if mal := opcionQueNoTiene(palabrasDeOrden(strings.TrimPrefix(m[1], prefijo))); mal != "" {
					t.Errorf("%q: %s", m[1], mal)
				}
			}
			continue
		}
		if _, tras, tuberia := strings.Cut(l, "| "+prefijo); tuberia {
			l = prefijo + tras
		}
		if strings.HasPrefix(l, prefijo) {
			enteras++
			if mal := faltaEnLaTabla(palabrasDeOrden(strings.TrimPrefix(l, prefijo))); mal != "" {
				t.Errorf("%q: %s", l, mal)
			}
		}
	}
	if enteras < 80 {
		t.Errorf("se leyeron pocas órdenes en los bloques: %d", enteras)
	}
}
