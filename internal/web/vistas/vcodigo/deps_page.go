package vcodigo

import (
	"jighub/internal/deps"
	"jighub/internal/web/vistas/vbase"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	DepsMemory  = 48 << 20 // los paquetes de un proyecto en el tope, más la página o el SBOM
	DepsPerPage = 100
	// Cuántos avisos y cuántas referencias se pintan; el resto sale por la API.
	depsShownAlerts = 200
	depsShownRefs   = 30
)

// DepsVM es el dato de la pantalla de dependencias.
type DepsVM struct {
	vbase.Page
	State     deps.Status
	CanAlerts bool // puede entrar cambios: ve los avisos
	CanTriage bool // mantiene: los descarta y reabre
	OSVOff    bool // las descargas de la base están apagadas en esta instalación

	Open      []deps.Alert
	Dismissed []deps.Alert
	Resolved  int

	Query     string // filtro por nombre
	Ecosystem string // filtro
	License   string // filtro: la licencia exacta, o «-» para los que no la dicen
	File      string // filtro por archivo de bloqueo o manifiesto
	Focus     string // «nombre@versión» del que se quiere saber quién depende
	Rows      []deps.Listed
	Found     int // paquetes que cumplen el filtro
	// Lo que hay para elegir en los filtros, y si quedó algún manifiesto sin leer.
	Ecosystems []string
	Files      []string
	Licenses   []string // las que escriben los archivos; vacía: ninguno dice licencias
	Partial    bool
	Number     int // página, desde 1
	Pages      int
	Detail     []DepsFocus
}

// DepsFocus es un paquete concreto en un archivo: por qué está y qué arrastra.
type DepsFocus struct {
	Package deps.Package
	Chain   []string // desde una dependencia directa hasta él
}

// Link arma la dirección de la página con los filtros puestos y los que se cambian.
func (vm DepsVM) Link(changes ...string) string {
	v := url.Values{}
	for k, val := range map[string]string{"q": vm.Query, "ecosistema": vm.Ecosystem, "licencia": vm.License, "archivo": vm.File, "paquete": vm.Focus} {
		if val != "" {
			v.Set(k, val)
		}
	}
	for i := 0; i+1 < len(changes); i += 2 {
		if changes[i+1] == "" {
			v.Del(changes[i])
		} else {
			v.Set(changes[i], changes[i+1])
		}
	}
	out := vm.Proj.Base() + "/dependencias"
	if len(v) > 0 {
		out += "?" + v.Encode()
	}
	return out
}

// FocusLink pide quién depende de un paquete y baja hasta la respuesta, que queda debajo de los avisos.
func (vm DepsVM) FocusLink(ref string) string {
	return vm.Link("paquete", ref, "pag", "") + "#deps-detalle"
}

// BaseDate es la descarga más vieja de la base entre los ecosistemas que tiene.
func (vm DepsVM) BaseDate() time.Time {
	var out time.Time
	for _, at := range vm.State.Database {
		if out.IsZero() || at.Before(out) {
			out = at
		}
	}
	return out
}

func depsSeverity(s string) (kind, label string) {
	label = deps.SeverityName(s)
	switch s {
	case "critical", "high":
		return "peligro", label
	case "medium":
		return "aviso", label
	case "low":
		return "info", label
	}
	return "neutro", label
}

// depsChain escribe una cadena de «nombre@versión» con flechas.
func depsChain(chain []string) string { return strings.Join(chain, " → ") }

func depsTx(tx uint64) string { return strconv.FormatUint(tx, 10) }

func depsHead[T any](list []T, n int) []T { return list[:min(n, len(list))] }

// depsTags dice solo lo que el formato aclara: nada de «indirecta» ni «de producción» por omisión.
func depsTags(direct, dev *bool) string {
	var tags []string
	switch {
	case deps.Yes(direct):
		tags = append(tags, "directa")
	case deps.No(direct):
		tags = append(tags, "indirecta")
	}
	if deps.Yes(dev) {
		tags = append(tags, "desarrollo")
	}
	return strings.Join(tags, ", ")
}

// depsNote es lo que hay que saber de un archivo: por qué no se leyó o qué no dice.
func depsNote(f deps.LockFile) string {
	if f.Error != "" {
		if f.Packages > 0 {
			return f.Error + " Se muestra la última lectura buena."
		}
		return f.Error
	}
	var notes []string
	if f.Truncated {
		notes = append(notes, "Recortado por los topes: faltan paquetes o relaciones.")
	}
	if !f.KnowsDirect {
		notes = append(notes, "No dice cuáles son directas.")
	}
	if !f.KnowsDev {
		notes = append(notes, "No marca las de desarrollo.")
	}
	return strings.Join(notes, " ")
}
