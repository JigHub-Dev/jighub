package web

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"io/fs"

	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// La vista de un .zip o un .tar(.gz) enseña qué lleva dentro: nombres y tamaños (docs/diseno/TIPOS-DE-ARCHIVO.md). No se saca
// ni se abre ningún archivo de dentro. El comprimido es de cualquiera: se lee hasta maxArchiveBytes, un .tar.gz se descomprime
// hasta maxArchiveUnpacked y se enseñan maxArchiveEntries entradas.

var errNotArchive = errors.New("no es un comprimido que se pueda leer") // idioma: no

func listArchive(ctx context.Context, format string, data []byte) (*vbase.ArchiveVM, error) {
	out := &vbase.ArchiveVM{}
	if format == "zip" {
		z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil && !errors.Is(err, zip.ErrInsecurePath) || z == nil {
			return nil, errNotArchive
		}
		for _, f := range z.File {
			mode := f.Mode()
			if !out.Add(f.Name, int64(min(f.UncompressedSize64, 1<<62)), mode.IsDir(), mode&fs.ModeSymlink != 0) {
				break
			}
		}
		return out, nil
	}
	var in io.Reader = bytes.NewReader(data)
	if format == "targz" {
		gz, err := gzip.NewReader(in)
		if err != nil {
			return nil, errNotArchive
		}
		defer func() { _ = gz.Close() }()
		in = gz
	}
	limited := &io.LimitedReader{R: in, N: vbase.MaxArchiveUnpacked}
	t := tar.NewReader(limited)
	for {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		h, err := t.Next()
		if errors.Is(err, io.EOF) && limited.N > 0 {
			return out, nil
		}
		if err != nil && !errors.Is(err, tar.ErrInsecurePath) || h == nil {
			if len(out.Entries) == 0 {
				return nil, errNotArchive
			}
			out.Cut = true // se acabó el tope o el archivo está roto a partir de aquí
			return out, nil
		}
		if h.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		if !out.Add(h.Name, h.Size, h.Typeflag == tar.TypeDir, h.Typeflag == tar.TypeSymlink || h.Typeflag == tar.TypeLink) {
			return out, nil
		}
	}
}

func (s *Server) visorArchive(ctx context.Context, vm *vbase.FileVM, p store.Project, rel, format string) bool {
	if vm.Info.Size > vbase.MaxArchiveBytes {
		return false // se queda en la vista de binario, con su descarga
	}
	list, err := memo(s.cache, "comprimido:"+s.llave(ctx, p)+":"+format+":"+vm.Info.Hash, forever, func() (*vbase.ArchiveVM, error) {
		data, _, err := s.jd.ReadFile(ctx, p.JigdProject, vm.Ref.Tx, rel, vbase.MaxArchiveBytes)
		if err != nil {
			return nil, err
		}
		return listArchive(ctx, format, data)
	})
	if err != nil {
		return false
	}
	vm.Kind, vm.BState = vbase.KindArchive, vbase.BlameNone
	vm.V.Archive = list
	vm.V.Meta = vbase.PluralIn(ctx, len(list.Entries), textos.CodigoVerEntrada, textos.CodigoVerEntradas) + " · " + idioma.Tamano(ctx, vm.Size)
	s.fillAuthor(ctx, vm, p)
	return true
}
