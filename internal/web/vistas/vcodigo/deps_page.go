package vcodigo

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"time"

	"jighub/internal/deps"
	"jighub/internal/idioma"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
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

func depsSeverity(s string) (kind string, label idioma.Texto) {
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
func depsTags(ctx context.Context, direct, dev *bool) string {
	var tags []string
	switch {
	case deps.Yes(direct):
		tags = append(tags, textos.CodigoAnalisisDirecta.T(ctx))
	case deps.No(direct):
		tags = append(tags, textos.CodigoAnalisisIndirecta.T(ctx))
	}
	if deps.Yes(dev) {
		tags = append(tags, textos.CodigoAnalisisDesarrollo.T(ctx))
	}
	return strings.Join(tags, ", ")
}

// depsFileError es el porqué guardado de un archivo, en el idioma de ctx: se guarda en español (internal/deps). El detalle
// que da el analizador queda como está.
func depsFileError(ctx context.Context, stored string) string {
	for _, t := range []idioma.Texto{textos.CodigoAnalisisArchivoGrande, textos.CodigoAnalisisArchivoEnlace} {
		if stored == t.En(idioma.ES) {
			return t.T(ctx)
		}
	}
	if rest, ok := strings.CutPrefix(stored, textos.CodigoAnalisisNoSeLeyo.En(idioma.ES)); ok {
		return textos.CodigoAnalisisNoSeLeyo.T(ctx) + rest
	}
	return stored
}

// depsNote es lo que hay que saber de un archivo: por qué no se leyó o qué no dice.
func depsNote(ctx context.Context, f deps.LockFile) string {
	if f.Error != "" {
		if f.Packages > 0 {
			return depsFileError(ctx, f.Error) + " " + textos.CodigoAnalisisUltimaBuena.T(ctx)
		}
		return depsFileError(ctx, f.Error)
	}
	var notes []string
	if f.Truncated {
		notes = append(notes, textos.CodigoAnalisisRecortado.T(ctx))
	}
	if !f.KnowsDirect {
		notes = append(notes, textos.CodigoAnalisisNoDiceDirectas.T(ctx))
	}
	if !f.KnowsDev {
		notes = append(notes, textos.CodigoAnalisisNoMarcaDev.T(ctx))
	}
	return strings.Join(notes, " ")
}
