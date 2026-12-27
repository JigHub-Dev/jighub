package web

// «Lo que te dejó» (internal/issues/pedido_dejado.go): la descarga de cada archivo y la lista que pinta la página del pedido.
// Lo que sube un agente es contenido ajeno: en este dominio solo se enseñan las imágenes de verdad y el Markdown saneado.

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/a-h/templ"
	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/db"
	"jighub/internal/issues"
	"jighub/internal/md"
	"jighub/internal/secciones"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vrevision"
)

// leftRenderBytes es cuánto Markdown se pinta en una página de pedido; lo que pase de ahí solo se descarga.
const leftRenderBytes = 1 << 20

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, _, p *http.ServeMux) {
		p.HandleFunc("GET /{org}/{proj}/pedido-archivo/{id}", s.project(s.leftDownload))
	})
}

// leftDownload entrega un archivo dejado a quien puede ver el proyecto. En línea solo va lo que por su contenido es una imagen;
// todo lo demás (HTML, SVG, Markdown, texto) baja como archivo. Con ?rev=N, esa versión; sin él, la de ahora.
func (s *Server) leftDownload(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, _ *store.User) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	rev := 0
	if q := r.URL.Query(); q.Has("rev") {
		n, err := strconv.ParseUint(q.Get("rev"), 10, 31)
		if err != nil || n == 0 {
			s.notFound(w, r)
			return
		}
		rev = int(n)
	}
	f, data, err := s.issues.LeftData(r.Context(), convProject(ref), id, rev)
	// Lo anclado a un issue se apaga con la sección, como el resto de sus archivos.
	if errors.Is(err, issues.ErrNotFound) || err == nil && f.Issue > 0 && secciones.Off(ref.Project, secciones.Issues) {
		s.notFound(w, r)
		return
	}
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, textos.IssuesNNoLeerArchivo.T(r.Context()), textos.IssuesNVuelveSegundos.T(r.Context()))
		return
	}
	h := w.Header()
	if t := issues.LeftImageType(data); t != "" {
		h.Set("Content-Type", t)
		h.Set("Content-Disposition", "inline"+strings.TrimPrefix(descargaDisposition(f.Name), "attachment"))
	} else {
		h.Set("Content-Type", "application/octet-stream")
		h.Set("Content-Disposition", descargaDisposition(f.Name))
	}
	h.Set("Content-Length", strconv.Itoa(len(data)))
	// Ni cachés compartidas ni copia en el navegador: el permiso se mira cada vez.
	h.Set("Cache-Control", "private, no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	_, _ = w.Write(data)
}

// pedidoLeft prepara lo dejado en un pedido para pintarlo. Quien llama ya comprobó que se puede ver el proyecto.
func (s *Server) pedidoLeft(ctx context.Context, p conv.Project, files []issues.LeftFile) ([]vrevision.PedidoDejado, error) {
	out := make([]vrevision.PedidoDejado, 0, len(files))
	// Las notas que caben se leen a la vez (db.Juntas): las idas a la base no crecen con los archivos.
	data, failed, asked := make([][]byte, len(files)), make([]error, len(files)), make([]bool, len(files))
	var reads []func(context.Context) error
	fits := int64(leftRenderBytes)
	for i, f := range files {
		if f.Kind() == issues.LeftMarkdown && f.Bytes <= fits {
			fits, asked[i] = fits-f.Bytes, true
			reads = append(reads, func(ctx context.Context) error {
				_, data[i], failed[i] = s.issues.LeftShown(ctx, p, f.ID, 0)
				return nil
			})
		}
	}
	if err := db.Juntas(ctx, reads...); err != nil {
		return nil, err
	}
	budget := int64(leftRenderBytes)
	for i, f := range files {
		url := p.Base() + "/pedido-archivo/" + f.ID.String()
		v := vrevision.PedidoDejado{Nombre: f.Name, Dato: vbase.HumanSize(ctx, f.Bytes), Bajar: url,
			Enlace: strings.TrimRight(s.cfg.BaseURL, "/") + url}
		switch {
		case f.Kind() == issues.LeftImage:
			v.Imagen, v.Dato = url, textos.PedidoCaptura.T(ctx)+" · "+v.Dato
		case f.Kind() == issues.LeftMarkdown && f.Bytes <= budget && asked[i]:
			if errors.Is(failed[i], issues.ErrNotFound) { // lo quitaron mientras se leía
				continue
			}
			if failed[i] != nil {
				return nil, failed[i]
			}
			budget -= int64(len(data[i]))
			if utf8.Valid(data[i]) {
				if html, err := md.Render(ctx, data[i]); err == nil || errors.Is(err, md.ErrBusy) { // sin hueco llega en texto plano
					v.Texto = templ.Raw(html)
				}
			}
		}
		out = append(out, v)
	}
	return out, nil
}
