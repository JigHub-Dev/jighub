package api

import (
	"bytes"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"jighub/internal/blame"
	"jighub/internal/histlineas"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/mensaje"
	"jighub/internal/textos"
)

// GET …/line-history: por qué cambios pasó un tramo de un archivo (internal/histlineas; docs/diseno/HISTORIA-DE-LINEAS.md). Es lo
// que la web enseña en /historia-lineas. Con `trunk` se lee otro tronco (ref es entonces un @N suyo).

// lineHistoryMemory: el archivo del que se parte y los diffs que se van mirando, de uno en uno.
const lineHistoryMemory = 32 << 20

type lineRowJSON struct {
	Kind string `json:"kind"` // context | add | del
	Old  int    `json:"old,omitempty"`
	New  int    `json:"new,omitempty"`
	Text string `json:"text"`
}

type lineChangeJSON struct {
	Tx        uint64     `json:"tx"`
	Agent     string     `json:"agent"`
	Model     *string    `json:"model,omitempty"`
	Human     *string    `json:"human,omitempty"`
	Task      string     `json:"task,omitempty"`
	Motive    string     `json:"motive,omitempty"`
	CreatedAt *time.Time `json:"created_at,omitempty"`
	Path      string     `json:"path"`
	OldPath   string     `json:"old_path,omitempty"`
	From      int        `json:"from"`
	To        int        `json:"to"`
	Added     int        `json:"added"`
	Removed   int        `json:"removed"`
	Born      bool       `json:"born"`
	// RevertedChange: el cambio es una reversión y estas líneas volvieron al deshacer ese; no las escribió.
	RevertedChange *uint64 `json:"reverted_change,omitempty"`
	// MovedFrom: el cambio trajo estas líneas tal cual de aquí; lo anterior es la historia de ese sitio.
	MovedFrom *lineMovedJSON `json:"moved_from,omitempty"`
	// FormatOnly: el proyecto lo lista como cambio de solo formato (.jighub/autoria-ignorar).
	FormatOnly bool          `json:"format_only,omitempty"`
	Rows       []lineRowJSON `json:"rows"`
	MoreRows   int           `json:"more_rows,omitempty"`
	signedJSON               // en lo unido desde una propuesta (firma.go)
}

type lineMovedJSON struct {
	Path string `json:"path"`
	From int    `json:"from"`
	To   int    `json:"to"`
}

type lineNextJSON struct {
	Ref   uint64 `json:"ref"`
	Path  string `json:"path"`
	Lines string `json:"lines"`
}

type lineHistoryJSON struct {
	Path    string           `json:"path"`
	Tx      uint64           `json:"tx"`
	From    int              `json:"from"`
	To      int              `json:"to"`
	Changes []lineChangeJSON `json:"changes"`
	Stop    string           `json:"stop"` // born | start | more | unreadable | wide
	Why     string           `json:"why"`
	Next    *lineNextJSON    `json:"next"`
}

var lineKinds = map[byte]string{' ': "context", '+': "add", '-': "del"}

func (a *API) lineHistory(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	r = r.WithContext(jigd.WithTrunk(r.Context(), strings.TrimSpace(r.URL.Query().Get("trunk"))))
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
	from, to, err := histlineas.ParseSpan(r.URL.Query().Get("lines"))
	if err != nil || to-from+1 > histlineas.MaxLines {
		fail(w, http.StatusBadRequest, "invalid_request", "Falta lines: una línea (12) o un tramo (12-30) de "+strconv.Itoa(histlineas.MaxLines)+" como mucho.")
		return
	}
	if r, good = a.heavy(w, r, lineHistoryMemory); !good {
		return
	}
	release, free := histlineas.Gate.Acquire(r.Context())
	if !free {
		w.Header().Set("Retry-After", "5")
		fail(w, http.StatusServiceUnavailable, "server_busy", "Hay demasiadas historias de líneas a la vez; reintenta en unos segundos.")
		return
	}
	defer release()
	data, info, err := a.t.JD.ReadFile(r.Context(), p.JigdProject, tx, path, histlineas.MaxFile+1)
	if err != nil {
		a.failNotFile(w, r, p, tx, path, err)
		return
	}
	if info.Target != "" || info.Kind == "symlink" || len(data) > histlineas.MaxFile || !utf8.Valid(data) || bytes.IndexByte(data[:min(len(data), 8192)], 0) >= 0 {
		fail(w, http.StatusUnprocessableEntity, "unsupported", "Solo se sigue dentro de archivos de texto de hasta 1 MiB.")
		return
	}
	lines := histlineas.CountLines(data)
	if from > lines {
		fail(w, http.StatusUnprocessableEntity, "invalid", "El archivo tiene "+strconv.Itoa(lines)+" líneas en @"+strconv.FormatUint(info.Tx, 10)+".")
		return
	}
	to = min(to, lines)
	res, err := histlineas.Walk(r.Context(), histlineas.SavedWalk(r.Context(), a.d.Q, a.t.JD, p), p.JigdProject, histlineas.Point{Tx: info.Tx, Path: path, From: from, To: to})
	if err != nil {
		if errors.Is(err, r.Context().Err()) {
			fail(w, http.StatusServiceUnavailable, "unavailable", "Se acabó el tiempo; reintenta con menos líneas.")
			return
		}
		a.failJD(w, err)
		return
	}
	undid := a.Restored(r.Context(), p, &res, lineHistoryMemory) // lineas_devueltas.go
	out := lineHistoryJSON{Path: path, Tx: info.Tx, From: from, To: to, Changes: make([]lineChangeJSON, 0, len(res.Steps)), Stop: string(res.Stop), Why: res.Why()}
	var ignored map[uint64]bool
	if len(res.Steps) > 0 { // sin la lista no se marca nada
		if ignored, err = blame.ReadIgnored(r.Context(), a.t.JD, p.JigdProject, 0); err != nil {
			slog.WarnContext(r.Context(), "api: no se pudo leer la lista de solo formato", "proyecto", p.Slug, "error", err)
		}
	}
	for _, s := range res.Steps {
		rec := s.Record
		j := lineChangeJSON{Tx: rec.Tx, Agent: rec.Agent, Model: rec.Model, Human: mensaje.SinCorreosP(rec.Human), Task: rec.Task, Motive: mensaje.Titulo(rec.Motive),
			Path: s.Path, OldPath: s.OldPath, From: s.From, To: s.To, Added: s.Added, Removed: s.Removed, Born: s.Born, FormatOnly: ignored[rec.Tx],
			Rows: make([]lineRowJSON, 0, len(s.Rows)), MoreRows: s.More}
		if rec.TimeUnixMs > 0 {
			t := rec.Time().UTC()
			j.CreatedAt = &t
		}
		if m := s.Moved; m != nil {
			j.MovedFrom = &lineMovedJSON{Path: m.Path, From: m.From, To: m.To}
		}
		for _, row := range s.Rows {
			j.Rows = append(j.Rows, lineRowJSON{Kind: lineKinds[row.Kind], Old: row.Old, New: row.New, Text: row.Text})
		}
		out.Changes = append(out.Changes, j)
	}
	signRows(r.Context(), a, p.ID, out.Changes, func(c *lineChangeJSON) shown { return shown{c.Tx, &c.Agent, &c.Motive, &c.signedJSON} })
	if n := res.Next; n != nil {
		out.Next = &lineNextJSON{Ref: n.Tx, Path: n.Path, Lines: strconv.Itoa(n.From) + "-" + strconv.Itoa(n.To)}
	}
	if undid > 0 {
		last := &out.Changes[len(out.Changes)-1]
		last.RevertedChange = &undid
		out.Why = textos.CodigoVerTramoVolvio.T(idioma.Con(r.Context(), string(idioma.ES)), last.Tx, undid)
	}
	if fixed && res.Next == nil && undid == 0 {
		immutable(w, p)
	}
	ok(w, out)
}
