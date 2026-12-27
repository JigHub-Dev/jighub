// Package terminal es el programa de terminal de jighub: issues, propuestas, revisión, avisos y versiones sobre /api/v1.
// Solo usa la biblioteca estándar, salvo «mcp», que usa el SDK de MCP. Diseño: docs/diseno/TERMINAL.md.
package terminal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"jighub/internal/terminalid"
)

// Códigos de salida.
const (
	salidaBien     = 0
	salidaOtro     = 1
	salidaUso      = 2
	salidaSesion   = 3
	salidaPermiso  = 4
	salidaNoExiste = 5
	salidaChoque   = 6
	salidaRechazo  = 7
	salidaServidor = 8
	salidaPlazo    = 9 // «esperar»: pasó --max
)

// codigoDeSalida es el «code» que lleva con --json un fallo que no viene del servidor.
var codigoDeSalida = map[int]string{salidaOtro: "error", salidaUso: "usage", salidaSesion: "no_session", salidaPermiso: "forbidden",
	salidaNoExiste: "not_found", salidaChoque: "conflict", salidaRechazo: "rejected", salidaServidor: "unavailable", salidaPlazo: "timeout"}

// pidioJSON mira los argumentos tal como llegaron: una orden mal escrita falla antes de leer --json.
func pidioJSON(args []string) bool {
	return slices.ContainsFunc(args, func(a string) bool {
		return a == "--json" || a == "--campos" || strings.HasPrefix(a, "--campos=")
	})
}

type falla struct {
	salida int
	msg    string
	de     *orden // la orden mal escrita, para decir su uso en el idioma de quien llama
	json   []byte // la respuesta de error del servidor, para --json
	estado int    // el estado HTTP de esa respuesta; 0: no la hubo
	espera int    // los segundos de su Retry-After; 0: no vino
	causa  error  // el fallo de red que dejó el envío sin respuesta; nil: no fue la red
}

func (f *falla) Error() string { return f.msg }

func fallo(salida int, msg string) *falla { return &falla{salida: salida, msg: msg} }
func uso(msg string) *falla               { return fallo(salidaUso, msg) }

// Entorno es todo lo que el programa toca de fuera; las pruebas ponen el suyo.
type Entorno struct {
	Args              []string
	Entrada           io.Reader
	EntradaEsTerminal bool
	Salida, Errores   io.Writer
	Var               func(string) string
	Maquina, Sistema  string
	Transporte        http.RoundTripper // nil: la red de verdad
	Dormir            func(context.Context, time.Duration) error
	Ahora             func() time.Time
	// Jig corre `jig` en una carpeta y devuelve lo que escribe (nil: el de la máquina).
	Jig func(ctx context.Context, dir string, args ...string) ([]byte, error)
	// Programa es el archivo que «actualizar» reemplaza («»: el que está corriendo).
	Programa string
	// Dir es la carpeta en la que se está («»: la del proceso).
	Dir string
	// InglesSiNoLoDice: con un sistema que no dice ni español ni inglés se habla inglés, como la web. Lo pone el programa.
	InglesSiNoLoDice bool
}

// orden es una orden del programa: de ella salen el reparto, la comprobación de los argumentos y la ayuda.
type orden struct {
	ruta    string // «propuesta ver»
	args    string // los posicionales, como se enseñan: «<org/proyecto> <número>»
	opts    string // las opciones con valor y las marcas, como se enseñan
	n       int    // cuántos posicionales
	mas     int    // cuántos posicionales más pueden venir
	valores []string
	// repetibles son las de `valores` que se pueden escribir varias veces: llegan juntas en peticion.repetidas.
	repetibles []string
	marcas     []string
	ayuda      string
	sinJSON    bool
	hacer      func(*peticion) error
}

type opcionEscrita struct{ nombre, valor string }

// peticion es una orden ya leída.
type peticion struct {
	ctx      context.Context
	e        *Entorno
	out, err io.Writer // filtrados
	ocultos  *secretos
	args     []string
	valores  map[string]string
	// repetidas guarda, por opción, cada valor de las repetibles, en el orden en que se escribieron.
	repetidas map[string][]string
	// enOrden son las mismas tal como se escribieron, para las que se emparejan entre sí (--antes y --despues).
	enOrden []opcionEscrita
	marcas  map[string]bool
	alm     almacen
	orden   string   // la que corre, ya con sus argumentos bien
	elegida *almacen // la carpeta del servidor de esta orden, cuando ya se eligió
	destino string   // el servidor pedido, si algo lo nombró
	// leida es la última sesión que se leyó: cada lectura del llavero lanza un programa (ranuras.go).
	leida *sesionLeida
	// porVencer recoge lo que el servidor diga del vencimiento del token (vence.go).
	porVencer *vencimientoOido
	// soloRevisar: «jh subir» hace sus comprobaciones y se para antes de crear o subir (subir_varios.go).
	soloRevisar bool
	// fija es una sesión que no está guardada en ningún sitio y manda sobre las guardadas (subir_ci.go).
	fija *sesion
	// sinCrear: nadie está delante, así que «jh subir» no crea un proyecto que falte.
	sinCrear bool
	// ingles: la ayuda y la salida se dicen en inglés (ingles.go).
	ingles bool
	// proyectoPuesto es el proyecto que la orden usó sin que se escribiera, y de dónde salió.
	proyectoPuesto string
	// calla son los principios de los renglones de error de jig que no se repiten (subir_casos.go).
	calla []string
}

func (p *peticion) json() bool { return p.marcas["json"] }

func (p *peticion) di(formato string, a ...any) { fmt.Fprintf(p.out, p.tr(formato)+"\n", a...) }

// Ejecutar corre una orden y devuelve el código de salida.
func Ejecutar(ctx context.Context, e Entorno) int {
	if e.Dormir == nil {
		e.Dormir = dormir
	}
	if e.Ahora == nil {
		e.Ahora = time.Now
	}
	if e.Var == nil {
		e.Var = func(string) string { return "" }
	}
	ocultos := &secretos{}
	p := &peticion{ctx: ctx, e: &e, ocultos: ocultos, out: filtro{w: e.Salida, ocultos: ocultos}, err: filtro{w: e.Errores, ocultos: ocultos, errores: true},
		valores: map[string]string{}, marcas: map[string]bool{}}
	p.porVencer = &vencimientoOido{}
	if como := e.Var(variableAgente); reNombreDeAgente.MatchString(como) {
		p.porVencer.como = como
	}
	p.ctx = context.WithValue(ctx, claveVencimiento{}, p.porVencer)
	p.ctx = conReintentos(p.ctx, reintentos{dormir: e.Dormir, aviso: p.err})
	ingles := hablaIngles(e.Var, e.InglesSiNoLoDice)
	p.ingles = ingles
	if ingles {
		p.ctx = context.WithValue(p.ctx, claveIngles{}, true)
	}
	err := p.correr(e.Args)
	enJSON := p.json() || pidioJSON(e.Args)
	// Al final, para no retrasar lo pedido. Con --json y un fallo, los errores son un JSON y nada más.
	// «doctor» ya mira la versión de jh y no escribe nada en esta máquina.
	if p.orden != "" && p.orden != "actualizar" && p.orden != "doctor" {
		defer func() {
			if err == nil || !enJSON {
				if p.orden != "mcp" { // el puente se los pasa a la herramienta (internal/mcpsrv)
					p.recadosNuevos()
				}
				p.avisarPorVencer()
				p.avisarVersion()
			}
		}()
	}
	if err == nil {
		return salidaBien
	}
	var f *falla
	if !errors.As(err, &f) {
		f = fallo(salidaOtro, err.Error())
	}
	if ingles {
		if antes, _, hayUso := strings.Cut(f.msg, "\nUso: "); hayUso && f.de != nil {
			f.msg = errorEnIngles(antes) + p.usoYAyuda(*f.de)
		} else {
			f.msg = errorEnIngles(f.msg)
		}
	}
	if enJSON {
		if f.json != nil && escribeJSON(e.Errores, ocultos, f.json) == nil {
			return f.salida
		}
		propio, mal := json.Marshal(map[string]any{"error": map[string]any{"code": codigoDeSalida[f.salida], "message": f.msg}})
		if mal == nil && escribeJSON(e.Errores, ocultos, propio) == nil {
			return f.salida
		}
	}
	fmt.Fprintf(p.err, "%s: %s\n", terminalid.Nombre, f.msg)
	return f.salida
}

func (p *peticion) correr(args []string) error {
	// La orden son las primeras palabras; las opciones pueden ir en cualquier sitio.
	var sueltos []string
	o, resto := (*orden)(nil), args
	for _, x := range ordenes() {
		partes := strings.Fields(x.ruta)
		// Gana la ruta más larga que encaja, esté donde esté en la tabla.
		if len(partes) > len(args)-len(resto) && len(args) >= len(partes) && slices.Equal(args[:len(partes)], partes) {
			o, resto = &x, args[len(partes):]
		}
	}
	pide := slices.ContainsFunc(args, func(a string) bool { return a == "--ayuda" || a == "--help" || a == "-h" })
	if o == nil {
		// Solo aquí: una orden gana siempre a un alias.
		if puesto, err := p.expandirAlias(args); err != nil {
			return err
		} else if puesto != nil {
			return p.correr(puesto)
		}
		if len(args) > 0 && args[0] == "ayuda" {
			resto, campos, conCampos := sacarCampos(args[1:])
			if conCampos || slices.Contains(resto, "--json") {
				// Como datos salen siempre todas (o las del grupo pedido): --todo sobra.
				resto = slices.DeleteFunc(resto, func(a string) bool { return a == "--json" || a == "--todo" })
				if conCampos {
					return p.conCampos(campos, func() error { return p.ayudaJSON(resto) })
				}
				return p.ayudaJSON(resto)
			}
		}
		if len(args) == 0 || args[0] == "ayuda" {
			if len(args) == 2 {
				if puesto, err := p.expandirAlias(args[1:]); err != nil {
					return err
				} else if puesto != nil {
					suya, _ := ordenDe(puesto)
					p.di("«%s» es tu alias de: %s %s\n", linea(args[1]), terminalid.Nombre, linea(strings.Join(puesto, " ")))
					p.ayudaDe(suya)
					return nil
				}
			}
			// «ayuda de-algo-que-no-hay» no vuelca las cientos de órdenes: contesta como a una orden que no existe.
			if len(args) > 1 && !strings.HasPrefix(args[1], "-") && !hayOrdenes(strings.Join(args[1:], " ")) {
				return p.noEsOrden(args[1:], false)
			}
			p.ayudaGeneral(args)
			return nil
		}
		return p.noEsOrden(args, pide)
	}
	if pide {
		p.ayudaDe(*o)
		return nil
	}
	// «abrir issue org/proyecto»: «abrir» existe, pero lo que se quería es «issue abrir».
	if len(resto) >= 2 && reProyecto.MatchString(resto[1]) {
		if suya, ok := buscarOrden(ordenes(), resto[0]+" "+o.ruta); ok {
			return malLlamada(suya, "Aquí es «"+terminalid.Nombre+" "+suya.ruta+"».")
		}
	}
	for i := 0; i < len(resto); i++ {
		a := resto[i]
		if a == "--" {
			sueltos = append(sueltos, resto[i+1:]...)
			break
		}
		nombre, esOpcion := strings.CutPrefix(a, "--")
		if a == "-o" && slices.Contains(o.valores, "o") { // la única opción de una letra
			nombre, esOpcion = "o", true
		}
		if !esOpcion {
			sueltos = append(sueltos, a)
			continue
		}
		nombre, valor, pegado := strings.Cut(nombre, "=")
		// El mensaje repite como mucho el nombre de una opción conocida: lo demás puede ser una clave puesta donde no va.
		switch {
		case slices.Contains(o.marcas, nombre) || (nombre == "json" && !o.sinJSON):
			if pegado {
				return malLlamada(*o, "--"+nombre+" no lleva valor.")
			}
			p.marcas[nombre] = true
		case nombre == "servidor" || (nombre == "campos" && !o.sinJSON) || slices.Contains(o.valores, nombre): // --servidor vale en todas
			repetible := slices.Contains(o.repetibles, nombre)
			if _, ya := p.valores[nombre]; ya && !repetible {
				return malLlamada(*o, "--"+nombre+" va una sola vez.")
			}
			if !pegado {
				if i+1 >= len(resto) {
					return malLlamada(*o, "Falta el valor de --"+nombre+".")
				}
				i++
				valor = resto[i]
			}
			p.valores[nombre] = valor
			if repetible {
				if p.repetidas == nil {
					p.repetidas = map[string][]string{}
				}
				p.repetidas[nombre] = append(p.repetidas[nombre], valor)
				p.enOrden = append(p.enOrden, opcionEscrita{nombre, valor})
			}
		default:
			return opcionDesconocida(*o, nombre)
		}
	}
	// --csv y --md ya dicen el formato: con --json saldría texto donde se espera JSON.
	if _, campos := p.valores["campos"]; (campos || p.marcas["json"]) && (p.marcas["csv"] || p.marcas["md"] || p.valores["csv"] != "") {
		return malLlamada(*o, "--json y --campos no van con --csv ni con --md.")
	}
	if o.ruta == "lineas" { // «ruta:12-30» vale como en «archivo ver»
		sueltos = tramoAparte(sueltos)
	}
	sueltos, err := p.conProyecto(*o, sueltos)
	if err != nil {
		return err
	}
	// El de la carpeta de jig se busca más abajo, con el servidor ya elegido.
	carpeta := p.carpetaSinProyecto(*o, sueltos)
	if carpeta == "" && (len(sueltos) < o.n || len(sueltos) > o.n+o.mas) {
		return argumentosMal(*o, resto, sueltos, len(sueltos) < o.n)
	}
	p.args = sueltos
	alm, err := nuevoAlmacen(p.e.Var)
	if err != nil {
		return err
	}
	p.alm = alm
	p.orden = o.ruta
	if !p.marcas["ci"] && !slices.Contains(ordenesDeLoGuardado, o.ruta) {
		if err := p.sesionDelEntorno(); err != nil {
			return err
		}
	}
	if carpeta != "" {
		if p.args, err = p.conProyectoDeCarpeta(*o, carpeta, sueltos); err != nil {
			return err
		}
	}
	if pedido, hay := p.valores["campos"]; hay {
		err = p.conCampos(pedido, func() error { return o.hacer(p) })
	} else {
		err = o.hacer(p)
	}
	p.decirProyecto(err)
	return p.siEraUnaPropuesta(err)
}

func usoDe(o orden) string {
	s := strings.Join(slices.DeleteFunc([]string{terminalid.Nombre, o.ruta, o.args, o.opts}, func(x string) bool { return x == "" }), " ")
	if !o.sinJSON {
		s += " [--json]"
	}
	return s
}

func (p *peticion) ayudaDe(o orden) {
	p.di("%s\n\n%s", p.usoEn(o), p.ayudaDeOrden(o))
	if strings.Contains(o.ayuda, "hacer triaje") || strings.Contains(o.ayuda, "haces triaje") {
		p.di("«Hacer triaje» es tener el permiso project.land («Entrar cambios al tronco» en «que-puedo»).")
	}
	if deduceDeCarpeta(o) {
		if o.mas > 0 {
			p.di("En una carpeta de jig se puede no escribir el proyecto si tampoco pones argumentos opcionales.")
		} else {
			p.di("En una carpeta de jig se puede no escribir el proyecto.")
		}
	}
}

// ayudaGeneral es la ayuda corta (un grupo por línea); con --todo, cada orden con sus opciones; con un grupo o una
// palabra, lo suyo.
func (p *peticion) ayudaGeneral(args []string) {
	todo := slices.Contains(args, "--todo")
	args = slices.DeleteFunc(slices.Clone(args), func(a string) bool { return a == "--todo" })
	if len(args) > 1 && args[0] == "ayuda" {
		pedido := strings.Join(args[1:], " ")
		hay := false
		for _, o := range ordenes() {
			if o.ruta == pedido || strings.HasPrefix(o.ruta, pedido+" ") {
				p.ayudaDe(o)
				p.di("")
				hay = true
			}
		}
		if hay {
			return
		}
		// Sin una orden que se llame así, las que la mencionan: la lista entera son cientos de líneas.
		palabra := strings.ToLower(pedido)
		for _, o := range ordenes() {
			if !strings.Contains(strings.ToLower(o.ruta+" "+o.ayuda+" "+p.ayudaDeOrden(o)), palabra) {
				continue
			}
			if !hay {
				p.di("No hay una orden «%s». Las que la mencionan:\n", linea(pedido))
				hay = true
			}
			p.di("  %s", p.usoEn(o))
		}
		if hay {
			p.di("\nDetalle de una: %s ayuda <orden>.", terminalid.Nombre)
			return
		}
	}
	p.di("%s: jighub desde la terminal (issues, propuestas, revisión, avisos y versiones).\n", terminalid.Nombre)
	p.di("Si eres un agente, empieza por: %s guia. La lista como datos: %s ayuda --json.", terminalid.Nombre, terminalid.Nombre)
	p.di("Para llevar un proyecto entero solo con %s: %s documentacion ver llevar-un-proyecto-con-jh.", terminalid.Nombre, terminalid.Nombre)
	p.di("Para leer código, proponer, reemplazar y ver pruebas y dependencias: %s documentacion ver codigo-para-agentes.", terminalid.Nombre)
	p.di("Cómo se hace algo en jighub: %s documentacion buscar <texto>.", terminalid.Nombre)
	p.di("¿No te funciona? %s doctor [org/proyecto | carpeta] dice qué falla y con qué orden se arregla.", terminalid.Nombre)
	p.di("Donde hay --json, --campos a,b,c.d (lo implica) deja solo esos campos, de cada elemento si es una lista.\n")
	if todo {
		for _, o := range ordenes() {
			p.di("  %s", p.usoEn(o))
		}
		p.di("\nDetalle de una orden: %s ayuda <orden>.", terminalid.Nombre)
	} else {
		p.di("%s", p.resumenDeGrupos(ordenes()))
		p.di("\nDetalle de un grupo o de una orden: %s ayuda <grupo u orden>. Las que mencionan algo: %s ayuda <palabra>.", terminalid.Nombre, terminalid.Nombre)
		p.di("Todas, cada una con sus opciones (son cientos de líneas): %s ayuda --todo.", terminalid.Nombre)
	}
	p.di("Con %s=organización/proyecto se puede no escribir el proyecto en las órdenes que empiezan por él.", variableProyecto)
	p.di("En una carpeta de jig, las que leen, abren, comentan, editan o etiquetan lo sacan de ella (su ayuda lo dice).")
	p.di("Hay una sesión por servidor. Todas las órdenes admiten --servidor <dirección> para elegir cuál.")
	p.di("Las sesiones se guardan en tu carpeta de configuración; %s cambia la carpeta.", variableConfig)
	p.di("Sin nadie delante (CI, despliegue): con %s (o %s) y %s no hace falta «entrar» ni se escribe nada.", variableToken, variableTokenArchivo, variableServidor)
	p.di("Salida: 0 bien, 2 orden mal escrita, 3 sin sesión, 4 sin permiso, 5 no existe, 6 choca con lo que hay,\n7 rechazado, 8 servidor o red, 9 se acabó el tiempo de «esperar», 1 otro fallo.")
	p.di("Con --json, al fallar sale por los errores {\"error\":{\"code\",\"message\"}}; si algo de varios no salió, se sale con 1.")
}

// ---- argumentos ----

var (
	reProyecto = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*/[A-Za-z0-9][A-Za-z0-9._-]*$`)
	reID       = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*$`)
)

// proyecto es la ruta de la API del proyecto que nombra el argumento i.
func (p *peticion) proyecto(i int) (string, error) {
	if !reProyecto.MatchString(p.args[i]) {
		return "", uso("El proyecto se escribe organización/proyecto (" + terminalid.Nombre + " proyectos los enseña).")
	}
	org, nombre, _ := strings.Cut(p.args[i], "/")
	return "/api/v1/projects/" + url.PathEscape(org) + "/" + url.PathEscape(nombre), nil
}

func numero(s, que string) (uint64, error) {
	n, err := strconv.ParseUint(s, 10, 32)
	if err != nil || n == 0 {
		return 0, uso(que + " es un número mayor que cero.")
	}
	return n, nil
}

// numeroArg es el número del argumento i; admite «#12».
func (p *peticion) numeroArg(i int) (string, error) {
	n, err := numero(strings.TrimPrefix(p.args[i], "#"), "El número")
	return strconv.FormatUint(n, 10), err
}

// cambioArg es el @N del argumento i.
func (p *peticion) cambioArg(i int) (string, error) {
	// «propuesta:2» es como se nombra una propuesta en otras partes: aquí se dice con qué orden va.
	if n, es := strings.CutPrefix(p.args[i], "propuesta:"); es {
		num, err := numero(n, "La propuesta")
		if err != nil {
			return "", err
		}
		return "", uso(fmt.Sprintf("Eso es una propuesta, no un cambio: usa las órdenes de «%s propuesta», por ejemplo «%s propuesta comentarios %s %d».", terminalid.Nombre, terminalid.Nombre, linea(p.args[0]), num))
	}
	n, err := numero(strings.TrimPrefix(p.args[i], "@"), "El cambio")
	return strconv.FormatUint(n, 10), err
}

func (p *peticion) idArg(i int) (string, error) {
	if !reID.MatchString(p.args[i]) {
		return "", uso("Ese identificador no tiene la forma de uno de jighub.")
	}
	return p.args[i], nil
}

// pagina pone --limite y --cursor en la consulta.
func (p *peticion) pagina() (url.Values, error) {
	q := url.Values{}
	if v, ok := p.valores["limite"]; ok {
		n, err := numero(v, "--limite")
		if err != nil || n > 100 {
			return nil, uso("--limite va de 1 a 100.")
		}
		q.Set("limit", v)
	}
	if v := p.valores["cursor"]; v != "" {
		q.Set("cursor", v)
	}
	return q, nil
}

const (
	maxTexto  = 1 << 20
	maxParche = 8 << 20
)

// leerArchivo lee --<nombre> («-» es la entrada estándar), con tope.
func (p *peticion) leerArchivo(ruta string, tope int) (string, error) {
	r := p.e.Entrada
	if ruta != "-" {
		f, err := abrir(ruta)
		if err != nil {
			return "", err
		}
		defer f.Close()
		r = f
	} else if p.e.EntradaEsTerminal {
		return "", uso("«-» lee de una tubería: pasa el texto con < o |.")
	}
	raw, err := io.ReadAll(io.LimitReader(r, int64(tope)+1))
	if err != nil {
		return "", fallo(salidaOtro, "No se pudo leer lo que pasaste.")
	}
	if len(raw) > tope {
		return "", uso(fmt.Sprintf("Lo que pasaste pesa más de %d MiB.", tope>>20))
	}
	return string(raw), nil
}

// texto es --<nombre> o el contenido de --<nombre>-de. Con obligatorio, que no falte.
func (p *peticion) texto(nombre string, obligatorio bool) (string, error) {
	v, directo := p.valores[nombre]
	ruta, deArchivo := p.valores[nombre+"-de"]
	switch {
	case directo && deArchivo:
		return "", uso("Usa --" + nombre + " o --" + nombre + "-de, no los dos.")
	case deArchivo:
		var err error
		if v, err = p.leerArchivo(ruta, maxTexto); err != nil {
			return "", err
		}
	}
	if obligatorio && strings.TrimSpace(v) == "" {
		return "", uso("Falta --" + nombre + " (o --" + nombre + "-de <archivo>, con - para la entrada).")
	}
	return v, nil
}

func dormir(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return fallo(salidaOtro, "Cancelado.")
	case <-t.C:
		return nil
	}
}
