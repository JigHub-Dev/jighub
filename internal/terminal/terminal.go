// Package terminal es el programa de terminal de jighub: issues, propuestas, revisión, avisos y versiones sobre /api/v1.
// Solo usa la biblioteca estándar. Diseño: docs/diseno/TERMINAL.md.
package terminal

import (
	"context"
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
)

type falla struct {
	salida int
	msg    string
	json   []byte // la respuesta de error del servidor, para --json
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
}

// orden es una orden del programa: de ella salen el reparto, la comprobación de los argumentos y la ayuda.
type orden struct {
	ruta    string // «propuesta ver»
	args    string // los posicionales, como se enseñan: «<org/proyecto> <número>»
	opts    string // las opciones con valor y las marcas, como se enseñan
	n       int    // cuántos posicionales
	valores []string
	marcas  []string
	ayuda   string
	sinJSON bool
	hacer   func(*peticion) error
}

// peticion es una orden ya leída.
type peticion struct {
	ctx      context.Context
	e        *Entorno
	out, err io.Writer // filtrados
	ocultos  *secretos
	args     []string
	valores  map[string]string
	marcas   map[string]bool
	alm      almacen
}

func (p *peticion) json() bool { return p.marcas["json"] }

func (p *peticion) di(formato string, a ...any) { fmt.Fprintf(p.out, formato+"\n", a...) }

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
	err := p.correr(e.Args)
	if err == nil {
		return salidaBien
	}
	var f *falla
	if !errors.As(err, &f) {
		f = fallo(salidaOtro, err.Error())
	}
	if p.json() && f.json != nil && escribeJSON(e.Errores, ocultos, f.json) == nil {
		return f.salida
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
		if len(args) >= len(partes) && slices.Equal(args[:len(partes)], partes) {
			o, resto = &x, args[len(partes):]
			break
		}
	}
	pide := slices.ContainsFunc(args, func(a string) bool { return a == "--ayuda" || a == "--help" || a == "-h" })
	if o == nil {
		if len(args) == 0 || pide || args[0] == "ayuda" {
			p.ayudaGeneral(args)
			return nil
		}
		return uso("No conozco esa orden. Mira: " + terminalid.Nombre + " ayuda")
	}
	if pide {
		p.ayudaDe(*o)
		return nil
	}
	for i := 0; i < len(resto); i++ {
		a := resto[i]
		if a == "--" {
			sueltos = append(sueltos, resto[i+1:]...)
			break
		}
		nombre, esOpcion := strings.CutPrefix(a, "--")
		if !esOpcion {
			sueltos = append(sueltos, a)
			continue
		}
		nombre, valor, pegado := strings.Cut(nombre, "=")
		// El mensaje repite como mucho el nombre de una opción conocida: lo demás puede ser una clave puesta donde no va.
		switch {
		case slices.Contains(o.marcas, nombre) || (nombre == "json" && !o.sinJSON):
			if pegado {
				return uso("--" + nombre + " no lleva valor.")
			}
			p.marcas[nombre] = true
		case slices.Contains(o.valores, nombre):
			if _, ya := p.valores[nombre]; ya {
				return uso("--" + nombre + " va una sola vez.")
			}
			if !pegado {
				if i+1 >= len(resto) {
					return uso("Falta el valor de --" + nombre + ".")
				}
				i++
				valor = resto[i]
			}
			p.valores[nombre] = valor
		default:
			return uso("Hay una opción que «" + o.ruta + "» no tiene. Uso: " + usoDe(*o))
		}
	}
	if len(sueltos) != o.n {
		return uso("Sobran o faltan argumentos. Uso: " + usoDe(*o))
	}
	p.args = sueltos
	alm, err := nuevoAlmacen(p.e.Var)
	if err != nil {
		return err
	}
	p.alm = alm
	return o.hacer(p)
}

func usoDe(o orden) string {
	s := strings.Join(slices.DeleteFunc([]string{terminalid.Nombre, o.ruta, o.args, o.opts}, func(x string) bool { return x == "" }), " ")
	if !o.sinJSON {
		s += " [--json]"
	}
	return s
}

func (p *peticion) ayudaDe(o orden) { p.di("%s\n\n%s", usoDe(o), o.ayuda) }

func (p *peticion) ayudaGeneral(args []string) {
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
	}
	p.di("%s: jighub desde la terminal (issues, propuestas, revisión, avisos y versiones).\n", terminalid.Nombre)
	for _, o := range ordenes() {
		p.di("  %s", usoDe(o))
	}
	p.di("\nDetalle de una orden: %s ayuda <orden>.", terminalid.Nombre)
	p.di("La sesión se guarda en tu carpeta de configuración; %s cambia la carpeta.", variableConfig)
	p.di("Salida: 0 bien, 2 orden mal escrita, 3 sin sesión, 4 sin permiso, 5 no existe, 6 choca con lo que hay,\n7 rechazado, 8 servidor o red, 1 otro fallo.")
}

// ---- argumentos ----

var (
	reProyecto = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*/[A-Za-z0-9][A-Za-z0-9._-]*$`)
	reID       = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*$`)
)

// proyecto es la ruta de la API del proyecto que nombra el argumento i.
func (p *peticion) proyecto(i int) (string, error) {
	if !reProyecto.MatchString(p.args[i]) {
		return "", uso("El proyecto se escribe organización/proyecto.")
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
