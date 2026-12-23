package api

// GET …/stale-docs: la documentación que nombra archivos que cambiaron después de escribirla (internal/docsviejos): páginas
// de la wiki y archivos .md del repositorio. Es una pista para quien la mantiene, no una comprobación de lo que dice.

import (
	"cmp"
	"context"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"jighub/internal/authz"
	"jighub/internal/docsviejos"
	"jighub/internal/jigd"
	"jighub/internal/rls"
	"jighub/internal/secciones"
)

const (
	// Los archivos .md que se leen y lo que suman; lo que se devuelve y las rutas que se dan de cada documento.
	staleMaxFiles     = 300
	staleMaxFileBytes = 256 << 10
	staleMaxBytes     = 4 << 20
	staleMaxDocs      = 100
	staleMaxChanged   = 10
	staleMaxPaths     = 20000
	// staleMemory es lo que se aparta: los textos de la wiki (8 MiB), los del repositorio y sus rutas.
	staleMemory = 32 << 20
)

type staleChangeJSON struct {
	Path    string    `json:"path"`
	Tx      uint64    `json:"tx"` // el último @N que la tocó
	At      time.Time `json:"at"`
	Deleted bool      `json:"deleted,omitempty"` // borrada o movida
}

type staleDocJSON struct {
	Kind  string `json:"kind"`            // wiki | file
	Page  string `json:"page,omitempty"`  // dirección de la página de la wiki
	Title string `json:"title,omitempty"` // su título
	Path  string `json:"path,omitempty"`  // ruta del .md del repositorio
	// UpdatedAt es cuándo se guardó la página; UpdatedTx, el @N que escribió el archivo por última vez.
	UpdatedAt *time.Time        `json:"updated_at,omitempty"`
	UpdatedTx uint64            `json:"updated_tx,omitempty"`
	URL       string            `json:"url,omitempty"`
	Changed   []staleChangeJSON `json:"changed"`
	More      int               `json:"more,omitempty"` // rutas cambiadas que no van en changed
}

type staleDocsJSON struct {
	Tx    uint64         `json:"tx"`
	Since uint64         `json:"since,omitempty"`
	Stale []staleDocJSON `json:"stale"`
	// Pages y Files son lo mirado; si los totales son mayores, el resto no cupo.
	Pages      int `json:"pages"`
	PagesTotal int `json:"pages_total"`
	Files      int `json:"files"`
	FilesTotal int `json:"files_total"` // hasta uno más de lo que se mira: con más, no se cuentan
	// Truncated: quedó documentación sin mirar o sin dar. Unread: algún archivo no se pudo leer ahora.
	Truncated bool `json:"truncated"`
	Unread    bool `json:"unread"`
}

func init() {
	docs["GET "+projectGroup+"/stale-docs"] = opDoc{Tag: tCodigo, Summary: "Documentación que nombra código que cambió después", Perm: authz.ProjectRead, Resp: staleDocsJSON{},
		Query: []Param{{Name: "since", In: "query", Type: "string", Desc: "Solo cambios posteriores a este @N (por ejemplo, el anterior al tuyo)."}},
		Desc: "Las páginas de la wiki y los `.md` del repositorio que nombran rutas de archivos que cambiaron (o se borraron o movieron) " +
			"después de escribirlos, con esas rutas y su último @N. Cuentan las rutas escritas enteras, desde la raíz o desde la carpeta del " +
			"documento, y los enlaces a archivos del proyecto; que salga no dice que esté mal, y lo que no nombra rutas no sale. Solo principal. " +
			"Hasta 8 MiB de wiki, 300 archivos o 4 MiB de `.md`, 100 documentos y 10 rutas por documento."}
}

// staleSource es un documento y las rutas que nombra.
type staleSource struct {
	doc      staleDocJSON
	mentions []docsviejos.Mention
}

func (a *API) staleDocs(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	var since uint64
	if v := r.URL.Query().Get("since"); v != "" {
		n, err := strconv.ParseUint(strings.TrimPrefix(v, "@"), 10, 63)
		if err != nil {
			fail(w, http.StatusBadRequest, "invalid_request", "since es el @N a partir del que miras, como @42.")
			return
		}
		since = n
	}
	if a.t.JD == nil || a.t.SearchDB == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta función no está disponible.")
		return
	}
	ctx := rls.WithOrg(r.Context(), p.OrgID)
	tip, good := a.pathIndexReady(w, ctx, p)
	if !good {
		return
	}
	held, good := a.heavy(w, r.WithContext(ctx), staleMemory)
	if !good {
		return
	}
	ctx, cancel := context.WithTimeout(held.Context(), 20*time.Second)
	defer cancel()
	base := "/" + org.Slug + "/" + p.Slug
	out := staleDocsJSON{Tx: tip, Since: since, Stale: []staleDocJSON{}}
	var sources []staleSource

	if a.wiki != nil && !secciones.Off(p, secciones.Wiki) {
		who, good := a.wikiWho(w, r, c)
		if !good {
			return
		}
		pages, total, err := a.wiki.Texts(ctx, p, who)
		if err != nil {
			a.failWiki(w, err)
			return
		}
		out.Pages, out.PagesTotal = len(pages), total
		for _, pg := range pages {
			at := pg.UpdatedAt
			sources = append(sources, staleSource{
				doc:      staleDocJSON{Kind: "wiki", Page: pg.Slug, Title: pg.Title, UpdatedAt: &at, URL: a.webURL(base + "/wiki/" + pg.Slug)},
				mentions: docsviejos.Mentions(pg.Body, "", base),
			})
		}
	}

	files, err := docsviejos.Docs(ctx, a.t.SearchDB, p.ID, staleMaxFiles+1)
	if err != nil {
		slog.ErrorContext(ctx, "API: no se pudo ver la documentación del repositorio", "proyecto", p.Slug, "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo mirar la documentación.")
		return
	}
	out.FilesTotal = len(files)
	left := staleMaxBytes
	for _, f := range files {
		if out.Files == staleMaxFiles || left <= 0 || ctx.Err() != nil {
			break
		}
		b, info, err := a.t.JD.ReadHead(ctx, p.JigdProject, tip, f.Path, int64(min(staleMaxFileBytes, left)))
		if err != nil {
			out.Unread = out.Unread || !jigd.IsNotFound(err)
			continue
		}
		left -= len(b)
		out.Files++
		out.Truncated = out.Truncated || int64(len(b)) < info.Size
		sources = append(sources, staleSource{
			doc:      staleDocJSON{Kind: "file", Path: f.Path, UpdatedTx: f.Tx},
			mentions: docsviejos.Mentions(string(b), f.Path, base),
		})
	}
	out.Truncated = out.Truncated || out.Files < out.FilesTotal || out.Pages < out.PagesTotal

	var paths []string
	seen := map[string]bool{}
	for _, s := range sources {
		for _, m := range s.mentions {
			for _, path := range m {
				switch {
				case seen[path]:
				case len(paths) == staleMaxPaths:
					out.Truncated = true
				default:
					seen[path] = true
					paths = append(paths, path)
				}
			}
		}
	}
	last, err := docsviejos.Files(ctx, a.t.SearchDB, p.ID, paths)
	if err != nil {
		slog.ErrorContext(ctx, "API: no se pudo ver qué cambió de lo que nombra la documentación", "proyecto", p.Slug, "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo mirar la historia.")
		return
	}
	for _, s := range sources {
		changed := docsviejos.Newer(s.mentions, s.doc.Path, last, func(f docsviejos.File) bool {
			if f.Tx <= since {
				return false
			}
			if s.doc.UpdatedAt != nil {
				return f.At.After(*s.doc.UpdatedAt)
			}
			return f.Tx > s.doc.UpdatedTx
		})
		if len(changed) == 0 {
			continue
		}
		d := s.doc
		d.More = max(len(changed)-staleMaxChanged, 0)
		for _, ch := range changed[:min(len(changed), staleMaxChanged)] {
			d.Changed = append(d.Changed, staleChangeJSON{Path: ch.Path, Tx: ch.Tx, At: ch.At, Deleted: ch.Deleted})
		}
		out.Stale = append(out.Stale, d)
	}
	// Lo que cambió hace menos, primero.
	slices.SortStableFunc(out.Stale, func(x, y staleDocJSON) int { return cmp.Compare(y.Changed[0].Tx, x.Changed[0].Tx) })
	if len(out.Stale) > staleMaxDocs {
		out.Stale, out.Truncated = out.Stale[:staleMaxDocs], true
	}
	ok(w, out)
}
