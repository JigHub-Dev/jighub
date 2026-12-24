package index

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"jighub/internal/community"
	"jighub/internal/jigd"
	"jighub/internal/licencia"
	"jighub/internal/store"
	"jighub/internal/tapado"
)

// Valores de Facets.License que no son un identificador SPDX.
const (
	LicenseNone  = ""                     // sin archivo de licencia en la raíz, o vacío
	LicenseOther = community.LicenseOther // hay texto, pero no es una licencia conocida tal cual (parecida con cambios, o propia)
)

const (
	// minLanguagePct es el peso mínimo, en % de bytes del tronco, para que un lenguaje cuente en el filtro. Evita que un script
	// suelto de Python haga «de Python» a un proyecto de Go.
	minLanguagePct = 10.0
	// facetsEvery es lo mínimo que pasa entre dos cálculos de un proyecto cuyo índice avanza sin parar.
	facetsEvery = 10 * time.Minute
	// maxLicenseBytes es lo que se lee de un archivo de licencia.
	maxLicenseBytes = 256 << 10
)

// Facets son los datos derivados de un proyecto que filtra Explorar.
type Facets struct {
	Languages []string
	License   string
}

// ComputeFacets saca las facetas de la lista de archivos del tronco y de cómo leer el de licencia. Es la parte pura de
// RefreshFacets: sin base ni jigd. `read` recibe el nombre del archivo de licencia de la raíz.
//
// El lenguaje es el de community.LanguagesOf (el mismo cálculo de la barra de la portada), quedándose con los que pesan
// al menos minLanguagePct. La licencia usa el mismo detector que el panel «Acerca de»: solo un parecido exacto da el
// identificador SPDX; «parecida a MIT» o «personalizada» se agrupan en LicenseOther, para que filtrar por MIT no traiga
// proyectos que cambiaron el texto.
func ComputeFacets(files []community.FileSize, read func(name string) ([]byte, error)) (Facets, error) {
	var f Facets
	for _, l := range community.LanguagesOf(files) {
		if l.Pct >= minLanguagePct {
			f.Languages = append(f.Languages, l.Name)
		}
	}
	var root []string
	for _, file := range files {
		if !strings.Contains(file.Path, "/") {
			root = append(root, file.Path)
		}
	}
	name, ok := licencia.ElegirArchivo(root)
	if !ok {
		return f, nil
	}
	for _, file := range files {
		if file.Path == name && file.Size > maxLicenseBytes { // leerlo fallaría en cada vuelta y las facetas no se guardarían nunca
			f.License = LicenseOther
			return f, nil
		}
	}
	b, err := read(name)
	if jigd.IsUnsupportedFile(err) { // una licencia que es un enlace no se sigue
		f.License = LicenseOther
		return f, nil
	}
	if err != nil {
		return f, fmt.Errorf("leyendo %s: %w", name, err)
	}
	switch r := licencia.Detectar(b); r.Nivel {
	case licencia.Exacta:
		f.License = r.SPDX
	case licencia.Vacia:
		f.License = LicenseNone
	default:
		f.License = LicenseOther
	}
	return f, nil
}

// RefreshFacets pone al día las facetas de un proyecto cuando su índice de rutas avanzó (y no antes de facetsEvery desde el
// último cálculo). Devuelve si calculó. Si no se puede leer el archivo de licencia, no escribe nada y devuelve el error: se
// reintenta en la próxima vuelta, sin dejar una licencia a medias.
func RefreshFacets(ctx context.Context, q store.Querier, jd *jigd.Client, project store.Project) (bool, error) {
	ctx = tapado.ComoSistema(ctx) // lo que se guarda es de todos; se tapa al enseñarlo
	state, err := q.GetIndexState(ctx, project.ID)
	if err != nil {
		return false, nil // aún sin índice: no hay nada que calcular
	}
	if state.TouchTip == 0 {
		return false, nil
	}
	old, err := q.GetProjectFacets(ctx, project.ID)
	switch {
	case err == nil:
		if old.Tip == state.TouchTip || time.Since(old.ComputedAt.Time) < facetsEvery {
			return false, nil
		}
	case !errors.Is(err, pgx.ErrNoRows):
		return false, err
	}
	rows, err := q.FacetFiles(ctx, project.ID)
	if err != nil {
		return false, err
	}
	files := make([]community.FileSize, len(rows))
	for i, r := range rows {
		files[i] = community.FileSize{Path: r.Path, Size: r.Size}
	}
	f, err := ComputeFacets(files, func(name string) ([]byte, error) {
		b, _, err := jd.ReadFile(ctx, project.JigdProject, uint64(state.TouchTip), name, maxLicenseBytes)
		return b, err
	})
	if err != nil {
		return false, err
	}
	if f.Languages == nil {
		f.Languages = []string{}
	}
	return true, q.UpsertProjectFacets(ctx, store.UpsertProjectFacetsParams{ProjectID: project.ID, Tip: state.TouchTip, Languages: f.Languages, License: f.License})
}
