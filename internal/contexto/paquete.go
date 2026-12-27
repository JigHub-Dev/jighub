package contexto

// El paquete de contexto de una tarea (docs/diseno/PAQUETE-DE-CONTEXTO.md): aquí van las formas, qué palabras de la tarea se
// buscan, cómo se ordenan los archivos y cómo se recorta al tamaño pedido. Quien lee la base y jig es internal/api.

import (
	"bytes"
	"cmp"
	"encoding/json"
	"path"
	"slices"
	"strings"
	"time"
	"unicode"

	"jighub/internal/firmado"
	"jighub/internal/resumenrev"
	"jighub/internal/symbols"
)

const (
	// MaxTerms son las palabras de la tarea que se buscan; MaxFiles, los archivos que van en el paquete.
	MaxTerms = 12
	MaxFiles = 10
	// DefaultBytes, MinBytes y MaxPackBytes acotan el tamaño pedido.
	DefaultBytes = 12000
	MinBytes     = 2000
	MaxPackBytes = 60000
	maxReasons   = 4
)

// Change es un cambio del tronco: quién lo hizo y por qué.
type Change struct {
	Tx            uint64    `json:"tx"`
	Agent         string    `json:"agent"`
	Human         string    `json:"human,omitempty"`
	Motive        string    `json:"motive"`
	At            time.Time `json:"at"`
	firmado.Otros           // en lo unido desde una propuesta Agent es quien la propuso; aquí, los demás
}

// Def es una definición de un archivo; Match, que su nombre casa con algo de la tarea.
type Def struct {
	Name  string `json:"name"`
	Kind  string `json:"kind"`
	Line  int    `json:"line"`
	Sig   string `json:"sig,omitempty"`
	Match bool   `json:"match,omitempty"`
}

// Snippet es el código de una definición que casa, con las claves tapadas.
type Snippet struct {
	Name string `json:"name"`
	From int    `json:"from"`
	To   int    `json:"to"`
	Text string `json:"text"`
}

// PackFile es un archivo del paquete y por qué está.
type PackFile struct {
	Path            string    `json:"path"`
	Why             []string  `json:"why"`
	Size            int64     `json:"size"`
	LastChange      *Change   `json:"last_change,omitempty"`
	Owners          []string  `json:"owners,omitempty"`
	Zones           []string  `json:"zones,omitempty"`
	Definitions     []Def     `json:"definitions,omitempty"`
	MoreDefinitions int       `json:"more_definitions,omitempty"`
	Snippets        []Snippet `json:"snippets,omitempty"`
	History         []Change  `json:"history,omitempty"` // cambios anteriores al último
}

// Companion es un archivo que suele entrar en el mismo cambio que alguno del paquete.
type Companion struct {
	Path     string `json:"path"`
	With     string `json:"with"`
	Together int    `json:"together"`
	Of       int    `json:"of"`
}

// Note es lo que otro agente o una persona dejó para quien trabaje ahí.
type Note struct {
	Path string `json:"path,omitempty"`
	By   string `json:"by"`
	Text string `json:"text"`
}

// Busy es quién está ya en un archivo: con cambios sin entrar o habiendo avisado (Intent).
type Busy struct {
	Path   string `json:"path"`
	Agent  string `json:"agent"`
	Task   string `json:"task,omitempty"`
	Intent bool   `json:"intent,omitempty"`
}

// Pack es el paquete entero.
type Pack struct {
	Tx    uint64     `json:"tx"`
	Terms []string   `json:"terms"`
	Files []PackFile `json:"files"`
	// Missing son las rutas pedidas que no están en el @N.
	Missing    []string    `json:"missing,omitempty"`
	Tests      []Test      `json:"tests,omitempty"`
	Untested   []string    `json:"untested,omitempty"`
	Related    []Companion `json:"changes_with,omitempty"`
	Guides     []string    `json:"guides,omitempty"`
	Notes      []Note      `json:"notes,omitempty"`
	InProgress []Busy      `json:"in_progress,omitempty"`
	// Omitted son archivos que también salieron y no caben.
	Omitted []string `json:"omitted,omitempty"`
	// Truncated: se quitó algo para caber en lo pedido.
	Truncated bool `json:"truncated,omitempty"`
	// Partial es lo que no se pudo mirar; vacío ahí no quiere decir que no haya.
	Partial []string `json:"partial,omitempty"`
	// Limited: quien pregunta no es miembro, así que no van las notas ni quién está.
	Limited       bool   `json:"limited,omitempty"`
	UntrustedText string `json:"untrusted_text"`
}

// Palabras que están en cualquier encargo y no dicen dónde mirar.
var stopwords = func() map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.Fields(`que para con los las del una uno unos unas por como cuando donde sin hay más mas ser está esta este esto
		eso ese esa son sus les pero porque desde hasta entre sobre también tambien todo toda todos todas cada otro otra
		añadir anadir arreglar cambiar hacer poner quitar falla fallo debe puede tiene archivo archivos código codigo función
		funcion prueba pruebas tarea nuevo nueva ahora solo cuyo cual cuales quien
		the and for with that this from when where add fix make should must into not are was use using change changes new old
		file files code function test tests bug task issue please need needs also only all any can will`) {
		out[w] = true
	}
	return out
}()

// documents son extensiones que se nombran en un encargo y no son de un lenguaje con símbolos.
var documents = map[string]bool{".md": true, ".json": true, ".toml": true, ".yaml": true, ".yml": true, ".sql": true, ".html": true,
	".css": true, ".txt": true, ".mod": true, ".proto": true, ".xml": true, ".ini": true, ".cfg": true, ".lock": true}

// Terms saca de un texto las palabras que buscar (primero las que parecen identificadores) y las rutas que nombra.
func Terms(text string) (words, paths []string) {
	fields := strings.FieldsFunc(text, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("_./-", r)
	})
	type word struct {
		text string
		code bool
	}
	var found []word
	seen, seenPath := map[string]bool{}, map[string]bool{}
	add := func(w string) {
		low := strings.ToLower(w)
		if len(w) < 3 || len(w) > 100 || seen[low] || stopwords[low] || strings.Trim(w, "0123456789") == "" {
			return
		}
		seen[low] = true
		found = append(found, word{w, looksLikeName(w)})
	}
	for _, f := range fields {
		f = strings.Trim(f, "./-")
		if f == "" {
			continue
		}
		ext := strings.ToLower(path.Ext(f))
		if strings.Contains(f, "/") || documents[ext] || symbols.LangOf(f) != "" {
			if !seenPath[f] && len(f) <= 1024 && len(paths) < MaxTargets {
				seenPath[f] = true
				paths = append(paths, f)
			}
			continue
		}
		for _, part := range strings.FieldsFunc(f, func(r rune) bool { return r == '.' || r == '-' }) {
			add(part)
		}
	}
	slices.SortStableFunc(found, func(a, b word) int {
		if a.code != b.code {
			if a.code {
				return -1
			}
			return 1
		}
		return 0
	})
	for _, w := range found[:min(len(found), MaxTerms)] {
		words = append(words, w.text)
	}
	return words, paths
}

// looksLikeName dice si una palabra está escrita como un identificador: con guion bajo o con una mayúscula dentro.
func looksLikeName(w string) bool {
	for i, r := range w {
		if r == '_' || i > 0 && unicode.IsUpper(r) {
			return true
		}
	}
	return false
}

// Ranking junta los puntos de cada archivo y por qué los tiene.
type Ranking struct {
	score map[string]int
	why   map[string][]string
}

// Add suma puntos a un archivo. Una razón repetida no vuelve a sumar.
func (r *Ranking) Add(file string, points int, why string) {
	if r.score == nil {
		r.score, r.why = map[string]int{}, map[string][]string{}
	}
	if slices.Contains(r.why[file], why) {
		return
	}
	r.score[file] += points
	r.why[file] = append(r.why[file], why)
}

// Has dice si el archivo ya salió.
func (r *Ranking) Has(file string) bool { _, ok := r.score[file]; return ok }

// Why son sus razones, las primeras.
func (r *Ranking) Why(file string) []string {
	w := r.why[file]
	return w[:min(len(w), maxReasons)]
}

// Top son los n de más puntos. Lo generado y lo de terceros no entran nunca (ver Excluded). Las pruebas (que van aparte) pesan
// menos, salvo que se hayan pedido (keep).
func (r *Ranking) Top(n int, keep map[string]bool) []string {
	weight := func(p string) int {
		s := r.score[p] * 4
		if keep[p] {
			return s
		}
		if resumenrev.IsTest(p) {
			return s / 2
		}
		return s
	}
	out := make([]string, 0, len(r.score))
	for p := range r.score {
		if !Excluded(p) {
			out = append(out, p)
		}
	}
	slices.SortFunc(out, func(a, b string) int { return cmp.Or(cmp.Compare(weight(b), weight(a)), strings.Compare(a, b)) })
	return out[:min(len(out), n)]
}

// Excluded dice si el archivo no puede ir en el paquete, ni pidiéndolo: generado o de terceros.
func Excluded(p string) bool { return resumenrev.Generated(p) || thirdParty(p) }

func thirdParty(p string) bool {
	for _, seg := range strings.Split(path.Dir(p), "/") {
		if seg == "vendor" || seg == "node_modules" || seg == "dist" || seg == "third_party" {
			return true
		}
	}
	return false
}

// NameMatches apunta los archivos cuyo nombre o ruta llevan las palabras de la tarea.
func NameMatches(r *Ranking, files []File, words []string) {
	low := make([]string, len(words))
	for i, w := range words {
		low[i] = strings.ToLower(w)
	}
	for _, f := range files {
		p := strings.ToLower(f.Path)
		stem := strings.TrimSuffix(path.Base(p), path.Ext(p))
		flat := strings.ReplaceAll(stem, "_", "")
		hits := 0
		for i, w := range low {
			switch {
			case stem == w || flat == strings.ReplaceAll(w, "_", ""):
				r.Add(f.Path, 30, "se llama "+words[i]) // idioma: no, API y MCP
			case len(w) >= 4 && hits < 2 && strings.Contains(p, w):
				r.Add(f.Path, 10, "ruta con "+words[i]) // idioma: no, API y MCP
				hits++
			}
		}
	}
}

// Size es lo que ocupa el paquete tal como se manda (sin escapar <, > y &).
func Size(p *Pack) int {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(p)
	return b.Len()
}

// Fit recorta el paquete hasta que ocupa como mucho max bytes, quitando primero lo que menos ayuda: trozos de los últimos
// archivos, historia, definiciones que no casan y, al final, archivos enteros (que quedan nombrados en Omitted).
func Fit(p *Pack, max int) {
	for Size(p) > max {
		if !shrink(p) {
			return
		}
		p.Truncated = true
	}
}

// cut deja la lista en keep; false si ya estaba.
func cut[T any](list *[]T, keep int) bool {
	if len(*list) <= keep {
		return false
	}
	*list = (*list)[:len(*list)-1]
	return true
}

func shrink(p *Pack) bool {
	return dropSnippet(p, 2) || dropHistory(p, 1) || dropDefinition(p, 6, false) ||
		cut(&p.Omitted, 10) || cut(&p.Related, 3) || cut(&p.Notes, 3) || cut(&p.InProgress, 5) || cut(&p.Tests, 6) || cut(&p.Guides, 3) ||
		dropSnippet(p, 0) || dropHistory(p, 0) || dropDefinition(p, 2, true) || dropFile(p, 3) ||
		cut(&p.Notes, 0) || cut(&p.Related, 0) || dropDefinition(p, 0, true) || cut(&p.Tests, 2) || cut(&p.Untested, 2) ||
		cut(&p.InProgress, 1) || cut(&p.Guides, 0) || cut(&p.Omitted, 0) || dropFile(p, 1) || cut(&p.Terms, 0) ||
		cut(&p.Tests, 0) || cut(&p.Untested, 0) || cut(&p.InProgress, 0) || cut(&p.Missing, 0) || dropOwners(p)
}

// dropOwners quita los responsables de un archivo: una línea de CODEOWNERS puede llevar nombres larguísimos y el tamaño pedido
// vale también para ellos.
func dropOwners(p *Pack) bool {
	for i := len(p.Files) - 1; i >= 0; i-- {
		if f := &p.Files[i]; len(f.Owners) > 0 {
			f.Owners = nil
			return true
		}
	}
	return false
}

// dropSnippet quita el último trozo de los archivos desde from, empezando por abajo.
func dropSnippet(p *Pack, from int) bool {
	for i := len(p.Files) - 1; i >= from; i-- {
		if f := &p.Files[i]; cut(&f.Snippets, 0) {
			return true
		}
	}
	return false
}

func dropHistory(p *Pack, from int) bool {
	for i := len(p.Files) - 1; i >= from; i-- {
		if f := &p.Files[i]; cut(&f.History, 0) {
			return true
		}
	}
	return false
}

// dropDefinition quita una definición del archivo más bajo que tenga más de keep; las que casan solo si matches.
func dropDefinition(p *Pack, keep int, matches bool) bool {
	for i := len(p.Files) - 1; i >= 0; i-- {
		f := &p.Files[i]
		if len(f.Definitions) <= keep {
			continue
		}
		for j := len(f.Definitions) - 1; j >= 0; j-- {
			if matches || !f.Definitions[j].Match {
				f.Definitions = slices.Delete(f.Definitions, j, j+1)
				f.MoreDefinitions++
				return true
			}
		}
	}
	return false
}

// dropFile pasa el último archivo a Omitted si quedan más de keep.
func dropFile(p *Pack, keep int) bool {
	if len(p.Files) <= keep {
		return false
	}
	last := p.Files[len(p.Files)-1]
	p.Files = p.Files[:len(p.Files)-1]
	p.Omitted = append([]string{last.Path}, p.Omitted...)
	return true
}
