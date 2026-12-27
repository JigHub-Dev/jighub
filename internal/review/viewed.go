package review

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// ErrBadPath es una ruta vacía o desmesurada: no puede ser un archivo del cambio.
var ErrBadPath = idioma.NuevoError(textos.ProyectoBaseBRutaNoEsDelCambio)

// FileDiff es lo que identifica el diff de un archivo para el hash: nada más que el contenido que la persona ve.
type FileDiff struct {
	Op, Path, OldPath, Note string
	Added, Removed          int
	Binary                  bool
	Diff                    string
}

// DiffHash resume el diff de un archivo (32 caracteres hexadecimales). Es lo que se guarda con «visto»: si el diff cambia, lo
// visto deja de valer; si es el mismo (un @N inmutable, o el mismo archivo en un rango), vale.
func DiffHash(f FileDiff) string {
	h := sha256.New()
	for _, s := range []string{f.Op, f.Path, f.OldPath, f.Note, strconv.Itoa(f.Added), strconv.Itoa(f.Removed), strconv.FormatBool(f.Binary), f.Diff} {
		h.Write([]byte(strconv.Itoa(len(s))))
		h.Write([]byte{':'})
		h.Write([]byte(s))
	}
	return hex.EncodeToString(h.Sum(nil)[:16])
}

// Viewed devuelve lo que una persona marcó como visto en un @N: ruta → hash del diff que vio. Quien llama compara el hash
// con el actual; el servicio no sabe qué diff hay hoy.
func (s *Service) Viewed(ctx context.Context, p conv.Project, user uuid.UUID, tx uint64) (map[string]string, error) {
	rows, err := s.q.ListFileViews(ctx, store.ListFileViewsParams{UserID: user, ProjectID: p.ID, Tx: int64(tx)})
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(rows))
	for _, r := range rows {
		out[r.Path] = r.DiffHash
	}
	return out, nil
}

// SetViewed marca o desmarca un archivo como visto por esa persona. hash es el del diff actual del archivo (DiffHash).
func (s *Service) SetViewed(ctx context.Context, p conv.Project, user uuid.UUID, tx uint64, path, hash string, seen bool) error {
	if path == "" || len(path) > 4096 || strings.ContainsRune(path, 0) {
		return ErrBadPath
	}
	if !seen {
		return s.q.DeleteFileView(ctx, store.DeleteFileViewParams{UserID: user, ProjectID: p.ID, Tx: int64(tx), Path: path})
	}
	return s.q.UpsertFileView(ctx, store.UpsertFileViewParams{UserID: user, ProjectID: p.ID, Tx: int64(tx), Path: path, DiffHash: hash})
}

// ViewedCount cuenta los archivos que esa persona marcó en un @N (para la pestaña, sin pedir el diff). No compara hashes: en
// un @N inmutable siempre coinciden.
func (s *Service) ViewedCount(ctx context.Context, p conv.Project, user uuid.UUID, tx uint64) (int, error) {
	n, err := s.q.CountFileViews(ctx, store.CountFileViewsParams{UserID: user, ProjectID: p.ID, Tx: int64(tx)})
	return int(n), err
}
