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
	"path"
	"strings"

	"jighub/internal/md"
	"jighub/internal/store"
)

// La vista de un .zip o un .tar(.gz) enseña qué lleva dentro: nombres y tamaños (docs/diseno/TIPOS-DE-ARCHIVO.md). No se saca
// ni se abre ningún archivo de dentro. El comprimido es de cualquiera: se lee hasta maxArchiveBytes, un .tar.gz se descomprime
// hasta maxArchiveUnpacked y se enseñan maxArchiveEntries entradas.

// KindArchive es un comprimido del que se enseña el contenido.
const KindArchive FileKind = "comprimido"

const (
	maxArchiveBytes    = 8 << 20
	maxArchiveUnpacked = 64 << 20
	maxArchiveEntries  = 2000
	maxEntryRunes      = 300
)

// ArchiveEntry es una entrada del comprimido.
type ArchiveEntry struct {
	Name      string // HTML seguro: escapado y con lo que no se ve marcado
	Size      int64  // sin comprimir, según el propio archivo
	Dir, Link bool
}

// ArchiveVM es el contenido de un comprimido.
type ArchiveVM struct {
	Entries []ArchiveEntry
	Cut     bool // hay más de lo que se enseña
}

var errNotArchive = errors.New("no es un comprimido que se pueda leer")

// archiveFormat es «zip», «tar», «targz» o «» según el nombre.
func archiveFormat(rel string) string {
	name := strings.ToLower(path.Base(rel))
	switch {
	case strings.HasSuffix(name, ".tar.gz"), strings.HasSuffix(name, ".tgz"), strings.HasSuffix(name, ".crate"):
		return "targz"
	case strings.HasSuffix(name, ".tar"):
		return "tar"
	}
	switch path.Ext(name) {
	case ".zip", ".jar", ".war", ".whl", ".nupkg", ".vsix":
		return "zip"
	}
	return ""
}

func (a *ArchiveVM) add(name string, size int64, dir, link bool) bool {
	if len(a.Entries) >= maxArchiveEntries {
		a.Cut = true
		return false
	}
	if r := []rune(name); len(r) > maxEntryRunes {
		name = string(r[:maxEntryRunes]) + "…"
	}
	a.Entries = append(a.Entries, ArchiveEntry{Name: md.MarkHidden(strings.ToValidUTF8(name, "\uFFFD")), Size: max(size, 0), Dir: dir, Link: link})
	return true
}

func listArchive(ctx context.Context, format string, data []byte) (*ArchiveVM, error) {
	out := &ArchiveVM{}
	if format == "zip" {
		z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil && !errors.Is(err, zip.ErrInsecurePath) || z == nil {
			return nil, errNotArchive
		}
		for _, f := range z.File {
			mode := f.Mode()
			if !out.add(f.Name, int64(min(f.UncompressedSize64, 1<<62)), mode.IsDir(), mode&fs.ModeSymlink != 0) {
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
	limited := &io.LimitedReader{R: in, N: maxArchiveUnpacked}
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
		if !out.add(h.Name, h.Size, h.Typeflag == tar.TypeDir, h.Typeflag == tar.TypeSymlink || h.Typeflag == tar.TypeLink) {
			return out, nil
		}
	}
}

func (s *Server) visorArchive(ctx context.Context, vm *FileVM, p store.Project, rel, format string) bool {
	if vm.Info.Size > maxArchiveBytes {
		return false // se queda en la vista de binario, con su descarga
	}
	list, err := memo(s.cache, "comprimido:"+jigKey(p)+":"+format+":"+vm.Info.Hash, forever, func() (*ArchiveVM, error) {
		data, _, err := s.jd.ReadFile(ctx, p.JigdProject, vm.Ref.Tx, rel, maxArchiveBytes)
		if err != nil {
			return nil, err
		}
		return listArchive(ctx, format, data)
	})
	if err != nil {
		return false
	}
	vm.Kind, vm.BState = KindArchive, BlameNone
	vm.V.Archive = list
	vm.V.Meta = pluralMiles(len(list.Entries), "entrada", "entradas") + " · " + humanSize(vm.Size)
	s.fillAuthor(ctx, vm, p)
	return true
}
