package symbols

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"jighub/internal/ajeno"
	"jighub/internal/authz"
	"jighub/internal/claves"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// Service indexa las versiones de archivo de un proyecto y responde preguntas sobre el índice. Un @N se resuelve con la última
// versión de cada ruta (path_touch), así que el índice no se copia ni se recorre el árbol cuando el tronco avanza.
type Service struct {
	Q  store.Querier
	JD *jigd.Client
	// Contents, si está, es por donde HunkContext lee los archivos en vez de JD: deja recordar los de un @N.
	Contents interface {
		ReadFile(ctx context.Context, project string, tx uint64, path string, maxBytes int64) ([]byte, jigd.CatInfo, error)
	}
}

const (
	maxSymbolsPerFile = 5000
	maxWordsPerFile   = 20000
	// searchCandidates es cuántas coincidencias se miran para ordenar una búsqueda por nombre: un prefijo común tiene cientos de
	// miles en un proyecto grande.
	searchCandidates = 1000
	// MaxProjectFiles y DefaultMaxProjectBytes son el tope por proyecto de lo que se indexa del árbol: los archivos de código
	// por orden de ruta, hasta llegar a cualquiera de los dos. Lo que queda fuera se cuenta (Coverage) y se dice.
	MaxProjectFiles        = 50_000
	DefaultMaxProjectBytes = 256 << 20
)

var (
	maxProjectFiles atomic.Int64
	maxProjectBytes atomic.Int64
)

// SetLimits fija el tope por proyecto (0: el de fábrica). Se llama al arrancar.
func SetLimits(files, bytes int64) {
	maxProjectFiles.Store(files)
	maxProjectBytes.Store(bytes)
}

func projectLimits() (files, bytes int64) {
	files, bytes = maxProjectFiles.Load(), maxProjectBytes.Load()
	if files <= 0 {
		files = MaxProjectFiles
	}
	if bytes <= 0 {
		bytes = DefaultMaxProjectBytes
	}
	return files, bytes
}

// IndexContent indexa una versión de archivo cuyo contenido ya se tiene. Si ya estaba indexada no hace nada.
func (s *Service) IndexContent(ctx context.Context, p store.Project, path string, tx uint64, data []byte) error {
	if authz.DiskFull() { // derivado: se calcula cuando vuelva a haber sitio (tampoco al mirar un archivo)
		return nil
	}
	lang := LangOf(path)
	skip := Skip(path, data)
	var syms []Symbol
	var words []string
	if skip == "" && lang != "" {
		var err error
		if syms, words, err = analyze(lang, data); err != nil {
			return err // sin mirarlo no se da por vacío: queda pendiente
		}
		if len(syms) > maxSymbolsPerFile {
			syms, skip = syms[:maxSymbolsPerFile], SkipCut
		}
		if len(words) > maxWordsPerFile {
			words, skip = words[:maxWordsPerFile], SkipCut
		}
		words = append(words, importKeys(lang, data)...) // con las palabras: las sirve el mismo índice
	}
	type def struct {
		Ord   int    `json:"ord"`
		Name  string `json:"name"`
		Kind  string `json:"kind"`
		Line  int    `json:"line"`
		Col   int    `json:"col"`
		Scope string `json:"scope"`
		Sig   string `json:"sig"`
	}
	defs := make([]def, len(syms))
	for i, sy := range syms {
		defs[i] = def{Ord: i, Name: sy.Name, Kind: sy.Kind, Line: sy.Line, Col: sy.Col, Scope: sy.Scope, Sig: sy.Sig}
	}
	raw, err := json.Marshal(defs)
	if err != nil {
		return err
	}
	if words == nil {
		words = []string{}
	}
	return s.Q.SymbolIndexFile(ctx, store.SymbolIndexFileParams{
		ProjectID: p.ID, Path: path, Tx: int64(tx), Lang: lang, Skip: skip, NSymbols: int32(len(syms)), Words: words, Defs: raw,
	})
}

// IndexFile lee una versión de jigd y la indexa. Una versión demasiado grande se marca como saltada sin leerla.
func (s *Service) IndexFile(ctx context.Context, p store.Project, path string, tx uint64, size int64) error {
	if size > MaxBytes {
		return s.markSkipped(ctx, p, path, tx, "grande")
	}
	data, _, err := s.JD.ReadFile(ctx, p.JigdProject, tx, path, MaxBytes)
	if err != nil {
		if ctx.Err() == nil && fileFault(err) {
			return s.markSkipped(ctx, p, path, tx, "ilegible")
		}
		return err
	}
	return s.IndexContent(ctx, p, path, tx, data)
}

// fileFault dice si jig no puede dar ese contenido por culpa del archivo (enlace simbólico, binario, borrado, tamaño), y se
// puede apuntar como saltado. Que jig esté ocupado o sin responder no lo es: marcarlo lo dejaría fuera del índice para siempre.
func fileFault(err error) bool {
	if _, limited := jigd.Limited(err); limited || errors.Is(err, jigd.ErrUnavailable) {
		return false
	}
	var je *jigd.Error
	if errors.As(err, &je) {
		return je.Code != "Unavailable"
	}
	var big *jigd.ContentTooLarge
	var other *jigd.NotAFile
	return errors.As(err, &big) || errors.As(err, &other)
}

// analyze es Extract y WordsIn sin callarse que el análisis no se pudo hacer (ajeno.ErrNoAnalizado).
func analyze(lang string, data []byte) ([]Symbol, []string, error) {
	syms, err := extractChecked(lang, data)
	if err != nil {
		return nil, nil, err
	}
	words, err := wordsChecked(lang, data)
	return syms, words, err
}

func (s *Service) markSkipped(ctx context.Context, p store.Project, path string, tx uint64, why string) error {
	if authz.DiskFull() {
		return nil
	}
	return s.Q.SymbolIndexFile(ctx, store.SymbolIndexFileParams{ProjectID: p.ID, Path: path, Tx: int64(tx), Lang: LangOf(path), Skip: why, Words: []string{}, Defs: []byte("[]")})
}

// MissingFile es una versión vigente de un archivo de código que todavía no está en el índice.
type MissingFile struct {
	Path string
	Tx   uint64
	Size int64
}

// Missing lista hasta limit archivos de @tx sin indexar.
func (s *Service) Missing(ctx context.Context, p store.Project, tx uint64, limit int) ([]MissingFile, error) {
	files, bytes := projectLimits()
	rows, err := s.Q.SymbolMissingAt(ctx, store.SymbolMissingAtParams{ProjectID: p.ID, Tx: int64(tx), Exts: Extensions(),
		MaxFiles: files, MaxBytes: bytes, Lim: int32(limit)})
	if err != nil {
		return nil, err
	}
	out := make([]MissingFile, len(rows))
	for i, r := range rows {
		out[i] = MissingFile{Path: r.Path, Tx: uint64(r.Tx), Size: r.Size}
	}
	return out, nil
}

// Coverage es cuánto de los archivos de código de un @N está en el índice.
type Coverage struct {
	Files   int `json:"files"`     // archivos de código del árbol
	Missing int `json:"pending"`   // aún sin indexar
	Over    int `json:"over"`      // fuera por el tope del proyecto
	Skipped int `json:"skipped"`   // que no se indexan: grandes, generados, minificados, ilegibles
	Cut     int `json:"truncated"` // indexados solo en parte
}

// CoverageAt cuenta lo indexado y lo saltado de @tx.
func (s *Service) CoverageAt(ctx context.Context, p store.Project, tx uint64) (Coverage, error) {
	files, bytes := projectLimits()
	r, err := s.Q.SymbolCoverage(ctx, store.SymbolCoverageParams{ProjectID: p.ID, Tx: int64(tx), Exts: Extensions(), MaxFiles: files, MaxBytes: bytes})
	return Coverage{Files: int(r.Files), Missing: int(r.Missing), Over: int(r.Over), Skipped: int(r.Skipped), Cut: int(r.Cut)}, err
}

// MissingCount dice cuántos archivos de @tx faltan por indexar (sin contar los que quedan fuera por el tope).
func (s *Service) MissingCount(ctx context.Context, p store.Project, tx uint64) (int, error) {
	c, err := s.CoverageAt(ctx, p, tx)
	return c.Missing, err
}

// IndexUpTo indexa, en tandas, los archivos de @tx que faltan hasta indexar maxFiles o agotar el tiempo. Devuelve cuántos indexó y
// cuántos quedan.
func (s *Service) IndexUpTo(ctx context.Context, p store.Project, tx uint64, maxFiles int, budget time.Duration) (indexed, remaining int, err error) {
	if authz.DiskFull() { // sin esto la vuelta repetiría la misma tanda, que no se guarda
		remaining, err = s.MissingCount(ctx, p, tx)
		return 0, remaining, err
	}
	l := s.nuevoLote(p, tx, time.Now().Add(budget))
	for indexed < maxFiles && !l.acabado(ctx) {
		batch, err := s.Missing(ctx, p, tx, min(tandaArchivos, maxFiles-indexed))
		if err != nil {
			return indexed, 0, err
		}
		if len(batch) == 0 {
			return indexed, 0, nil
		}
		done, err := l.indexar(ctx, batch)
		indexed += done
		if err != nil {
			return indexed, 0, err
		}
		if done == 0 { // lo que queda no se puede apuntar ahora
			break
		}
	}
	remaining, err = s.MissingCount(ctx, p, tx)
	return indexed, remaining, err
}

// Def es una definición hallada en el índice.
type Def struct {
	Name  string
	Kind  string
	Lang  string
	Path  string
	Tx    uint64 // versión del archivo (el @N que lo escribió)
	Line  int
	Col   int
	Scope string
	Sig   string
	Match string // por el tipo del valor: MatchSure, MatchPossible o ""
}

// Defs devuelve dónde se define un nombre en @tx.
func (s *Service) Defs(ctx context.Context, p store.Project, tx uint64, name string, limit int) ([]Def, error) {
	rows, err := s.Q.SymbolDefsByName(ctx, store.SymbolDefsByNameParams{ProjectID: p.ID, Name: name, Tx: int64(tx), Lim: int32(limit)})
	if err != nil {
		return nil, err
	}
	out := make([]Def, len(rows))
	for i, r := range rows {
		out[i] = Def{Name: r.Name, Kind: r.Kind, Lang: r.Lang, Path: r.Path, Tx: uint64(r.Tx), Line: int(r.Line), Col: int(r.Col), Scope: r.Scope, Sig: claves.Redact(r.Sig)}
	}
	return out, nil
}

// Known devuelve, de una lista de nombres, los que tienen alguna definición en @tx.
func (s *Service) Known(ctx context.Context, p store.Project, tx uint64, names []string) (map[string]bool, error) {
	out := map[string]bool{}
	if len(names) == 0 {
		return out, nil
	}
	rows, err := s.Q.SymbolKnownNames(ctx, store.SymbolKnownNamesParams{ProjectID: p.ID, Names: names, Tx: int64(tx)})
	if err != nil {
		return nil, err
	}
	for _, n := range rows {
		out[n] = true
	}
	return out, nil
}

// Query es una búsqueda de símbolos por nombre.
type Query struct {
	Text     string
	Contains bool // false: por prefijo
	Kinds    []string
	Langs    []string
	Limit    int
}

// likeEscape escapa lo que LIKE entiende como comodín.
func likeEscape(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

// Search busca símbolos por nombre en @tx. Primero va la coincidencia exacta, luego los que empiezan por el texto y, con
// Contains, los que lo llevan dentro; en cada grupo, los nombres más cortos antes. Con más de searchCandidates coincidencias en un
// grupo se ordenan solo esas: siempre son más que Limit, así que quien pide una de más sabe que hay más.
func (s *Service) Search(ctx context.Context, p store.Project, tx uint64, q Query) ([]Def, error) {
	text := strings.ToLower(strings.TrimSpace(q.Text))
	if text == "" {
		return nil, nil
	}
	if q.Kinds == nil {
		q.Kinds = []string{}
	}
	if q.Langs == nil {
		q.Langs = []string{}
	}
	if q.Limit <= 0 {
		q.Limit = 50
	}
	high := text + "\U0010FFFF" // cota del rango de los que empiezan por text
	cand := int32(max(searchCandidates, q.Limit))
	rows, err := s.Q.SymbolSearchPrefix(ctx, store.SymbolSearchPrefixParams{ProjectID: p.ID, Tx: int64(tx), Low: text, High: high,
		Kinds: q.Kinds, Langs: q.Langs, Candidates: cand, Lim: int32(q.Limit)})
	if err != nil {
		return nil, err
	}
	out := make([]Def, len(rows))
	for i, r := range rows {
		out[i] = Def{Name: r.Name, Kind: r.Kind, Lang: r.Lang, Path: r.Path, Tx: uint64(r.Tx), Line: int(r.Line), Col: int(r.Col), Scope: r.Scope, Sig: claves.Redact(r.Sig)}
	}
	if !q.Contains || len(out) >= q.Limit {
		return out, nil
	}
	rest, err := s.Q.SymbolSearchContains(ctx, store.SymbolSearchContainsParams{ProjectID: p.ID, Tx: int64(tx), Pattern: "%" + likeEscape(text) + "%",
		Low: text, High: high, Kinds: q.Kinds, Langs: q.Langs, Candidates: cand, Lim: int32(q.Limit - len(out))})
	if err != nil {
		return nil, err
	}
	for _, r := range rest {
		out = append(out, Def{Name: r.Name, Kind: r.Kind, Lang: r.Lang, Path: r.Path, Tx: uint64(r.Tx), Line: int(r.Line), Col: int(r.Col), Scope: r.Scope, Sig: claves.Redact(r.Sig)})
	}
	return out, nil
}

// FileSymbols son los símbolos de una versión de archivo. Indexed es false si esa versión todavía no está en el índice.
type FileSymbols struct {
	Symbols []Symbol
	Lang    string
	Skip    string
	Indexed bool
}

// InFile devuelve el esquema de un archivo: sus símbolos por orden de aparición.
func (s *Service) InFile(ctx context.Context, p store.Project, path string, versionTx uint64) (FileSymbols, error) {
	f, err := s.Q.SymbolFileGet(ctx, store.SymbolFileGetParams{ProjectID: p.ID, Path: path, Tx: int64(versionTx)})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return FileSymbols{}, nil
		}
		return FileSymbols{}, err
	}
	out := FileSymbols{Lang: f.Lang, Skip: f.Skip, Indexed: true}
	rows, err := s.Q.SymbolsInFile(ctx, store.SymbolsInFileParams{ProjectID: p.ID, Path: path, Tx: int64(versionTx)})
	if err != nil {
		return out, err
	}
	for _, r := range rows {
		out.Symbols = append(out.Symbols, Symbol{Name: r.Name, Kind: r.Kind, Line: int(r.Line), Col: int(r.Col), Scope: r.Scope, Sig: claves.Redact(r.Sig)})
	}
	return out, nil
}

// RefFile es un archivo de @tx donde aparece una palabra.
type RefFile struct {
	Path string
	Tx   uint64
	Lang string
}

// RefFiles lista los archivos de @tx donde aparece la palabra completa (hasta limit, por ruta).
func (s *Service) RefFiles(ctx context.Context, p store.Project, tx uint64, word string, limit int) ([]RefFile, error) {
	rows, err := s.Q.SymbolRefFiles(ctx, store.SymbolRefFilesParams{ProjectID: p.ID, Tx: int64(tx), Word: word, Lim: int32(limit)})
	if err != nil {
		return nil, err
	}
	out := make([]RefFile, len(rows))
	for i, r := range rows {
		out[i] = RefFile{Path: r.Path, Tx: uint64(r.Tx), Lang: r.Lang}
	}
	return out, nil
}

// Occurrence es una aparición de una palabra en una versión de archivo.
type Occurrence struct {
	Line int
	Col  int
	Text string // la línea, sin sangría y cortada; las apariciones de una misma línea comparten el texto
}

// keptUses es lo más que se guarda de cada archivo: lo que alguna respuesta llega a enseñar.
const keptUses = 20

// Uses son las apariciones de una palabra en un archivo: cuántas hay y las primeras.
type Uses struct {
	Count int
	Lines []Occurrence
}

// Occurrences lee una versión de archivo y devuelve dónde aparece la palabra completa, fuera de comentarios y cadenas.
func (s *Service) Occurrences(ctx context.Context, p store.Project, f RefFile, word string) (Uses, error) {
	data, _, err := s.JD.ReadFile(ctx, p.JigdProject, f.Tx, f.Path, MaxBytes)
	if err != nil {
		return Uses{}, err
	}
	return occurrencesChecked(f.Lang, data, word)
}

// OccurrencesIn es la parte pura de Occurrences: busca la palabra en un texto. Lo que devuelve y lo que usa de paso no crece
// con el número de apariciones.
func OccurrencesIn(lang string, data []byte, word string) Uses {
	out, _ := occurrencesChecked(lang, data, word)
	return out
}

func occurrencesChecked(lang string, data []byte, word string) (Uses, error) {
	return ajeno.Analizar(context.Background(), "symbols.occurrences", len(data), ajeno.Tope, ajeno.Plazo, func() (Uses, error) { return occurrencesInHere(lang, data, word), nil })
}

func occurrencesInHere(lang string, data []byte, word string) Uses {
	var u Uses
	text := normalize(data)
	eachIdent(lang, text, func(name string, line, col int) {
		if name != word {
			return
		}
		u.Count++
		if len(u.Lines) < keptUses {
			u.Lines = append(u.Lines, Occurrence{Line: line, Col: col})
		}
	})
	// el texto de cada línea, una sola vez y copiado: no retiene el archivo
	n, last, shown := 1, 0, ""
	for i := range u.Lines {
		want := u.Lines[i].Line
		for ; n < want; n++ {
			_, text, _ = strings.Cut(text, "\n")
		}
		if want != last {
			line, _, _ := strings.Cut(text, "\n")
			last, shown = want, lineText(line)
		}
		u.Lines[i].Text = shown
	}
	return u
}

func lineText(line string) string {
	t := claves.Redact(strings.TrimSpace(line))
	runes := 0
	for i := range t {
		if runes++; runes == 200 {
			if utf8.RuneCountInString(t[i:]) > 1 {
				return t[:i] + "…"
			}
			break
		}
	}
	return strings.Clone(t)
}

// Totals son las definiciones y los archivos con definiciones de @tx.
type Totals struct {
	Symbols int
	Files   int
}

// TotalsAt cuenta lo indexado en @tx.
func (s *Service) TotalsAt(ctx context.Context, p store.Project, tx uint64) (Totals, error) {
	r, err := s.Q.SymbolTotals(ctx, store.SymbolTotalsParams{ProjectID: p.ID, Tx: int64(tx)})
	return Totals{Symbols: int(r.Symbols), Files: int(r.Files)}, err
}
