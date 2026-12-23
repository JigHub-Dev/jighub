package api

// Traer y llevarse la wiki en un zip: POST …/wiki/import (el zip como cuerpo, application/zip) y GET …/wiki/zip.

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"time"

	"jighub/internal/migrate"
	"jighub/internal/subidas"
)

type wikiImportSkippedJSON struct {
	Title string `json:"title"`
	Why   string `json:"why"`
}

type wikiImportJSON struct {
	Created  int                     `json:"created"`
	Existing int                     `json:"existing"` // ya estaban: no se tocan
	Images   int                     `json:"images"`
	Skipped  []wikiImportSkippedJSON `json:"skipped"`
	Left     []string                `json:"left"` // otros archivos del zip que no entraron (los primeros)
	More     int                     `json:"more,omitempty"`
}

func (a *API) wikiImport(w http.ResponseWriter, r *http.Request, c caller) {
	// Lo que se rechaza sin leer el archivo cierra la conexión.
	read := false
	defer func() {
		if !read {
			w.Header().Set("Connection", "close")
		}
	}()
	wc, good := a.wikiMayWrite(w, r, c)
	if !good {
		return
	}
	who, good := a.wikiWho(w, r, c)
	if !good {
		return
	}
	access, err := a.wiki.Access(r.Context(), wc.p, who)
	if err == nil && !access.Edit {
		err = access.Why
	}
	if err != nil {
		a.failWiki(w, err)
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
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, migrate.WikiZipMax))
	var tooBig *http.MaxBytesError
	switch {
	case errors.As(err, &tooBig):
		fail(w, http.StatusRequestEntityTooLarge, "payload_too_large", "El zip pasa de 16 MiB. Pártelo en varios: lo que ya esté no se duplica.")
		return
	case err != nil:
		fail(w, http.StatusRequestTimeout, "too_slow", "El archivo no llegó entero. Vuelve a enviarlo.")
		return
	}
	read = true
	wc, who, good = a.wikiNow(w, r, c, wc) // recibir pudo tardar
	if !good {
		return
	}
	res, err := migrate.ImportWikiZip(r.Context(), a.wiki, wc.p, who, bytes.NewReader(data), int64(len(data)))
	if err != nil {
		a.failWiki(w, err)
		return
	}
	out := wikiImportJSON{Created: res.Created, Existing: res.Existing, Images: res.Images, Skipped: []wikiImportSkippedJSON{}, Left: append([]string{}, res.Left...), More: res.More}
	for _, s := range res.Skipped {
		out.Skipped = append(out.Skipped, wikiImportSkippedJSON{Title: s.Title, Why: s.Why})
	}
	ok(w, out)
}

func (a *API) wikiZip(w http.ResponseWriter, r *http.Request, c caller) {
	wc, who, good := a.wikiRead(w, r, c)
	if !good {
		return
	}
	archive, err := a.wiki.Archive(r.Context(), wc.p, who)
	if err != nil {
		a.failWiki(w, err)
		return
	}
	out := w.(*bufWriter).direct() // no se guarda entero en memoria: sale según se arma
	out.Header().Set("Content-Type", "application/zip")
	out.Header().Set("Content-Disposition", `attachment; filename="wiki-`+wc.p.Slug+`-`+time.Now().UTC().Format("20060102")+`.zip"`)
	out.Header().Set("Cache-Control", "private, no-store")
	// Un fallo a medias deja el zip sin índice: quien lo abre lo ve roto.
	_ = archive.Write(r.Context(), out)
}
