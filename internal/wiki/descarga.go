package wiki

// La wiki entera en un zip, para quien la lee: cada página como `<dirección>.md`, con su título en el comentario de la
// entrada, y las imágenes y los archivos en la misma ruta relativa que usan las páginas; la entrada de un archivo lleva en su
// comentario el nombre de descarga, que es como se sabe al traerlo que no es una imagen. Lo oculto por moderación no va,
// tampoco para quien modera. El zip se puede volver a traer (internal/migrate/wiki_zip.go).

import (
	"archive/zip"
	"context"
	"errors"
	"io"
	"strconv"
	"strings"
	"time"

	"jighub/internal/store"
)

// ZipMark es el comentario del zip que baja jighub: al traerlo, sus enlaces no se reescriben.
const ZipMark = "jighub-wiki"

// zipImages es cuánto pesan como mucho las imágenes de un zip (el mismo tope que en la exportación del proyecto).
const zipImages = 100 << 20

// Archive es lo que va a llevar un zip: se prepara antes de contestar, para que un rechazo salga como tal.
type Archive struct {
	s      *Service
	p      store.Project
	who    Who
	pages  []Item
	images []Image
}

// Archive comprueba que who lee la wiki y lista lo que se lleva.
func (s *Service) Archive(ctx context.Context, p store.Project, who Who) (*Archive, error) {
	pages, err := s.List(ctx, p, who)
	if err != nil {
		return nil, err
	}
	images, err := s.Images(ctx, p, who)
	if err != nil {
		return nil, err
	}
	return &Archive{s: s, p: p, who: who, pages: pages, images: images}, nil
}

// Write escribe el zip en w. Si algo falla a medias, se queda sin índice y ningún programa lo da por bueno.
func (a *Archive) Write(ctx context.Context, w io.Writer) error {
	zw := zip.NewWriter(w)
	if err := zw.SetComment(ZipMark); err != nil {
		return err
	}
	add := func(name, comment string, method uint16, mod time.Time, data []byte) error {
		f, err := zw.CreateHeader(&zip.FileHeader{Name: name, Comment: comment, Method: method, Modified: mod})
		if err != nil {
			return err
		}
		_, err = f.Write(data)
		return err
	}
	for _, item := range a.pages {
		// La dirección decide el nombre del archivo: nada que salga de la carpeta.
		if item.Hidden || item.Slug == "" || strings.HasPrefix(item.Slug, ".") || strings.ContainsAny(item.Slug, `/\:`) {
			continue
		}
		page, _, err := a.s.Get(ctx, a.p, a.who, item.Slug)
		if errors.Is(err, ErrNotFound) || err == nil && (page.Hidden || page.Slug == "") {
			continue // cambió mientras tanto
		}
		if err != nil {
			return err
		}
		if err := add(page.Slug+".md", page.Title, zip.Deflate, page.UpdatedAt, []byte(page.Body)); err != nil {
			return err
		}
	}
	used, left := int64(0), 0
	for _, img := range a.images {
		if used+int64(img.Bytes) > zipImages {
			left++
			continue
		}
		_, data, err := a.s.Image(ctx, a.p, a.who, img.ID)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		used += int64(len(data))
		name := ""
		if img.IsFile() {
			if name = a.s.fileName(ctx, a.p, img.ID); name == "" {
				name = "archivo"
			}
		}
		if err := add(ImagePath(img.ID), name, zip.Store, img.At, data); err != nil {
			return err
		}
	}
	if left > 0 {
		if err := add("FALTAN-IMAGENES.txt", "", zip.Deflate, time.Now(), []byte("Entre todo pasan de 100 MiB. Imágenes y archivos que no van: "+strconv.Itoa(left)+".\n")); err != nil {
			return err
		}
	}
	return zw.Close()
}
