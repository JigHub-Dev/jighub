package integridad

// Lo que sobra: archivos en la carpeta de datos que ninguna fila nombra y proyectos en jig que jighub no conoce. Restos de un
// borrado o de una subida cortada, o de otro uso del mismo jigd. Son solo avisos: no se ha perdido nada y no se borra nada.

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/textos"
)

// Grupos de lo que sobra.
const (
	SobraEnJig   = "jig_leftovers"
	SobraEnDisco = "disk_leftovers"
)

// Sobra es el problema de algo que está y que nada nombra.
const Sobra = "extra"

// edadSobrante: un archivo más reciente puede ser una subida a medias.
const edadSobrante = time.Hour

// carpetasNombradas son las de la carpeta de datos en las que todo archivo lo nombra una fila.
var carpetasNombradas = []string{"releases", "packages"}

const (
	clavesEnUso = `SELECT storage_key FROM release_attachments UNION SELECT storage_key FROM release_assets
		UNION SELECT storage_key FROM package_files`
	// nombresEnUso: además de los proyectos, lo que jighub está creando, importando o cerrando.
	nombresEnUso = `SELECT jigd_project FROM projects
		UNION SELECT jigd_unlinked_name FROM projects WHERE jigd_unlinked_name IS NOT NULL
		UNION SELECT jigd_project FROM project_reservations
		UNION SELECT jigd_project FROM project_import_writes
		UNION SELECT jigd_project FROM project_imports WHERE state IN ('queued', 'cloning', 'importing', 'registering')
		UNION SELECT jigd_project FROM jig_pending_closes`
)

// conjunto es la primera columna de la consulta.
func conjunto(ctx context.Context, pool *pgxpool.Pool, consulta string) (map[string]bool, error) {
	rows, err := pool.Query(ctx, consulta)
	if err != nil {
		return nil, err
	}
	todos, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	hay := make(map[string]bool, len(todos))
	for _, v := range todos {
		hay[v] = true
	}
	return hay, nil
}

func sobraEnJig(ctx context.Context, pool *pgxpool.Pool, jig Jig) Grupo {
	g := Grupo{Key: SobraEnJig, Name: textos.ProyectoBaseBIntegSobraJig.T(textos.ProyectoBaseBEnEspanol), Problems: []Problema{},
		Remedy: textos.ProyectoBaseBIntegRemedioSobraJig.T(textos.ProyectoBaseBEnEspanol)}
	// Primero jig: lo que se cree después ya tiene su reserva en la base antes de llegar a jig.
	hay, err := jig.Projects(ctx)
	if err != nil {
		fallo(ctx, &g, err, textos.ProyectoBaseBIntegSinJigd.T(textos.ProyectoBaseBEnEspanol))
		return g
	}
	conocidos, err := conjunto(ctx, pool, nombresEnUso)
	if err != nil {
		fallo(ctx, &g, err, textos.ProyectoBaseBIntegSinProyectos.T(textos.ProyectoBaseBEnEspanol))
		return g
	}
	for _, n := range hay {
		g.Total++
		if conocidos[n] {
			g.Good++
			continue
		}
		g.anota(Problema{Problem: Sobra, Donde: n}, false)
	}
	return g
}

// archivosViejos son las rutas, desde dir, de los archivos de carpetasNombradas que no cambian desde antes.
func archivosViejos(ctx context.Context, dir string, antes time.Time) ([]string, error) {
	var claves []string
	for _, carpeta := range carpetasNombradas {
		err := filepath.WalkDir(filepath.Join(dir, carpeta), func(ruta string, d fs.DirEntry, err error) error {
			switch {
			case errors.Is(err, fs.ErrNotExist):
				return nil
			case err != nil:
				return err
			case ctx.Err() != nil:
				return ctx.Err()
			}
			rel, err := filepath.Rel(dir, ruta)
			if err != nil {
				return err
			}
			if d.IsDir() {
				if rel == filepath.Join("packages", "tmp") {
					return filepath.SkipDir // subidas en curso
				}
				return nil
			}
			if !d.Type().IsRegular() {
				return nil
			}
			info, err := d.Info()
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			if info.ModTime().Before(antes) {
				claves = append(claves, rel)
			}
			return nil
		})
		if err != nil {
			return claves, err
		}
	}
	return claves, nil
}

// duenoDe es el proyecto en cuya carpeta está el archivo (releases/<proyecto>/…, packages/<proyecto>/…), o cero.
func duenoDe(clave string) uuid.UUID {
	partes := strings.Split(filepath.ToSlash(clave), "/")
	if len(partes) < 3 {
		return uuid.Nil
	}
	id, err := uuid.Parse(partes[1])
	if err != nil {
		return uuid.Nil
	}
	return id
}

// sobraEnDisco: el identificador de cada problema es el del proyecto en cuya carpeta está el archivo.
func sobraEnDisco(ctx context.Context, pool *pgxpool.Pool, dir string) Grupo {
	g := Grupo{Key: SobraEnDisco, Name: textos.ProyectoBaseBIntegSobraDisco.T(textos.ProyectoBaseBEnEspanol), Problems: []Problema{},
		Remedy: textos.ProyectoBaseBIntegRemedioSobraDisco.T(textos.ProyectoBaseBEnEspanol)}
	viejos, err := archivosViejos(ctx, dir, time.Now().Add(-edadSobrante))
	if err != nil {
		fallo(ctx, &g, err, textos.ProyectoBaseBIntegSinCarpeta.T(textos.ProyectoBaseBEnEspanol))
		return g
	}
	// Las filas se leen después de recorrer: lo subido entretanto ya las tiene.
	enUso, err := conjunto(ctx, pool, clavesEnUso)
	if err != nil {
		fallo(ctx, &g, err, textos.ProyectoBaseBIntegSinLista.T(textos.ProyectoBaseBEnEspanol))
		return g
	}
	nombradas := make(map[string]bool, len(enUso))
	for k := range enUso {
		nombradas[filepath.Clean(k)] = true
	}
	for _, clave := range viejos {
		if nombradas[clave] {
			g.Total++
			g.Good++
			continue
		}
		if _, err := os.Lstat(filepath.Join(dir, clave)); errors.Is(err, fs.ErrNotExist) {
			continue // lo borraron mientras se miraba
		}
		g.Total++
		g.anota(Problema{ID: duenoDe(clave), Problem: Sobra, Donde: clave}, false)
	}
	return g
}
