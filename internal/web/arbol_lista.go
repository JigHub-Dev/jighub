package web

// Lo ya listado del árbol de un @N se recuerda: la descarga y el conteo de lenguajes recorren las mismas carpetas y un @N no
// cambia. Se guarda lo que dio `tree` (con el modo, que dice si un archivo se ejecuta, y la huella) en la memoria de la web, una
// lista por proyecto, tronco y @N con tope en bytes; la carpeta que no cupo se vuelve a pedir. Aquí no se miran permisos: quien
// recorre ya comprobó que quien pide puede leer el proyecto.

import (
	"context"
	"maps"
	"reflect"
	"strconv"
	"sync"

	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/tapado"
)

// listaArbol no se modifica una vez guardada.
type listaArbol struct {
	Dirs map[string][]jigd.TreeEntry // por ruta de carpeta; "" es la raíz
	Peso int                         // los bytes de Dirs, como los cuenta la memoria (weigh)
}

// arbolesEstado es lo que comparten los recorridos. El valor cero sirve.
type arbolesEstado struct {
	mu   sync.Mutex // una unión a la vez, para que un recorrido no borre lo que apuntó otro
	tope int        // bytes por lista; 0, un octavo de la memoria de la web (las pruebas lo bajan)
}

// arbolLeido es la lista de un @N durante un recorrido: lo guardado al empezar y lo que el recorrido va pidiendo.
type arbolLeido struct {
	s     *Server
	key   string // "" no se guarda
	tope  int
	antes listaArbol

	mu     sync.Mutex
	nuevas listaArbol
}

func (s *Server) arbolLeido(ctx context.Context, p store.Project, tx uint64) *arbolLeido {
	a := &arbolLeido{s: s, tope: s.arboles.tope}
	if a.tope <= 0 {
		a.tope = maxCacheBytes / 8
	}
	if tx == 0 { // para `tree` es la punta, que cambia
		return a
	}
	// Sin distinguir quién mira: `tree` no trae texto que se tape, y así el conteo en segundo plano y la descarga comparten lista.
	a.key = "arbol:" + s.ambito(tapado.ComoSistema(ctx), p) + ":" + strconv.FormatUint(tx, 10)
	a.antes, _ = peek[listaArbol](s.cache, a.key)
	return a
}

// carpeta da las entradas de dir si ya se listó. Quien las recibe no las modifica. Un recorrido sin lista (nil, como exportar el
// proyecto) pide todo a jig.
func (a *arbolLeido) carpeta(dir string) ([]jigd.TreeEntry, bool) {
	if a == nil {
		return nil, false
	}
	if es, ok := a.antes.Dirs[dir]; ok {
		return es, true
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	es, ok := a.nuevas.Dirs[dir]
	return es, ok
}

// suma añade dir si no estaba y la lista, con la carpeta, no pasa de tope.
func (l *listaArbol) suma(dir string, es []jigd.TreeEntry, ya, tope int) bool {
	if _, ok := l.Dirs[dir]; ok {
		return false
	}
	peso := weigh(reflect.ValueOf(map[string][]jigd.TreeEntry{dir: es}), 0)
	if ya+l.Peso+peso > tope {
		return false
	}
	if l.Dirs == nil {
		l.Dirs = map[string][]jigd.TreeEntry{}
	}
	l.Dirs[dir] = es
	l.Peso += peso
	return true
}

// apunta anota lo que se acaba de pedir a jig.
func (a *arbolLeido) apunta(dir string, es []jigd.TreeEntry) {
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.nuevas.suma(dir, es, a.antes.Peso, a.tope)
}

// guarda junta lo apuntado con lo que haya guardado ahora, hasta el tope.
func (a *arbolLeido) guarda() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.key == "" || len(a.nuevas.Dirs) == 0 {
		return
	}
	a.s.arboles.mu.Lock()
	defer a.s.arboles.mu.Unlock()
	ahora, _ := peek[listaArbol](a.s.cache, a.key)
	union := listaArbol{Dirs: maps.Clone(ahora.Dirs), Peso: ahora.Peso}
	sumadas := false
	for dir, es := range a.nuevas.Dirs {
		if union.suma(dir, es, 0, a.tope) {
			sumadas = true
		}
	}
	if sumadas {
		a.s.cache.put(a.key, union, forever)
	}
}
