package api

// GET …/link-check: los enlaces relativos de los documentos Markdown del repositorio que no llevan a ningún archivo
// (internal/revisarenlaces). No visita ninguna dirección.

import (
	"context"
	"net/http"
	"time"

	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/revisarenlaces"
)

type linkCheckJSON struct {
	Tx uint64 `json:"tx"`
	revisarenlaces.DocLinksReport
	// Unread dice que algún documento no se pudo leer ahora.
	Unread bool `json:"unread"`
}

func init() {
	docs["GET "+projectGroup+"/link-check"] = opDoc{Tag: tCodigo, Summary: "Buscar enlaces rotos en la documentación del repositorio", Perm: authz.ProjectRead, Resp: linkCheckJSON{},
		Query: []Param{pRef},
		Desc:  "Los enlaces relativos (a archivos, carpetas o secciones del proyecto) de los archivos `.md` en `ref` (la punta sin él) que no llevan a nada, con la ruta, la línea y, si hay una sola candidata, la que se quería. Las direcciones de fuera no se visitan. Las páginas de la wiki tienen `GET …/wiki-broken-links`."}
}

func (a *API) linkCheck(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	tx, _, good := refParam(w, r)
	if !good {
		return
	}
	if a.t.JD == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta función no está disponible.")
		return
	}
	snap, held, done, good := a.fileList(w, r, p, tx)
	if !good {
		return
	}
	defer done()
	ctx, cancel := context.WithTimeout(held.Context(), 20*time.Second)
	defer cancel()
	paths := make([]string, len(snap.Files))
	for i, f := range snap.Files {
		paths[i] = f.Path
	}
	out := linkCheckJSON{Tx: snap.Tx}
	out.DocLinksReport = revisarenlaces.Check(ctx, paths, func(path string, max int) ([]byte, bool, bool) {
		b, info, err := a.t.JD.ReadHead(ctx, p.JigdProject, snap.Tx, path, int64(max))
		if err != nil {
			out.Unread = out.Unread || !jigd.IsNotFound(err)
			return nil, false, false
		}
		return b, int64(len(b)) >= info.Size, true
	})
	ok(w, out)
}
