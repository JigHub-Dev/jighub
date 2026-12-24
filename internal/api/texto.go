package api

import (
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"jighub/internal/autoria"
	"jighub/internal/codesearch"
	"jighub/internal/histtexto"
	"jighub/internal/jigd"
	"jighub/internal/mensaje"
)

// GET …/text-history: en qué cambios se añadió o se quitó un texto (internal/histtexto; docs/diseno/QUIEN-PUSO-UN-TEXTO.md). Es lo
// que la web enseña en /quien-puso; aquí solo del tronco principal, como /blame.

// textHistoryMemory: las páginas de diff que se van mirando, de una en una, y lo que se guarda de ellas.
const textHistoryMemory = 32 << 20

type textLineJSON struct {
	Kind string `json:"kind"` // add | del
	Old  int    `json:"old,omitempty"`
	New  int    `json:"new,omitempty"`
	Text string `json:"text"`
}

type textFileJSON struct {
	Path      string         `json:"path"`
	OldPath   string         `json:"old_path,omitempty"`
	Added     int            `json:"added"`
	Removed   int            `json:"removed"`
	Lines     []textLineJSON `json:"lines"`
	MoreLines int            `json:"more_lines,omitempty"`
}

type textChangeJSON struct {
	Tx         uint64         `json:"tx"`
	Agent      string         `json:"agent"`
	Model      *string        `json:"model,omitempty"`
	Human      *string        `json:"human,omitempty"`
	Task       string         `json:"task,omitempty"`
	Motive     string         `json:"motive,omitempty"`
	CreatedAt  *time.Time     `json:"created_at,omitempty"`
	Effect     string         `json:"effect"` // added | removed | moved
	Added      int            `json:"added"`
	Removed    int            `json:"removed"`
	Files      []textFileJSON `json:"files"`
	MoreFiles  int            `json:"more_files,omitempty"`
	signedJSON                // en lo unido desde una propuesta (firma.go)
}

type textNextJSON struct {
	Ref  uint64 `json:"ref"`
	Path string `json:"path"`
}

type textHistoryJSON struct {
	Query      string           `json:"q"`
	Path       string           `json:"path"`
	Tx         uint64           `json:"tx"`
	Changes    []textChangeJSON `json:"changes"`
	Looked     int              `json:"looked"`
	Stop       string           `json:"stop"` // start | more
	Why        string           `json:"why"`
	Unread     []uint64         `json:"unread"`
	UnreadMore int              `json:"unread_more,omitempty"`
	Next       *textNextJSON    `json:"next"`
}

// dayParam lee una fecha AAAA-MM-DD (UTC) y le suma days; vacía es el cero. ok es false si no es una fecha.
func dayParam(v string, days int) (t time.Time, ok bool) {
	if v == "" {
		return t, true
	}
	t, err := time.Parse(time.DateOnly, v)
	if err != nil {
		return time.Time{}, false
	}
	return t.AddDate(0, 0, days), true
}

func (a *API) textHistory(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	r = readTrunk(r)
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
	text := r.URL.Query().Get("q")
	regex := r.URL.Query().Get("regex") == "true"
	if histtexto.Check(text) != nil {
		fail(w, http.StatusBadRequest, "invalid_request", "Falta q: de 3 caracteres a "+strconv.Itoa(histtexto.MaxBytes)+" bytes en una línea, o un bloque de hasta "+
			strconv.Itoa(histtexto.MaxBlockLines)+" líneas y "+strconv.Itoa(histtexto.MaxBlockBytes)+" bytes.")
		return
	}
	since, okSince := dayParam(r.URL.Query().Get("since"), 0)
	until, okUntil := dayParam(r.URL.Query().Get("until"), 1)
	if !okSince || !okUntil {
		fail(w, http.StatusBadRequest, "invalid_request", "since y until son fechas AAAA-MM-DD.")
		return
	}
	var re *regexp.Regexp
	if regex {
		var err error
		if re, err = histtexto.Regex(r.Context(), text); err != nil {
			var bad *codesearch.SyntaxError
			switch {
			case errors.As(err, &bad):
				fail(w, http.StatusBadRequest, "invalid_request", strings.TrimSpace(bad.Reason+" "+bad.Hint))
			case errors.Is(err, histtexto.ErrRegexLines):
				fail(w, http.StatusBadRequest, "invalid_request", "La expresión regular se busca línea a línea: escríbela en una sola.")
			case errors.Is(err, histtexto.ErrEmptyMatch):
				fail(w, http.StatusBadRequest, "invalid_request", "La expresión no puede coincidir con el texto vacío.")
			default:
				w.Header().Set("Retry-After", "10")
				fail(w, http.StatusServiceUnavailable, "server_busy", "Hay demasiadas búsquedas a la vez; reintenta en unos segundos.")
			}
			return
		}
	}
	if r, good = a.heavy(w, r, textHistoryMemory); !good {
		return
	}
	release, free := histtexto.Gate.Acquire(r.Context())
	if !free {
		w.Header().Set("Retry-After", "10")
		fail(w, http.StatusServiceUnavailable, "server_busy", "Hay demasiadas búsquedas en la historia a la vez (una por persona); reintenta en unos segundos.")
		return
	}
	defer release()
	if tx == 0 && jigd.TrunkOf(r.Context()) != "" { // la punta de ese tronco, no la del proyecto
		last, err := a.t.JD.Log(r.Context(), p.JigdProject, 0, 0, 1)
		if err != nil {
			a.failJD(w, err)
			return
		}
		tx = last.Tip
	}
	if tx == 0 {
		st, err := a.t.JD.Folders(r.Context(), p.JigdProject)
		if err != nil {
			a.failJD(w, err)
			return
		}
		tx = st.Tip
	}
	q := histtexto.Query{Text: text, Path: path, Tx: tx, Re: re, Agent: strings.TrimSpace(r.URL.Query().Get("agent")), Since: since, Until: until}
	if path != "" {
		info, err := a.t.JD.Cat(r.Context(), p.JigdProject, tx, path)
		switch {
		case err == nil:
			q.File = info.Kind != "dir"
		case !jigd.IsNotFound(err): // lo que ya no está se busca igual: es lo normal cuando algo se quitó
			a.failJD(w, err)
			return
		}
	}
	proposed, err := autoria.Propuestos(r.Context(), a.d.Q, p.ID, q.Agent)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer el tronco.")
		return
	}
	q.Proposed = proposed
	res, err := histtexto.Walk(r.Context(), a.t.JD, p.JigdProject, q)
	if err != nil {
		if errors.Is(err, r.Context().Err()) {
			fail(w, http.StatusServiceUnavailable, "unavailable", "Se acabó el tiempo; reintenta acotando con path.")
			return
		}
		a.failJD(w, err)
		return
	}
	out := textHistoryJSON{Query: text, Path: path, Tx: tx, Changes: make([]textChangeJSON, 0, len(res.Hits)), Looked: res.Looked,
		Stop: string(res.Stop), Why: res.Why(), Unread: append([]uint64{}, res.Unread...), UnreadMore: res.UnreadMore}
	for _, h := range res.Hits {
		rec := h.Record
		j := textChangeJSON{Tx: rec.Tx, Agent: rec.Agent, Model: rec.Model, Human: mensaje.SinCorreosP(rec.Human), Task: rec.Task, Motive: mensaje.Titulo(rec.Motive),
			Effect: string(h.Kind()), Added: h.Added, Removed: h.Removed, Files: make([]textFileJSON, 0, len(h.Files)), MoreFiles: h.MoreFiles}
		if rec.TimeUnixMs > 0 {
			t := rec.Time().UTC()
			j.CreatedAt = &t
		}
		for _, f := range h.Files {
			file := textFileJSON{Path: f.Path, OldPath: f.OldPath, Added: f.Added, Removed: f.Removed, MoreLines: f.MoreLines, Lines: make([]textLineJSON, 0, len(f.Lines))}
			for _, l := range f.Lines {
				file.Lines = append(file.Lines, textLineJSON{Kind: lineKinds[l.Kind], Old: l.Old, New: l.New, Text: l.Text})
			}
			j.Files = append(j.Files, file)
		}
		out.Changes = append(out.Changes, j)
	}
	signRows(r.Context(), a, p.ID, out.Changes, func(c *textChangeJSON) shown { return shown{c.Tx, &c.Agent, &c.Motive, &c.signedJSON} })
	if res.Stop == histtexto.StopMore {
		out.Next = &textNextJSON{Ref: res.NextTx, Path: res.NextPath}
	}
	if fixed && res.Stop != histtexto.StopMore {
		immutable(w, p)
	}
	ok(w, out)
}
