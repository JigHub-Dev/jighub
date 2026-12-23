package terminal

// Alias propios: una palabra por una orden con sus argumentos. Viven en la configuración de la persona, nunca se leen de un
// archivo del proyecto, y solo se miran cuando lo escrito no es una orden: una orden gana siempre.

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"jighub/internal/terminalid"
)

const archivoAlias = "alias.json"

var reAlias = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,39}$`)

func ordenesAlias() []orden {
	return []orden{
		{ruta: "alias lista", n: 0, hacer: (*peticion).aliasLista, ayuda: "Tus alias y la orden de cada uno."},
		{ruta: "alias poner", args: "<nombre> <orden...>", n: 2, mas: 62, sinJSON: true, hacer: (*peticion).aliasPoner,
			ayuda: "Da nombre a una orden con sus argumentos; lo que escribas detrás del nombre se añade. Las opciones van detrás de «--» o con\ntoda la orden entre comillas. No puede llamarse como una orden. Se guarda en tu configuración, no en el proyecto.\nEjemplos:\n  " +
				terminalid.Nombre + " alias poner mios \"issues --buscar asignado:yo\"\n  " +
				terminalid.Nombre + " alias poner ver -- issue ver"},
		{ruta: "alias quitar", args: "<nombre>", n: 1, sinJSON: true, hacer: (*peticion).aliasQuitar, ayuda: "Quita un alias."},
	}
}

// aliasGuardados son los de la persona; sin archivo, ninguno.
func (a almacen) aliasGuardados() (map[string][]string, error) {
	ruta := filepath.Join(a.dir, archivoAlias)
	raw, err := os.ReadFile(ruta)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string][]string{}, nil
	}
	// Quien pueda escribir aquí decide qué corre cada alias.
	if errDir := a.raizPrivada(); errDir != nil {
		return nil, errDir
	}
	m := map[string][]string{}
	if err != nil || json.Unmarshal(raw, &m) != nil {
		return nil, fallo(salidaOtro, "No se pudo leer "+ruta+": bórralo y vuelve a poner tus alias.")
	}
	return m, nil
}

func (a almacen) guardarAlias(m map[string][]string) error {
	if err := a.preparar(); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(m, "", "  ")
	if err == nil {
		err = reemplazar(filepath.Join(a.dir, archivoAlias), bytes.NewReader(raw), 0o600)
	}
	if err != nil {
		return fallo(salidaOtro, "No se pudo escribir en "+a.dir+".")
	}
	return nil
}

// tapaOrden dice si un alias con ese nombre taparía una orden o un grupo de órdenes.
func tapaOrden(nombre string) bool {
	return nombre == "ayuda" || nombre == "help" || slices.ContainsFunc(ordenes(), func(o orden) bool {
		return strings.Fields(o.ruta)[0] == nombre
	})
}

// ordenDe es la orden con la que empiezan esas palabras: la de ruta más larga, como al repartir.
func ordenDe(palabras []string) (orden, bool) {
	var hay orden
	largo := 0
	for _, o := range ordenes() {
		if partes := strings.Fields(o.ruta); len(partes) > largo && len(palabras) >= len(partes) && slices.Equal(palabras[:len(partes)], partes) {
			hay, largo = o, len(partes)
		}
	}
	return hay, largo > 0
}

// expandirAlias es lo escrito con el alias cambiado por su orden; nil si la primera palabra no es un alias.
func (p *peticion) expandirAlias(args []string) ([]string, error) {
	if len(args) == 0 || !reAlias.MatchString(args[0]) || tapaOrden(args[0]) {
		return nil, nil
	}
	alm, err := nuevoAlmacen(p.e.Var)
	if err != nil {
		return nil, nil // sin carpeta de configuración no hay alias
	}
	m, err := alm.aliasGuardados()
	if err != nil {
		return nil, err
	}
	// Solo si lo guardado empieza por una orden: así un alias nunca lleva a otro.
	if _, ok := ordenDe(m[args[0]]); !ok {
		return nil, nil
	}
	return append(slices.Clone(m[args[0]]), args[1:]...), nil
}

func (p *peticion) aliasPoner() error {
	nombre, palabras := p.args[0], p.args[1:]
	if len(palabras) == 1 {
		palabras = strings.Fields(palabras[0])
	}
	if !reAlias.MatchString(nombre) {
		return uso("El nombre de un alias son minúsculas, números, guion y guion bajo, hasta 40.")
	}
	if tapaOrden(nombre) {
		return uso("Ya hay una orden que empieza por «" + nombre + "»: un alias no puede taparla.")
	}
	if _, ok := ordenDe(palabras); !ok {
		return uso("Lo que va detrás del nombre tiene que empezar por una orden de " + terminalid.Nombre + " (sin el «" + terminalid.Nombre + "»).")
	}
	m, err := p.alm.aliasGuardados()
	if err != nil {
		return err
	}
	m[nombre] = slices.Clone(palabras)
	if err := p.alm.guardarAlias(m); err != nil {
		return err
	}
	p.di("%s %s = %s %s", terminalid.Nombre, nombre, terminalid.Nombre, linea(strings.Join(palabras, " ")))
	return nil
}

func (p *peticion) aliasQuitar() error {
	m, err := p.alm.aliasGuardados()
	if err != nil {
		return err
	}
	if _, ok := m[p.args[0]]; !ok {
		return fallo(salidaNoExiste, "No tienes un alias con ese nombre.")
	}
	delete(m, p.args[0])
	if err := p.alm.guardarAlias(m); err != nil {
		return err
	}
	p.di("Alias quitado.")
	return nil
}

func (p *peticion) aliasLista() error {
	m, err := p.alm.aliasGuardados()
	if err != nil {
		return err
	}
	if p.json() {
		raw, err := json.Marshal(map[string]any{"aliases": m})
		if err != nil {
			return err
		}
		return escribeJSON(p.e.Salida, p.ocultos, raw)
	}
	if len(m) == 0 {
		p.di("No tienes alias. Pon uno con «%s alias poner <nombre> <orden...>».", terminalid.Nombre)
	}
	for _, nombre := range slices.Sorted(maps.Keys(m)) {
		p.di("%s = %s", linea(nombre), linea(strings.Join(m[nombre], " ")))
	}
	return nil
}
