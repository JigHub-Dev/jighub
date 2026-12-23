package main

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/jigd"
)

// plazoEspacio acota cada medición del informe de soporte: con muchos archivos o proyectos se queda en parcial y lo dice.
const plazoEspacio = 10 * time.Second

// tablasVistas son las tablas de la base que enseña el informe.
const tablasVistas = 8

// diagnosticoEspacio dice qué ocupa sitio: cada carpeta de primer nivel de la carpeta de datos, las tablas más grandes y lo que
// jig guarda sumando todos los proyectos. Sin nombres de proyectos.
func diagnosticoEspacio(ctx context.Context, w io.Writer, dir string, pool *pgxpool.Pool, jd *jigd.Client) {
	fmt.Fprintln(w, "\n== Qué ocupa sitio")
	carpetas(ctx, w, dir)
	if pool != nil {
		tablas(ctx, w, pool)
	}
	if jd != nil {
		enJig(ctx, w, jd)
	}
}

func megas(n int64) string { return fmt.Sprintf("%.1f MB", float64(n)/(1<<20)) }

// carpetas suma los archivos de cada entrada de dir; lo que hay suelto en ella va junto.
func carpetas(ctx context.Context, w io.Writer, dir string) {
	ctx, cancel := context.WithTimeout(ctx, plazoEspacio)
	defer cancel()
	entradas, err := os.ReadDir(dir)
	if err != nil {
		fmt.Fprintf(w, "Carpeta de datos: no se pudo leer: %v\n", err)
		return
	}
	var sueltos int64
	for _, e := range entradas {
		if !e.IsDir() {
			if info, err := e.Info(); err == nil && info.Mode().IsRegular() {
				sueltos += info.Size()
			}
			continue
		}
		var total int64
		parcial := ""
		if err := filepath.WalkDir(filepath.Join(dir, e.Name()), func(_ string, d fs.DirEntry, err error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				parcial = " (parcial: hay algo que no se deja leer)"
				return nil
			}
			if d.Type().IsRegular() {
				if info, err := d.Info(); err == nil {
					total += info.Size()
				}
			}
			return nil
		}); err != nil {
			parcial = " (parcial: no dio tiempo)"
		}
		fmt.Fprintf(w, "Carpeta de datos, %s: %s%s\n", e.Name(), megas(total), parcial)
	}
	fmt.Fprintf(w, "Carpeta de datos, archivos sueltos: %s\n", megas(sueltos))
}

func tablas(ctx context.Context, w io.Writer, pool *pgxpool.Pool) {
	ctx, cancel := context.WithTimeout(ctx, plazoEspacio)
	defer cancel()
	rows, err := pool.Query(ctx, `SELECT c.relname, pg_total_relation_size(c.oid) FROM pg_class c
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE c.relkind IN ('r', 'm') AND n.nspname = current_schema() ORDER BY 2 DESC LIMIT $1`, tablasVistas)
	var nombre string
	var bytes int64
	if err == nil {
		_, err = pgx.ForEachRow(rows, []any{&nombre, &bytes}, func() error {
			fmt.Fprintf(w, "Base de datos, tabla %s: %s\n", nombre, megas(bytes))
			return nil
		})
	}
	if err != nil {
		fmt.Fprintf(w, "Tablas de la base: no se pudo mirar: %v\n", err)
	}
}

func enJig(ctx context.Context, w io.Writer, jd *jigd.Client) {
	ctx, cancel := context.WithTimeout(ctx, plazoEspacio)
	defer cancel()
	nombres, err := jd.Projects(ctx)
	if err != nil {
		fmt.Fprintf(w, "Almacén de jig: no se pudo preguntar: %v\n", err)
		return
	}
	var ocupado, recuperable int64
	medidos := 0
	for _, n := range nombres {
		u, err := jd.Usage(ctx, n) // su error puede nombrar el proyecto: no se escribe
		if ctx.Err() != nil {
			break
		}
		if err != nil {
			continue
		}
		medidos++
		ocupado += u.Bytes
		recuperable += u.RecoverableBytes
	}
	fmt.Fprintf(w, "Almacén de jig: %s en %d de %d proyectos medidos, %s recuperables (jig los limpia solo con la máquina tranquila)\n",
		megas(ocupado), medidos, len(nombres), megas(recuperable))
}
