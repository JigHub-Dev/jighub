package terminal

// Lo que no es una orden. Como en gh: el comienzo de varias («jh propuesta») las enseña, lo mal escrito dice la que se
// parece y «--version» dice cuál es este programa. Lo escrito no se repite (puede ser una clave puesta donde no va), salvo el
// nombre de una opción que no existe.

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"jighub/internal/terminalid"
)

func (p *peticion) noEsOrden(args []string, pide bool) error {
	if len(args) > 0 && (args[0] == "--version" || args[0] == "-v") {
		p.di("%s %s", terminalid.Nombre, Version)
		return nil
	}
	if len(args) > 0 && args[0] == "help" {
		p.ayudaGeneral(append([]string{"ayuda"}, args[1:]...))
		return nil
	}
	// Las palabras de la orden son las de antes de la primera opción.
	fin := slices.IndexFunc(args, func(a string) bool { return strings.HasPrefix(a, "-") })
	if fin < 0 {
		fin = len(args)
	}
	palabras := args[:fin]
	if suya := ordenDeGH(palabras); suya != "" { // de_gh.go
		return uso("Así se llama en gh. Aquí es «" + terminalid.Nombre + " " + suya + "».")
	}
	todas := ordenes()
	if err := deOtraForma(todas, palabras); err != nil {
		return err
	}
	grupo, dentro := comienzo(todas, palabras)
	switch {
	case grupo > 0 && grupo == len(palabras):
		lista := p.listaDeGrupo(todas, strings.Join(palabras, " "))
		if pide {
			p.di("%s", lista)
			return nil
		}
		return uso("Falta decir cuál.\n" + lista)
	case pide:
		p.ayudaGeneral(args)
		return nil
	}
	if len(palabras) == 0 { // empieza por una opción
		return uso("La orden va antes que las opciones. Mira: " + terminalid.Nombre + " ayuda")
	}
	antes := strings.Join(palabras[:grupo], " ")
	if parecida := masParecida(palabras[grupo], dentro); parecida != "" {
		escrita := strings.Join(strings.Fields(antes+" "+parecida), " ")
		aviso := p.tr("No conozco esa orden. ¿Querías «") + terminalid.Nombre + " " + escrita + "»?"
		if suya, ok := buscarOrden(todas, escrita); ok {
			return malLlamada(suya, aviso)
		}
		return uso(aviso)
	}
	if grupo > 0 {
		if len(dentro) == 0 { // «ayuda revisar otra-cosa»: antes es una orden entera, no un grupo
			suya, _ := buscarOrden(todas, antes)
			return malLlamada(suya, "No conozco esa orden.")
		}
		return uso("No conozco esa orden.\n" + p.listaDeGrupo(todas, antes))
	}
	return uso("No conozco esa orden. Mira: " + terminalid.Nombre + " ayuda")
}

// malLlamada es el fallo de una orden que existe y está mal escrita: qué pasó, su uso y su ayuda.
func malLlamada(o orden, que string) error {
	f := uso(que + "\nUso: " + usoDe(o) + "\n\n" + o.ayuda)
	f.de = &o
	return f
}

// nombreDeOpcion es lo que tiene pinta de opción. Solo eso se repite en el fallo: lo demás puede ser un secreto tecleado donde
// no va.
var nombreDeOpcion = regexp.MustCompile(`^[a-z]+(-[a-z]+)*$`)

// opcionDesconocida dice cuál es y propone, de las que la orden sí tiene, la que se le parece.
func opcionDesconocida(o orden, escrita string) error {
	que := "Hay una opción que «" + o.ruta + "» no tiene."
	if len(escrita) <= 24 && nombreDeOpcion.MatchString(escrita) {
		que = "«" + o.ruta + "» no tiene la opción --" + escrita + "."
	}
	candidatas := slices.Concat(o.marcas, o.valores, []string{"servidor", "ayuda", "help"})
	if !o.sinJSON {
		candidatas = append(candidatas, "json", "campos")
	}
	parecida := ""
	if i := slices.IndexFunc(otrasOpciones[escrita], func(x string) bool { return slices.Contains(candidatas, x) }); i >= 0 {
		parecida = otrasOpciones[escrita][i]
	} else {
		parecida = masParecida(escrita, candidatas)
	}
	if parecida != "" {
		que += " ¿Querías «--" + parecida + "»?"
	}
	return malLlamada(o, que)
}

// argumentosMal dice si faltan o sobran; si lo que sigue a la orden se parece a una más larga, la propone.
func argumentosMal(o orden, resto, sueltos []string, faltan bool) error {
	que := "Sobran argumentos." + pistaDeSobra(o, sueltos)
	if faltan {
		que = "Faltan argumentos."
	}
	if _, siguen := comienzo(ordenes(), strings.Fields(o.ruta)); len(resto) > 0 {
		if parecida := masParecida(resto[0], siguen); parecida != "" {
			que += " ¿Querías «" + terminalid.Nombre + " " + o.ruta + " " + parecida + "»?"
		}
	}
	return malLlamada(o, que)
}

// comienzo dice cuántas de las palabras forman el principio de alguna orden y qué palabras pueden venir ahí.
func comienzo(todas []orden, palabras []string) (int, []string) {
	n := 0
	for {
		var siguen []string
		encaja := false
		for _, o := range todas {
			partes := strings.Fields(o.ruta)
			if len(partes) <= n || !slices.Equal(partes[:n], palabras[:n]) {
				continue
			}
			siguen = append(siguen, partes[n])
			encaja = encaja || (n < len(palabras) && partes[n] == palabras[n])
		}
		if !encaja {
			return n, siguen
		}
		n++
	}
}

// listaDeGrupo es una línea por cada orden que empieza así.
func (p *peticion) listaDeGrupo(todas []orden, grupo string) string {
	var b strings.Builder
	fmt.Fprintf(&b, p.tr("Órdenes de «%s»:\n"), grupo)
	for _, o := range todas {
		if strings.HasPrefix(o.ruta, grupo+" ") {
			o = p.enSuIdioma(o)
			b.WriteString("\n  " + strings.TrimSpace(terminalid.Nombre+" "+o.ruta+" "+o.args) + "\n      " + primeraFrase(o.ayuda))
		}
	}
	fmt.Fprintf(&b, p.tr("\n\nLas opciones de una: %s ayuda <orden>."), terminalid.Nombre)
	return b.String()
}

// resumenDeGrupos es la ayuda corta: en una línea las órdenes de una sola palabra y, por cada primera palabra con más,
// una línea con lo que le sigue. La lista con opciones son cientos de líneas, que un agente paga en tokens.
func (p *peticion) resumenDeGrupos(todas []orden) string {
	var solas []string
	siguen := map[string][]string{}
	for _, o := range todas {
		grupo, resto, mas := strings.Cut(o.ruta, " ")
		if mas {
			siguen[grupo] = append(siguen[grupo], resto)
		} else {
			solas = append(solas, grupo)
		}
	}
	slices.Sort(solas)
	var b strings.Builder
	fmt.Fprintf(&b, p.tr("Órdenes de una palabra: %s.\n\nDe más palabras («grupo: lo que le sigue»):"), strings.Join(solas, ", "))
	for _, grupo := range slices.Sorted(maps.Keys(siguen)) {
		slices.Sort(siguen[grupo])
		b.WriteString("\n  " + grupo + ": " + strings.Join(siguen[grupo], ", "))
	}
	return b.String()
}

// masParecida es la que está a una o dos letras de lo escrito, o la única que empieza así; «» si no hay una clara.
func masParecida(escrita string, candidatas []string) string {
	mejor, distancia := "", 3
	var empiezan []string
	for _, c := range candidatas {
		if strings.HasPrefix(c, escrita) && !slices.Contains(empiezan, c) {
			empiezan = append(empiezan, c)
		}
		if d := letrasDeDiferencia(escrita, c); d < distancia && d < len([]rune(c)) {
			mejor, distancia = c, d
		}
	}
	if len(empiezan) == 1 && len(escrita) >= 3 {
		return empiezan[0]
	}
	return mejor
}

// letrasDeDiferencia es la distancia de Levenshtein.
func letrasDeDiferencia(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	if len(ra) > 40 || len(rb) > 40 {
		return 99
	}
	antes := make([]int, len(rb)+1)
	for j := range antes {
		antes[j] = j
	}
	for i := range ra {
		fila := make([]int, len(rb)+1)
		fila[0] = i + 1
		for j := range rb {
			cambio := antes[j]
			if ra[i] != rb[j] {
				cambio++
			}
			fila[j+1] = min(cambio, antes[j+1]+1, fila[j]+1)
		}
		antes = fila
	}
	return antes[len(rb)]
}
