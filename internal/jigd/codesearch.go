package jigd

import (
	"context"
	"errors"
	"time"
)

// `code_search` es la búsqueda indexada de `jighubd`. Un motor que no la conoce no es un error para quien busca: se contesta
// CodeSearchUnsupported y no se le vuelve a preguntar durante codeSearchForget.
func init() { readOnlyOps["code_search"] = true }

const codeSearchForget = 5 * time.Minute

// Estados de CodeSearchResult.
const (
	CodeSearchReady       = "ready"
	CodeSearchUnsupported = "unsupported" // los demás: «building» y «off»
)

// CodeSearchArgs es una búsqueda en el @N At del tronco que fije WithTrunk.
type CodeSearchArgs struct {
	At                                   uint64
	Query                                string
	Regex, Case                          bool
	MaxFiles, MaxLines, PerFile, Context int
	Deadline                             time.Duration
	Paths                                []string // vacía: todas
	All, None                            []string // textos que el archivo lleva y no lleva
	After                                string   // se sigue por la ruta siguiente a esta
	Totals                               bool     // un archivo con más líneas de las que van dice cuántas tiene
}

// CodeSearchResult es la respuesta de `code_search`, con los archivos en orden de los bytes de su ruta.
type CodeSearchResult struct {
	State   string           `json:"state"`
	Indexed bool             `json:"indexed"` // falso: se leyeron los archivos, sin índice
	At      uint64           `json:"at"`
	Files   []CodeSearchFile `json:"files"`
	Cut     string           `json:"cut"`  // por qué no está entera ("files", "lines", "bytes", "read" o "time"); vacío si lo está
	Next    string           `json:"next"` // la última ruta mirada del todo, para seguir
}

// CodeSearchFile es un archivo hallado. More dice que tiene más líneas que las que van, y Total, pedido con Totals, cuántas.
type CodeSearchFile struct {
	Path  string           `json:"path"`
	Lines []CodeSearchLine `json:"lines"`
	More  bool             `json:"more"`
	Total *CodeSearchTotal `json:"total"`
}

// CodeSearchTotal son todas las líneas coincidentes de un archivo y las coincidencias que hay en ellas.
type CodeSearchTotal struct {
	Lines   int `json:"lines"`
	Matches int `json:"matches"`
}

// CodeSearchLine es una línea, que coincide o es de contexto. Spans son tramos en bytes de Text.
type CodeSearchLine struct {
	N       int      `json:"n"`
	Text    string   `json:"text"`
	Spans   [][2]int `json:"spans"`
	Matches int      `json:"matches"` // coincidencias no vacías de la línea entera; 0 en las de contexto
}

// CodeSearch pregunta al motor por un proyecto que quien llama ya comprobó que se puede leer.
func (c *Client) CodeSearch(ctx context.Context, project string, a CodeSearchArgs) (CodeSearchResult, error) {
	absent := CodeSearchResult{State: CodeSearchUnsupported}
	if time.Now().UnixNano() < c.noCodeSearch.Load() {
		return absent, nil
	}
	var out CodeSearchResult
	args := map[string]any{
		"project": project, "at": a.At, "query": a.Query, "regex": a.Regex, "case": a.Case,
		"max_files": a.MaxFiles, "max_lines": a.MaxLines, "per_file": a.PerFile, "context": a.Context,
		"deadline_ms": a.Deadline.Milliseconds(), "totals": a.Totals,
	}
	// El motor no admite un null en una lista.
	for name, list := range map[string][]string{"paths": a.Paths, "all": a.All, "none": a.None} {
		if len(list) > 0 {
			args[name] = list
		}
	}
	if a.After != "" {
		args["after"] = a.After
	}
	err := c.Call(ctx, "code_search", args, &out)
	if lacksCodeSearch(err) {
		c.noCodeSearch.Store(time.Now().Add(codeSearchForget).UnixNano())
		return absent, nil
	}
	return out, err
}

// lacksCodeSearch dice si err es de un motor que no atiende `code_search`. Un 404 de quien no habla como jig es un proxy que no
// publica la ruta.
func lacksCodeSearch(err error) bool {
	var e *Error
	return errors.As(err, &e) && (e.Code == CodeOutdated || e.NotJig && e.Code == "NotFound")
}

// ServesCodeSearch dice si el motor atiende `code_search` por donde le habla jighub. Con error no se sabe.
func (c *Client) ServesCodeSearch(ctx context.Context) (bool, error) {
	// Sin nada que buscar: quien la conoce rechaza la petición, exista o no el proyecto. Va sin medir (call y no Call) porque ese
	// rechazo es la respuesta buena, no un fallo del motor.
	err := c.call(ctx, "code_search", map[string]any{"project": "jighub-comprobacion"}, nil)
	var e *Error
	switch {
	case lacksCodeSearch(err):
		return false, nil
	case err == nil || errors.As(err, &e) && !e.NotJig && (e.Code == "NotFound" || e.Code == "InvalidArgument"):
		return true, nil
	}
	return false, err
}
