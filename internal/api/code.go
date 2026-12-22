package api

import (
	"encoding/base64"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"jighub/internal/blame"
	"jighub/internal/jigd"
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
}

type treeJSON struct {
	Tx      uint64      `json:"tx"`
	Path    string      `json:"path"`
	Entries []entryJSON `json:"entries"`
}

func (a *API) tree(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	tx, fixed, good := refParam(w, r)
	if !good {
		return
	}
	path, good2 := cleanPath(r.URL.Query().Get("path"))
	if !good2 {
		fail(w, http.StatusBadRequest, "invalid_request", "path no es una ruta válida.")
		return
	}
	if r, good = a.heavy(w, r, readMemory); !good {
		return
	}
	t, err := a.t.JD.Tree(r.Context(), p.JigdProject, tx, path)
	if err != nil {
		a.failJD(w, err)
		return
	}
	out := treeJSON{Tx: t.Tx, Path: t.Path, Entries: make([]entryJSON, 0, len(t.Entries))}
	for _, e := range t.Entries {
		out.Entries = append(out.Entries, entryJSON{Name: e.Name, Path: e.Path, Kind: e.Kind, Size: e.Size, Mode: e.Mode, Hash: e.Hash, LastTx: e.LastTx, Files: e.Files})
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
}

func (a *API) file(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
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
	if r, good = a.heavy(w, r, readMemory); !good {
		return
	}
	data, info, err := a.t.JD.ReadFile(r.Context(), p.JigdProject, tx, path, maxFileBytes+1)
	if err != nil {
		a.failJD(w, err)
		return
	}
	if len(data) > maxFileBytes {
		fail(w, http.StatusUnprocessableEntity, "too_large", "El archivo pasa de 2 MiB; la API no lo entrega.")
		return
	}
	// De un README se pinta el markdown para mirar si esconde texto (hiddenReadme).
	name := strings.ToLower(info.Path[strings.LastIndex(info.Path, "/")+1:])
	if r.URL.Query().Get("format") != "raw" && strings.HasPrefix(name, "readme") && !a.more(w, readMemory+renderMemory+60*int64(len(data)), readMemory) {
		return
	}
	if fixed {
		immutable(w, p)
	}
	if r.URL.Query().Get("format") == "raw" {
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
	if utf8.Valid(data) {
		out.Encoding, out.Content = "utf-8", string(data)
		out.HiddenText = hiddenReadme(r.Context(), info.Path, data)
	} else {
		out.Encoding, out.Content = "base64", base64Std(data)
	}
	ok(w, out)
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
	// Skipped: el cambio de solo formato que se saltó para llegar a tx (skip_formatting).
	Skipped *uint64 `json:"skipped,omitempty"`
}

type blameJSON struct {
	Path      string           `json:"path"`
	Tx        uint64           `json:"tx"`
	Lines     int              `json:"lines"`
	Truncated bool             `json:"truncated"`
	Ranges    []blameRangeJSON `json:"ranges"`
	// SkippedChanges: los cambios de la lista que se saltaron en alguna línea (skip_formatting).
	SkippedChanges []uint64 `json:"skipped_changes,omitempty"`
}

// blame da la autoría línea a línea: cada tramo dice qué cambio lo escribió, quién (agente, modelo, persona) y por qué (motivo).
func (a *API) blame(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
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
	memory := int64(readMemory)
	if skip {
		memory = blame.SkipMemory
	}
	if r, good = a.heavy(w, r, memory); !good {
		return
	}
	res, err := a.t.JD.Blame(r.Context(), p.JigdProject, path, tx)
	if err != nil {
		a.failJD(w, err)
		return
	}
	out := blameJSON{Path: res.Path, Tx: res.Tx, Lines: res.Lines, Truncated: res.Truncated, Ranges: make([]blameRangeJSON, 0, len(res.Ranges))}
	for _, rg := range res.Ranges {
		out.Ranges = append(out.Ranges, blameRange(rg))
	}
	if skip && !a.skipFormatting(w, r, p, res, &out) {
		return
	}
	if fixed && !skip { // la lista se lee de la punta: con ella la respuesta puede cambiar
		immutable(w, p)
	}
	ok(w, out)
}

func blameRange(rg jigd.BlameRange) blameRangeJSON {
	j := blameRangeJSON{From: rg.From, To: rg.To, Tx: rg.Tx, Agent: rg.Agent, Model: rg.Model, Human: rg.Human, Task: rg.Task, Motive: rg.Motive}
	if rg.TimeUnixMs > 0 {
		t := time.UnixMilli(rg.TimeUnixMs).UTC()
		j.CreatedAt = &t
	}
	return j
}

func base64Std(b []byte) string { return base64.StdEncoding.EncodeToString(b) }
