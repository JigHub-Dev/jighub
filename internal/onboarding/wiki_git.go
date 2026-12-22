package onboarding

// La wiki de un repositorio de GitHub o GitLab es otro repositorio de git (`<repo>.wiki.git`). Aquí se trae y se leen sus
// páginas; qué se hace con ellas lo decide quien migra (internal/migrate). Va por el mismo camino que el clon del código:
// netguard, el token solo en el entorno de git y el usuario aislado.

import (
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

// ErrNoWiki es que el repositorio no tiene wiki, o la tiene sin ninguna página.
var ErrNoWiki = errors.New("el repositorio no tiene wiki")

// WikiFile es un archivo de la wiki. Body es nil si no se leyó: no es Markdown (esos se piden con Wiki.Read) o es demasiado
// grande.
type WikiFile struct {
	Path string
	Size int64
	Body []byte
}

// Wiki es la wiki ya traída. Quien la pide la cierra (Close) cuando termine de leer.
type Wiki struct {
	Files []WikiFile
	// Read trae los bytes de Files[i] desde el clon, de uno en uno: así las imágenes no están todas a la vez en memoria.
	Read  func(ctx context.Context, i int) ([]byte, error)
	Close func()
}

const (
	wikiDirPrefix  = "wiki-"
	wikiCloneBytes = 200 << 20
	wikiFiles      = 2000
	wikiPageBytes  = 260 << 10 // una página de jighub admite 256 KiB; el resto es la cabecera que se le quita
	wikiTotalBytes = 20 << 20
	wikiReadBytes  = 8 << 20 // lo más que se lee de un archivo pedido aparte
)

// IsMarkdown dice si el archivo de una wiki es una página que jighub sabe pintar.
func IsMarkdown(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".md", ".markdown", ".mdown", ".mkdn":
		return true
	}
	return false
}

// FetchWiki clona la wiki de raw (la dirección https de `<repo>.wiki.git`) en una carpeta temporal y lee sus páginas; el resto
// se lee a petición, y la carpeta se borra al cerrar. token puede ir vacío.
func (s *Service) FetchWiki(ctx context.Context, raw, token string) (*Wiki, error) {
	if err := s.gitImport(); err != nil {
		return nil, err
	}
	u, err := s.Policy.Check(ctx, raw)
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(s.WorkDir, "importaciones", wikiDirPrefix+uuid.NewString(), "repo.git")
	drop := func() { _ = os.RemoveAll(filepath.Dir(dir)) }
	kept := false
	defer func() {
		if !kept {
			drop()
		}
	}()
	limit := int64(wikiCloneBytes)
	if s.MaxRepoBytes > 0 && s.MaxRepoBytes < limit {
		limit = s.MaxRepoBytes
	}
	err = Clone(ctx, CloneOpts{URL: u, Dir: dir, Token: token, AllowHTTP: s.Policy.AllowHTTP, AllowPrivate: s.Policy.AllowPrivate,
		MaxBytes: limit, Timeout: 10 * time.Minute})
	var f *Failure
	if errors.As(err, &f) && (f.Code == CodeNotFound || f.Code == CodeEmpty || f.Code == CodeAuth && token == "") {
		return nil, ErrNoWiki // sin token, GitHub pide credenciales también para lo que no existe
	}
	if err != nil {
		return nil, err
	}
	if _, err := gitOut(ctx, dir, "rev-parse", "-q", "--verify", "HEAD^{commit}"); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, ErrNoWiki
	}
	type entry struct {
		sha  string
		file WikiFile
	}
	var entries []entry
	err = gitStream(ctx, dir, 0, func(rec string) error {
		meta, name, ok := strings.Cut(rec, "\t")
		f := strings.Fields(meta)
		if !ok || len(f) != 4 || f[1] != "blob" || f[0] != "100644" && f[0] != "100755" {
			return nil // enlaces simbólicos y submódulos no son páginas
		}
		if len(entries) >= wikiFiles {
			return tooComplex()
		}
		size, _ := strconv.ParseInt(f[3], 10, 64)
		entries = append(entries, entry{sha: f[2], file: WikiFile{Path: name, Size: size}})
		return nil
	}, "ls-tree", "-r", "-l", "-z", "HEAD")
	if err != nil {
		return nil, err
	}
	out := make([]WikiFile, 0, len(entries))
	shas := make([]string, 0, len(entries))
	total := int64(0)
	for _, e := range entries {
		w := e.file
		if IsMarkdown(w.Path) && w.Size <= wikiPageBytes && total+w.Size <= wikiTotalBytes {
			if w.Body, err = gitOut(ctx, dir, "cat-file", "blob", e.sha); err != nil {
				return nil, err
			}
			total += w.Size
		}
		out = append(out, w)
		shas = append(shas, e.sha)
	}
	if len(out) == 0 {
		return nil, ErrNoWiki
	}
	kept = true
	read := func(ctx context.Context, i int) ([]byte, error) {
		if i < 0 || i >= len(out) || out[i].Size > wikiReadBytes {
			return nil, errors.New("ese archivo de la wiki no se lee")
		}
		return gitOut(ctx, dir, "cat-file", "blob", shas[i]) // por su huella: la ruta que traiga no toca el disco
	}
	return &Wiki{Files: out, Read: read, Close: drop}, nil
}
