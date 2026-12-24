package api

// `GET …/deleted-files`: qué archivos de una carpeta ya no están, qué cambio los borró, por qué y si se movieron
// (internal/autoria, docs/diseno/HISTORIA-Y-ARBOL.md). Solo principal.

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"jighub/internal/authz"
	"jighub/internal/autoria"
	"jighub/internal/claves"
	"jighub/internal/jigd"
	"jighub/internal/mensaje"
)

// movedBudget es lo que se gasta en preguntar a jig si lo borrado se movió.
const movedBudget = 3 * time.Second

type deletedFileJSON struct {
	Path       string     `json:"path"`
	Tx         uint64     `json:"tx"`       // el cambio que lo borró
	LastRef    uint64     `json:"last_ref"` // el último @N en el que existía: va en `ref` de file
	Agent      string     `json:"agent"`
	Human      string     `json:"human,omitempty"`
	Motive     string     `json:"motive"`
	At         *time.Time `json:"at,omitempty"`
	MovedTo    string     `json:"moved_to,omitempty"`
	signedJSON            // en lo unido desde una propuesta (firma.go)
}

type deletedFilesJSON struct {
	Data       []deletedFileJSON `json:"data"`
	NextCursor *string           `json:"next_cursor"`
}

func init() {
	docs["GET "+projectGroup+"/deleted-files"] = opDoc{Tag: tCodigo, Summary: "Archivos borrados", Public: true, Perm: authz.ProjectRead, Resp: deletedFilesJSON{},
		Query: []Param{{Name: "path", In: "query", Type: "string", Desc: "Carpeta (o archivo) que mirar; sin él, todo el proyecto."}, {Name: "q", In: "query", Type: "string", Desc: "Solo las rutas que lo contienen, sin distinguir mayúsculas."}, pLimit,
			{Name: "cursor", In: "query", Type: "string", Desc: "El `next_cursor` de la respuesta anterior."}},
		Desc: "Los archivos que ya no están en `principal`, del borrado más nuevo al más viejo, cada uno con el cambio que lo borró, su agente y su motivo. `last_ref` es el último `@N` en el que existía; `moved_to`, adónde fue si ese cambio lo renombró. 503 `index_pending` si el índice de rutas aún no está."}
}

// deletedCursor es «hasta:saltados»: la lista se congela en el @N de la primera página.
func deletedCursor(s string) (upTo uint64, skip int, ok bool) {
	a, b, found := strings.Cut(s, ":")
	upTo, err := strconv.ParseUint(a, 10, 63)
	skip, err2 := strconv.Atoi(b)
	return upTo, skip, found && err == nil && err2 == nil && skip >= 0 && skip <= autoria.MaxDeletedSkip
}

func (a *API) deletedFiles(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	rel, valid := cleanPath(r.URL.Query().Get("path"))
	if !valid {
		fail(w, http.StatusBadRequest, "invalid_request", msgBadPath)
		return
	}
	limit, cursor, good := params(w, r)
	if !good {
		return
	}
	find := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(find) > autoria.MaxDeletedFind || !utf8.ValidString(find) || strings.ContainsRune(find, 0) {
		fail(w, http.StatusBadRequest, "invalid_request", "q es un trozo de la ruta, de "+strconv.Itoa(autoria.MaxDeletedFind)+" caracteres como mucho.")
		return
	}
	var upTo uint64
	var skip int
	if cursor != "" {
		if upTo, skip, good = deletedCursor(cursor); !good {
			fail(w, http.StatusBadRequest, "invalid_cursor", "El cursor no es válido: pide la lista desde el principio.")
			return
		}
	}
	if a.t.SearchDB == nil || a.t.JD == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta función no está disponible.")
		return
	}
	if r, good = a.heavy(w, r, readMemory); !good {
		return
	}
	tip, good := a.pathIndexReady(w, r.Context(), p)
	if !good {
		return
	}
	if upTo == 0 || upTo > tip {
		upTo = tip
	}
	files, more, err := autoria.DeletedFiles(r.Context(), a.t.SearchDB, p.ID, rel, find, int64(upTo), skip, limit)
	if err != nil {
		slog.ErrorContext(r.Context(), "api: archivos borrados", "proyecto", p.Slug, "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer el tronco.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), movedBudget)
	defer cancel()
	autoria.MarkMoved(ctx, files, func(ctx context.Context, tx uint64) (jigd.Diff, error) {
		return a.t.JD.DiffStat(ctx, p.JigdProject, tx)
	})
	out := deletedFilesJSON{Data: []deletedFileJSON{}}
	for _, f := range files {
		j := deletedFileJSON{Path: f.Path, Tx: f.Tx, LastRef: f.Tx - 1, Agent: f.Agent, Human: mensaje.SinCorreos(f.Human), Motive: claves.Redact(mensaje.Titulo(f.Motive)), MovedTo: f.MovedTo}
		if !f.At.IsZero() {
			t := f.At.UTC()
			j.At = &t
		}
		out.Data = append(out.Data, j)
	}
	signRows(r.Context(), a, p.ID, out.Data, func(f *deletedFileJSON) shown { return shown{f.Tx, &f.Agent, &f.Motive, &f.signedJSON} })
	if more && skip+len(files) <= autoria.MaxDeletedSkip {
		enc := encodeCursor(strconv.FormatUint(upTo, 10) + ":" + strconv.Itoa(skip+len(files)))
		out.NextCursor = &enc
		setNextLink(w, r, enc)
	}
	ok(w, out)
}
