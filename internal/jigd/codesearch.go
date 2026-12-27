package jigd

import (
	"context"
	"encoding/json"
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
	Regex, Case, Word                    bool
	MaxFiles, MaxLines, PerFile, Context int
	Deadline                             time.Duration
}

// CodeSearchResult es la respuesta de `code_search`, con los archivos en orden de ruta.
type CodeSearchResult struct {
	State string           `json:"state"`
	At    uint64           `json:"at"`
	Files []CodeSearchFile `json:"files"`
	Cut   json.RawMessage  `json:"cut"`  // por qué no está entera; nulo si lo está
	Next  json.RawMessage  `json:"next"` // desde dónde seguir; nulo si no queda nada
}

// CodeSearchFile es un archivo hallado. More dice que tiene más líneas que las que van.
type CodeSearchFile struct {
	Path  string           `json:"path"`
	Lines []CodeSearchLine `json:"lines"`
	More  bool             `json:"more"`
}

// CodeSearchLine es una línea: con tramos (en bytes de Text) coincide; sin ellos es de contexto.
type CodeSearchLine struct {
	N     int      `json:"n"`
	Text  string   `json:"text"`
	Spans [][2]int `json:"spans"`
}

// Whole dice si la respuesta trae todo lo que hay.
func (r CodeSearchResult) Whole() bool {
	none := func(v json.RawMessage) bool {
		switch string(v) {
		case "", "null", "false", `""`:
			return true
		}
		return false
	}
	return none(r.Cut) && none(r.Next)
}

// CodeSearch pregunta al motor por un proyecto que quien llama ya comprobó que se puede leer.
func (c *Client) CodeSearch(ctx context.Context, project string, a CodeSearchArgs) (CodeSearchResult, error) {
	absent := CodeSearchResult{State: CodeSearchUnsupported}
	if time.Now().UnixNano() < c.noCodeSearch.Load() {
		return absent, nil
	}
	var out CodeSearchResult
	err := c.Call(ctx, "code_search", map[string]any{
		"project": project, "at": a.At, "query": a.Query, "regex": a.Regex, "case": a.Case, "word": a.Word,
		"max_files": a.MaxFiles, "max_lines": a.MaxLines, "per_file": a.PerFile, "context": a.Context,
		"deadline_ms": a.Deadline.Milliseconds(),
	}, &out)
	// Un 404 de quien no habla como jig es un proxy que no publica la ruta.
	var e *Error
	if errors.As(err, &e) && (e.Code == CodeOutdated || e.NotJig && e.Code == "NotFound") {
		c.noCodeSearch.Store(time.Now().Add(codeSearchForget).UnixNano())
		return absent, nil
	}
	return out, err
}
