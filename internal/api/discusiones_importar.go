package api

// Traer discusiones de un zip: POST …/discussions/import (el zip como cuerpo, application/zip), internal/migrate/discussions_zip.go.

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/migrate"
	"jighub/internal/subidas"
)

const discussionImportPath = "/api/v1/projects/{org}/{project}/discussions/import"

type discussionImportSkippedJSON struct {
	Title string `json:"title"`
	Why   string `json:"why"`
}

type discussionImportJSON struct {
	Created  int                           `json:"created"`
	Existing int                           `json:"existing"` // ya estaban: no se tocan
	Comments int                           `json:"comments"` // comentarios y respuestas nuevos
	Hidden   int                           `json:"hidden"`   // ocultos o borrados en el origen: no vienen
	Skipped  []discussionImportSkippedJSON `json:"skipped"`
	More     int                           `json:"more,omitempty"`
	Cut      []discussionImportSkippedJSON `json:"cut,omitempty"` // entraron, pero no enteras
	MoreCut  int                           `json:"more_cut,omitempty"`
}

func (a *API) discussionImport(w http.ResponseWriter, r *http.Request, c caller) {
	// Lo que se rechaza sin leer el archivo cierra la conexión.
	read := false
	defer func() {
		if !read {
			w.Header().Set("Connection", "close")
		}
	}()
	if _, _, good := a.categoryGate(w, r, c); !good { // discusiones encendidas y mantener el proyecto
		return
	}
	if a.com.Pool == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "La capa de comunidad no está disponible.")
		return
	}
	if !subidas.OnlyType(r, "application/zip") {
		fail(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "Envía el archivo como cuerpo, con Content-Type: application/zip.")
		return
	}
	done, good := uploading(w, c)
	if !good {
		return
	}
	defer done()
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, migrate.DiscussionZipMax))
	var tooBig *http.MaxBytesError
	switch {
	case errors.As(err, &tooBig):
		fail(w, http.StatusRequestEntityTooLarge, "payload_too_large", "El zip pasa de 16 MiB. Sube solo la carpeta «discusiones», o en varias partes: lo que ya esté no se duplica.")
		return
	case err != nil:
		fail(w, http.StatusRequestTimeout, "too_slow", "El archivo no llegó entero. Vuelve a enviarlo.")
		return
	}
	read = true
	org, p, good := a.categoryGate(w, r, c) // recibir pudo tardar
	if !good {
		return
	}
	res, err := migrate.ImportDiscussionsZip(r.Context(), a.com.Pool, p, c.actor.Handle, bytes.NewReader(data), int64(len(data)))
	if res.Created+res.Comments > 0 {
		a.au.Log(context.WithoutCancel(r.Context()), audit.Event{OrgID: &org.ID, Action: "project.discussion.import", ResourceKind: "project", ResourceID: p.ID.String(),
			IP: c.ip, Detail: map[string]any{"discusiones": res.Created, "comentarios": res.Comments, "permiso": string(authz.ProjectSettings)}}.By(c.actor))
	}
	if err != nil {
		a.failWiki(w, err) // sus errores son *wiki.Error, como los del zip de una wiki
		return
	}
	out := discussionImportJSON{Created: res.Created, Existing: res.Existing, Comments: res.Comments, Hidden: res.Hidden, Skipped: []discussionImportSkippedJSON{}, More: res.More, MoreCut: res.MoreCut}
	for _, s := range res.Cut {
		out.Cut = append(out.Cut, discussionImportSkippedJSON{Title: s.Title, Why: s.Why})
	}
	for _, s := range res.Skipped {
		out.Skipped = append(out.Skipped, discussionImportSkippedJSON{Title: s.Title, Why: s.Why})
	}
	ok(w, out)
}
