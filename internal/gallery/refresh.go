package gallery

import (
	"context"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

const (
	// refreshEvery es lo más que dura una fila sin recalcular: la puntuación decae con el tiempo aunque nadie entre nada.
	refreshEvery = time.Hour
	// maxReadmeBytes es lo que se lee de un README (lo mismo que pinta la portada del proyecto).
	maxReadmeBytes = 512 << 10
)

// readmeNames son los README de la raíz que se miran, en orden de preferencia (sin distinguir mayúsculas).
var readmeNames = []string{"readme.md", "readme.markdown", "readme"}

// Cards da la puntuación de un proyecto; lo cumple *community.Service.
type Cards interface {
	CardsOf(ctx context.Context, ids []uuid.UUID) ([]community.Card, error)
}

// Refresh pone al día la fila de project_gallery de un proyecto cuando su índice de rutas avanzó o la fila tiene más de una
// hora, y devuelve si la escribió. Un proyecto sin índice también tiene fila (hundida). La frase y la imagen solo se releen
// cuando avanza el índice; si jigd falla al leerlas, se conservan las anteriores con su @N, el resto se actualiza igual y el
// error se devuelve: la próxima vuelta lo reintenta.
func Refresh(ctx context.Context, q store.Querier, cards Cards, jd *jigd.Client, p store.Project) (bool, error) {
	var tip int64
	state, err := q.GetIndexState(ctx, p.ID)
	switch {
	case err == nil:
		tip = state.TouchTip
	case !errors.Is(err, pgx.ErrNoRows):
		return false, err
	}
	old, err := q.GetProjectGallery(ctx, p.ID)
	have := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return false, err
	}
	if have && old.Tip == tip && time.Since(old.ComputedAt.Time) < refreshEvery {
		return false, nil
	}

	row := store.UpsertProjectGalleryParams{ProjectID: p.ID, Summary: old.Summary, Image: old.Image, Tip: old.Tip}
	var readErr error
	if !have || old.Tip != tip {
		summary, img, err := read(ctx, jd, p, tip)
		if err != nil {
			readErr = err
		} else {
			row.Summary, row.Image, row.Tip = summary, img, tip
		}
	}

	// Primero las cifras guardadas: la tarjeta de abajo y las de las visitas salen de ellas.
	if err := q.RefreshProjectFigures(ctx, p.ID); err != nil {
		return false, err
	}
	cs, err := cards.CardsOf(ctx, []uuid.UUID{p.ID})
	if err != nil {
		return false, err
	}
	if len(cs) != 1 {
		return false, nil // borrado mientras tanto
	}
	row.Score = cs[0].Rank
	last, err := q.LastLand(ctx, p.ID)
	switch {
	case err == nil:
		row.ChangedAt = last
	case errors.Is(err, pgx.ErrNoRows):
		row.ChangedAt = pgtype.Timestamptz{}
	default:
		return false, err
	}
	row.Sunk = !row.ChangedAt.Valid || (cs[0].LastRunOK != nil && !*cs[0].LastRunOK)
	if err := q.UpsertProjectGallery(ctx, row); err != nil {
		return false, err
	}
	return true, readErr
}

// read saca la frase y la imagen del README de la raíz en @tip. Lista en jig solo las carpetas que necesita (la raíz y las de
// las imágenes): sacar los archivos vivos del índice de rutas obliga a leer toda la historia del proyecto.
func read(ctx context.Context, jd *jigd.Client, p store.Project, tip int64) (summary, img string, err error) {
	if tip == 0 {
		return "", "", nil
	}
	listed := map[string]map[string]int64{} // carpeta -> tamaño de cada archivo suyo
	list := func(dir string) (map[string]int64, error) {
		if files, ok := listed[dir]; ok {
			return files, nil
		}
		tree, err := jd.Tree(ctx, p.JigdProject, uint64(tip), dir)
		if err != nil {
			return nil, err
		}
		files := map[string]int64{}
		for _, e := range tree.Entries {
			if e.Kind != "dir" {
				files[e.Name] = e.Size
			}
		}
		listed[dir] = files
		return files, nil
	}
	top, err := list("")
	if err != nil {
		return "", "", fmt.Errorf("listando la raíz: %w", err) // idioma: no
	}
	root := map[string]string{}
	for file := range top {
		// Con dos que solo cambian en mayúsculas gana siempre el mismo.
		if low := strings.ToLower(file); root[low] == "" || file > root[low] {
			root[low] = file
		}
	}
	var name string
	for _, n := range readmeNames {
		if name = root[n]; name != "" {
			break
		}
	}
	if name == "" || top[name] > maxReadmeBytes {
		return "", "", nil
	}
	src, _, err := jd.ReadFile(ctx, p.JigdProject, uint64(tip), name, maxReadmeBytes)
	if err != nil {
		if jigd.IsNotFound(err) || jigd.IsUnsupportedFile(err) { // un README que es un enlace no tiene portada
			return "", "", nil
		}
		return "", "", fmt.Errorf("leyendo %s: %w", name, err)
	}
	var failed error
	// El README cuenta contra el dueño del proyecto: el de una organización no acapara el pintor por hacerse de fondo.
	owner := authz.WithActor(ctx, func() authz.Actor { return authz.Actor{ID: p.OrgID} })
	summary, img, err = FromReadme(owner, "", src, func(file string) ([]byte, error) {
		dir := path.Dir(file)
		if dir == "." {
			dir = ""
		}
		files, err := list(dir)
		if err != nil {
			if !noFolder(err) {
				failed = fmt.Errorf("listando %s: %w", dir, err)
			}
			return nil, err
		}
		size, ok := files[path.Base(file)]
		if !ok || size > MaxImageBytes {
			return nil, errors.New("no sirve de portada") // idioma: no
		}
		b, _, err := jd.ReadFile(ctx, p.JigdProject, uint64(tip), file, MaxImageBytes)
		if err != nil && !jigd.IsNotFound(err) && !jigd.IsUnsupportedFile(err) {
			failed = fmt.Errorf("leyendo %s: %w", file, err)
		}
		return b, err
	})
	if err != nil {
		return "", "", fmt.Errorf("analizando %s: %w", name, err)
	}
	return summary, img, failed
}

// noFolder dice si `tree` falló porque la ruta no es una carpeta de ese @N.
func noFolder(err error) bool {
	var e *jigd.Error
	return errors.As(err, &e) && (e.Code == "NotFound" || e.Code == "InvalidArgument")
}
