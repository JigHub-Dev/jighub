package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"jighub/internal/autoria"
	"jighub/internal/blame"
	"jighub/internal/jigd"
	"jighub/internal/mensaje"
	"jighub/internal/store"
)

// maxFileBytes es lo más grande que la API entrega de un archivo (jigd rechaza más de 2 MiB en línea).
const maxFileBytes = 2 << 20

type entryJSON struct {
	Name   string  `json:"name"`
	Path   string  `json:"path"`
	Kind   string  `json:"kind"` // file | symlink | dir
	Size   int64   `json:"size"`
	Mode   string  `json:"mode,omitempty"`
	Hash   *string `json:"hash"`
	LastTx uint64  `json:"last_tx"`
	Files  int     `json:"files,omitempty"`
	// LastChange va solo con ?changes=true (arbol_cambios.go).
	LastChange *entryChangeJSON `json:"last_change,omitempty"`
}

type treeJSON struct {
	Tx      uint64      `json:"tx"`
	Path    string      `json:"path"`
	Entries []entryJSON `json:"entries"`
	// Total y Next solo con limit: cuántas entradas tiene la carpeta y, si quedan, el nombre que va en after para seguir.
	Total *int    `json:"total,omitempty"`
	Next  *string `json:"next,omitempty"`
}

// maxTreePage es lo más que se pide a jig en un tramo de carpeta.
const maxTreePage = 10000

func (a *API) tree(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	r = readTrunk(r)                       // los tres leen el tronco que diga ?trunk=
	r, good = a.markerRefs(w, r, p, "ref") // marcadores_ref.go
	if !good {
		return
	}
	tx, fixed, good := refParam(w, r)
	if !good {
		return
	}
	path, good2 := cleanPath(r.URL.Query().Get("path"))
	if !good2 {
		fail(w, http.StatusBadRequest, "invalid_request", msgBadPath)
		return
	}
	changes := r.URL.Query().Get("changes") == "true"
	if changes && jigd.TrunkOf(r.Context()) != "" {
		fail(w, http.StatusUnprocessableEntity, "invalid", "changes solo vale en principal.")
		return
	}
	limit, after := 0, r.URL.Query().Get("after")
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > maxTreePage {
			fail(w, http.StatusBadRequest, "invalid_request", "limit va de 1 a 10000 entradas; sigue con after.")
			return
		}
		limit = n
	}
	if len(after) > 1024 || strings.Contains(after, "/") {
		fail(w, http.StatusBadRequest, "invalid_request", "after es el nombre de una entrada de la carpeta: el next de la respuesta anterior.")
		return
	}
	if r, good = a.heavy(w, r, readMemory); !good {
		return
	}
	t, err := a.t.JD.TreePage(r.Context(), p.JigdProject, tx, path, limit, after)
	if err != nil {
		var refused *jigd.Error
		if path != "" && errors.As(err, &refused) && refused.Code == "InvalidArgument" {
			if info, e := a.t.JD.Cat(r.Context(), p.JigdProject, tx, path); e == nil && info.Kind != "dir" {
				fail(w, http.StatusUnprocessableEntity, "invalid", "«"+path+"» es un archivo, no una carpeta. Léelo con GET …/file?path="+path+" (en MCP, read_file; en jh, «jh archivo ver <org/proyecto> "+path+"»).")
				return
			}
		}
		a.failLostPath(w, r, p, tx, path, err) // ruta_perdida.go
		return
	}
	out := treeJSON{Tx: t.Tx, Path: t.Path, Entries: make([]entryJSON, 0, len(t.Entries)), Total: t.Total, Next: t.Next}
	for _, e := range t.Entries {
		out.Entries = append(out.Entries, entryJSON{Name: e.Name, Path: e.Path, Kind: e.Kind, Size: e.Size, Mode: e.Mode, Hash: e.Hash, LastTx: e.LastTx, Files: e.Files})
	}
	if changes {
		if err := a.addLastChanges(r.Context(), p, out.Entries); err != nil {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los cambios de la carpeta.")
			return
		}
	}
	if fixed {
		immutable(w, p)
	}
	ok(w, out)
}

type fileJSON struct {
	Path       string `json:"path"`
	Tx         uint64 `json:"tx"`
	Kind       string `json:"kind"`
	Size       int64  `json:"size"`
	Hash       string `json:"hash"`
	Executable bool   `json:"executable"`
	Target     string `json:"target,omitempty"` // enlace simbólico
	Encoding   string `json:"encoding"`         // utf-8 | base64
	Content    string `json:"content"`
	HiddenText bool   `json:"hidden_text,omitempty"` // lleva algo que la web no enseña
	// Solo con lines: content trae de la línea from_line a to_line (ambas incluidas) de total_lines (archivo_tramo.go).
	FromLine   int `json:"from_line,omitempty"`
	ToLine     int `json:"to_line,omitempty"`
	TotalLines int `json:"total_lines,omitempty"`
}

func (a *API) file(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	r = readTrunk(r)                       // los tres leen el tronco que diga ?trunk=
	r, good = a.markerRefs(w, r, p, "ref") // marcadores_ref.go
	if !good {
		return
	}
	tx, fixed, good := refParam(w, r)
	if !good {
		return
	}
	path, good2 := cleanPath(r.URL.Query().Get("path"))
	if !good2 || path == "" {
		fail(w, http.StatusBadRequest, "invalid_request", "Falta path (la ruta de un archivo).")
		return
	}
	from, to, good := spanParam(w, r)
	if !good {
		return
	}
	unheld := r // para lo que no cabe: la web aparta lo suyo
	if r, good = a.heavy(w, r, readMemory); !good {
		return
	}
	data, info, err := a.t.JD.ReadFile(r.Context(), p.JigdProject, tx, path, maxFileBytes+1)
	var big *jigd.ContentTooLarge
	var link *jigd.NotAFile
	switch {
	case errors.As(err, &link) && link.Info.Kind == "symlink":
		a.linkFile(w, r, p, fixed, path, link.Info)
		return
	case errors.As(err, &big) && from > 0:
		a.largeSpan(w, r, p, fixed, path, info, from, to)
		return
	case errors.As(err, &big):
		a.largeFile(w, unheld, p, tx, path, big.Size)
		return
	case err != nil:
		a.failNotFile(w, r, p, tx, path, err)
		return
	case len(data) > maxFileBytes:
		a.largeFile(w, unheld, p, tx, path, int64(len(data)))
		return
	}
	// De un README se pinta el markdown para mirar si esconde texto (hiddenReadme).
	name := strings.ToLower(info.Path[strings.LastIndex(info.Path, "/")+1:])
	format := r.URL.Query().Get("format")
	if format != "raw" && format != "sha256" && strings.HasPrefix(name, "readme") && !a.more(w, readMemory+renderMemory+60*int64(len(data)), readMemory) {
		return
	}
	if fixed {
		immutable(w, p)
	}
	if format == "sha256" {
		sum := sha256.Sum256(data)
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("X-Jig-Tx", strconv.FormatUint(info.Tx, 10))
		_, _ = io.WriteString(w, SumLine(sum[:], info.Path[strings.LastIndex(info.Path, "/")+1:]))
		return
	}
	if format == "raw" {
		sum := sha256.Sum256(data)
		w.Header().Set("X-Checksum-Sha256", hex.EncodeToString(sum[:]))
		ct := "application/octet-stream"
		if utf8.Valid(data) {
			ct = "text/plain; charset=utf-8"
		}
		w.Header().Set("Content-Type", ct)
		w.Header().Set("Content-Disposition", "inline")
		w.Header().Set("X-Jig-Tx", strconv.FormatUint(info.Tx, 10))
		_, _ = w.Write(data)
		return
	}
	out := fileJSON{Path: info.Path, Tx: info.Tx, Kind: info.Kind, Size: info.Size, Hash: info.Hash, Executable: info.Executable, Target: info.Target}
	// Con un byte 0 no es texto aunque pase por UTF-8 (un binario pequeño, UTF-16): quien lo lee recibiría basura.
	if utf8.Valid(data) && bytes.IndexByte(data, 0) < 0 {
		out.Encoding, out.Content = "utf-8", string(data)
		out.HiddenText = hiddenReadme(r.Context(), info.Path, data)
	} else {
		out.Encoding, out.Content = "base64", base64Std(data)
	}
	if from > 0 {
		span := &spanWriter{from: from, to: to, max: maxFileBytes}
		_, _ = span.Write(data)
		answerSpan(w, out, span)
		return
	}
	ok(w, out)
}

// linkFile contesta un enlace simbólico: no tiene contenido propio, se dice adónde apunta.
func (a *API) linkFile(w http.ResponseWriter, r *http.Request, p store.Project, fixed bool, path string, info jigd.CatInfo) {
	if format := r.URL.Query().Get("format"); format == "raw" || format == "sha256" {
		fail(w, http.StatusUnprocessableEntity, "unsupported", "«"+path+"» es un enlace simbólico a «"+info.Target+"»: no tiene bytes propios. Pide la ruta a la que apunta.")
		return
	}
	if fixed {
		immutable(w, p)
	}
	ok(w, fileJSON{Path: info.Path, Tx: info.Tx, Kind: info.Kind, Size: info.Size, Hash: info.Hash, Target: info.Target, Encoding: "utf-8"})
}

// failFolder contesta, si en tx la ruta es una carpeta, que lo es y con qué se lista.
func (a *API) failFolder(w http.ResponseWriter, r *http.Request, p store.Project, tx uint64, path string) bool {
	if path == "" {
		return false
	}
	if t, err := a.t.JD.TreePage(r.Context(), p.JigdProject, tx, path, 1, ""); err != nil || t.Path != path {
		return false
	}
	fail(w, http.StatusUnprocessableEntity, "unsupported", "«"+path+"» es una carpeta, no un archivo. Lista lo que hay: GET …/tree?path="+path+" (en MCP, list_files con path; en jh, «jh archivos <org/proyecto> --ruta "+path+"»).")
	return true
}

// failNotFile es failLostPath para quien pidió un archivo: si la ruta es una carpeta, lo dice y con qué se lista.
func (a *API) failNotFile(w http.ResponseWriter, r *http.Request, p store.Project, tx uint64, path string, err error) {
	var other *jigd.NotAFile
	if errors.As(err, &other) && other.Info.Kind == "symlink" {
		fail(w, http.StatusUnprocessableEntity, "unsupported", "«"+path+"» es un enlace simbólico a «"+other.Info.Target+"»: pide la ruta a la que apunta.")
		return
	}
	// Al leer una carpeta jigd contesta «no está»: hay que mirar antes de contar que se movió o se borró.
	if (jigd.IsNotFound(err) || jigd.IsUnsupportedFile(err) || errors.As(err, &other)) && a.failFolder(w, r, p, tx, path) {
		return
	}
	a.failLostPath(w, r, p, tx, path, err)
}

// largeFile es un archivo que pasa de maxFileBytes: con format=raw sale por trozos hasta jigd.MaxServe (y con format=sha256, su
// suma); si no, se dice cómo conseguirlo.
func (a *API) largeFile(w http.ResponseWriter, r *http.Request, p store.Project, tx uint64, path string, size int64) {
	format := r.URL.Query().Get("format")
	raw := format == "raw" || format == "sha256"
	switch {
	case size > jigd.MaxServe:
		fail(w, http.StatusUnprocessableEntity, "too_large", "El archivo pasa de 64 MiB y no se entrega suelto: baja su carpeta con GET …/archive/punta.tar.gz?path=CARPETA.")
	case !raw || a.archive.Raw == nil:
		failDetails(w, http.StatusUnprocessableEntity, "too_large", "El archivo pasa de 2 MiB: léelo por tramos con lines=1-500 (en MCP, read_file con offset y limit; en jh, «archivo ver org/proyecto ruta:1-500») o entero con format=raw (hasta 64 MiB; en jh, «archivo ver … --a ARCHIVO»).", map[string]any{"size": size})
	default:
		w.(*bufWriter).release() // lo apartado para la respuesta en memoria
		a.archive.Raw(w, r, p, tx, path, a.archiveReply(w))
	}
}

type blameRangeJSON struct {
	From      int        `json:"from"`
	To        int        `json:"to"`
	Tx        *uint64    `json:"tx"`
	Agent     string     `json:"agent"`
	Model     *string    `json:"model,omitempty"`
	Human     *string    `json:"human,omitempty"`
	Task      string     `json:"task,omitempty"`
	Motive    string     `json:"motive,omitempty"`
	CreatedAt *time.Time `json:"created_at,omitempty"`
	// GitAuthor: en lo subido desde git, el autor de la confirmación (lo dice git); agent es entonces quien subió.
	GitAuthor string `json:"git_author,omitempty"`
	// Skipped: el cambio de solo formato que se saltó para llegar a tx (skip_formatting).
	Skipped *uint64 `json:"skipped,omitempty"`
	// MovedIn: el cambio que trajo estas líneas tal cual de moved_from; tx es quien las escribió.
	MovedIn   *uint64 `json:"moved_in,omitempty"`
	MovedFrom string  `json:"moved_from,omitempty"`
	// RestoredIn: la reversión que devolvió estas líneas al deshacer reverted_change; tx es quien las había escrito.
	RestoredIn     *uint64 `json:"restored_in,omitempty"`
	RevertedChange *uint64 `json:"reverted_change,omitempty"`
	signedJSON             // en lo unido desde una propuesta (firma.go)
}

type blameJSON struct {
	Path      string           `json:"path"`
	Tx        uint64           `json:"tx"`
	Lines     int              `json:"lines"`
	Truncated bool             `json:"truncated"`
	Ranges    []blameRangeJSON `json:"ranges"`
	// SkippedChanges: los cambios de la lista que se saltaron en alguna línea (skip_formatting).
	SkippedChanges []uint64 `json:"skipped_changes,omitempty"`
	// Authors: las líneas que tiene cada agente, hasta 10, primero quien más.
	Authors []autoria.LineShare `json:"authors,omitempty"`
	// Partial: no se terminó de seguir lo movido y lo revertido; algunas líneas pueden salir a nombre de quien las movió o revirtió.
	Partial bool `json:"partial,omitempty"`
}

// blame da la autoría línea a línea: cada tramo dice qué cambio lo escribió, quién (agente, modelo, persona) y por qué (motivo).
func (a *API) blame(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	r = readTrunk(r)                       // los tres leen el tronco que diga ?trunk=
	r, good = a.markerRefs(w, r, p, "ref") // marcadores_ref.go
	if !good {
		return
	}
	tx, fixed, good := refParam(w, r)
	if !good {
		return
	}
	path, good2 := cleanPath(r.URL.Query().Get("path"))
	if !good2 || path == "" {
		fail(w, http.StatusBadRequest, "invalid_request", "Falta path (la ruta de un archivo).")
		return
	}
	skip := r.URL.Query().Get("skip_formatting") == "true"
	if skip && jigd.TrunkOf(r.Context()) != "" { // la lista de solo formato habla de los @N de principal
		fail(w, http.StatusBadRequest, "invalid_request", "skip_formatting solo vale en principal: su lista nombra cambios de ese tronco.")
		return
	}
	memory := int64(readMemory)
	if skip {
		memory = blame.SkipMemory
	}
	if r, good = a.heavy(w, r, memory); !good {
		return
	}
	res, at, err := a.t.JD.BlameVersion(r.Context(), p.JigdProject, path, tx) // res.Tx: el último que cambió el archivo, como en la web
	if err != nil {
		a.failNotFile(w, r, p, tx, path, err)
		return
	}
	out := blameJSON{Path: res.Path, Tx: at, Lines: res.Lines, Truncated: res.Truncated, Ranges: make([]blameRangeJSON, 0, len(res.Ranges))}
	for _, rg := range res.Ranges {
		out.Ranges = append(out.Ranges, blameRange(rg))
	}
	if skip && !a.skipFormatting(w, r, p, res, &out) {
		return
	}
	a.followLines(r.Context(), p, res, &out) // autoria_movidas.go
	signRows(r.Context(), a, p.ID, out.Ranges, func(g *blameRangeJSON) shown {
		if g.Tx == nil {
			return shown{}
		}
		return shown{*g.Tx, &g.Agent, &g.Motive, &g.signedJSON}
	})
	if jigd.TrunkOf(r.Context()) == "" { // el índice, y con él el autor de git, es el de principal
		if err := a.gitAuthors(r.Context(), p, out.Ranges); err != nil {
			slog.WarnContext(r.Context(), "api: autoría sin el autor de git", "proyecto", p.Slug, "error", err)
		}
	}
	byAgent := map[string]int{}
	for _, rg := range out.Ranges {
		byAgent[rg.Agent] += rg.To - rg.From + 1
	}
	out.Authors = autoria.LineShares(byAgent)
	if fixed && !skip && !out.Partial { // la lista se lee de la punta: con ella la respuesta puede cambiar
		immutable(w, p)
	}
	ok(w, out)
}

// gitAuthors pone en cada tramo el autor de git del cambio que lo escribió, si vino de git. Sin correo.
func (a *API) gitAuthors(ctx context.Context, p store.Project, ranges []blameRangeJSON) error {
	var txs []int64
	for _, g := range ranges {
		if g.Tx != nil && !slices.Contains(txs, int64(*g.Tx)) {
			txs = append(txs, int64(*g.Tx))
		}
	}
	if len(txs) == 0 {
		return nil
	}
	recs, err := a.d.Q.GetTrunkRecords(ctx, store.GetTrunkRecordsParams{ProjectID: p.ID, Txs: txs})
	if err != nil {
		return err
	}
	names := map[uint64]string{}
	for _, rec := range recs {
		names[uint64(rec.Tx)] = mensaje.SinCorreos(rec.GitAuthor)
	}
	for i := range ranges {
		if ranges[i].Tx != nil {
			ranges[i].GitAuthor = names[*ranges[i].Tx]
		}
	}
	return nil
}

func blameRange(rg jigd.BlameRange) blameRangeJSON {
	j := blameRangeJSON{From: rg.From, To: rg.To, Tx: rg.Tx, Agent: rg.Agent, Model: rg.Model, Human: mensaje.SinCorreosP(rg.Human), Task: rg.Task, Motive: mensaje.Titulo(rg.Motive)}
	if rg.TimeUnixMs > 0 {
		t := time.UnixMilli(rg.TimeUnixMs).UTC()
		j.CreatedAt = &t
	}
	return j
}

func base64Std(b []byte) string { return base64.StdEncoding.EncodeToString(b) }
