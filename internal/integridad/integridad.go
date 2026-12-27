// Package integridad comprueba que lo que la base dice que hay, está: el repositorio de cada proyecto en jig y los archivos
// de versiones y paquetes en la carpeta de datos; y avisa de lo que sobra (sobrantes.go). Solo lee. Sirve tras restaurar un respaldo, mudar la instalación o un fallo
// de disco. Lo usan «jighub admin integridad», /admin/integridad, la API, MCP y jh.
package integridad

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/rls"
	"jighub/internal/textos"
)

// Jig es lo que se le pregunta a jigd (*jigd.Client).
type Jig interface {
	Projects(ctx context.Context) ([]string, error)
	Log(ctx context.Context, project string, from, to uint64, limit int) (jigd.LogResult, error)
}

// Grupos del informe.
const (
	Proyectos = "projects"
	Adjuntos  = "release_attachments"
	Descargas = "release_archives"
	Paquetes  = "package_files"
)

// Problemas de un elemento.
const (
	Falta        = "missing"
	Tamano       = "size"
	Suma         = "checksum"
	SinComprobar = "unchecked" // no se pudo saber
	Desligado    = "unlinked"  // el proyecto ya no está unido a ninguno de jig
	EnDuda       = "in_doubt"  // jig tiene otro proyecto con su nombre y falta decidir
)

// maxProblemas acota lo que se enumera de cada grupo; las cuentas son de todo.
const maxProblemas = 50

// Problema es un elemento que no está bien.
type Problema struct {
	ID      uuid.UUID `json:"id"`
	Problem string    `json:"problem"`
	// Donde es el nombre en jig o la ruta bajo la carpeta de datos. Solo sale en la terminal del servidor.
	Donde string `json:"-"`
}

// Grupo es el recuento de una clase de cosas.
type Grupo struct {
	Key      string     `json:"key"`
	Name     string     `json:"name"`
	Total    int        `json:"total"`
	Good     int        `json:"good"`
	Bad      int        `json:"bad"`      // perdido o dañado
	Warn     int        `json:"warnings"` // conviene mirarlo, pero no se ha perdido nada
	Remedy   string     `json:"remedy,omitempty"`
	Error    string     `json:"error,omitempty"` // no se pudo revisar (entero o en parte)
	Problems []Problema `json:"problems"`
}

// Informe es el resultado.
type Informe struct {
	OK        bool    `json:"ok"`       // nada perdido ni dañado en lo revisado
	Complete  bool    `json:"complete"` // se revisó todo
	Checksums bool    `json:"checksums"`
	Groups    []Grupo `json:"groups"`
}

// Opciones de la comprobación.
type Opciones struct {
	Sumas bool // lee cada archivo entero y compara su SHA-256
}

func (g *Grupo) anota(p Problema, grave bool) {
	if grave {
		g.Bad++
	} else {
		g.Warn++
	}
	if len(g.Problems) < maxProblemas {
		g.Problems = append(g.Problems, p)
	}
}

// Revisar mira todo lo que puede antes de que venza ctx.
func Revisar(ctx context.Context, pool *pgxpool.Pool, jig Jig, dir string, o Opciones) Informe {
	ctx = rls.Maintenance(ctx, "comprobación de integridad de la instalación") // idioma: no: motivo interno de RLS
	inf := Informe{OK: true, Complete: true, Checksums: o.Sumas}
	grupos := []Grupo{proyectos(ctx, pool, jig)}
	for _, t := range tablas {
		grupos = append(grupos, archivos(ctx, pool, dir, t, o))
	}
	// Al final: si no da tiempo, que falte esto y no lo de arriba.
	grupos = append(grupos, sobraEnJig(ctx, pool, jig), sobraEnDisco(ctx, pool, dir))
	for _, g := range grupos {
		inf.OK = inf.OK && g.Bad == 0
		inf.Complete = inf.Complete && g.Error == ""
		inf.Groups = append(inf.Groups, g)
	}
	return inf
}

// fallo deja el motivo en el registro y en el informe uno sin detalles: un error de la base puede llevar datos.
func fallo(ctx context.Context, g *Grupo, err error, que string) {
	if ctx.Err() != nil {
		g.Error = textos.ProyectoBaseBIntegSinTiempo.T(textos.ProyectoBaseBEnEspanol)
		return
	}
	slog.WarnContext(ctx, "integridad: "+que, "grupo", g.Key, "error", err)
	g.Error = que + textos.ProyectoBaseBIntegEnRegistro.T(textos.ProyectoBaseBEnEspanol)
}

type proyecto struct {
	ID        uuid.UUID
	Nombre    string
	Desligado bool
	EnDuda    bool
}

func proyectos(ctx context.Context, pool *pgxpool.Pool, jig Jig) Grupo {
	g := Grupo{Key: Proyectos, Name: textos.ProyectoBaseBIntegProyectos.T(textos.ProyectoBaseBEnEspanol), Problems: []Problema{},
		Remedy: textos.ProyectoBaseBIntegRemedioProyectos.T(textos.ProyectoBaseBEnEspanol)}
	rows, err := pool.Query(ctx, `SELECT id, jigd_project, jigd_unlinked_name IS NOT NULL, jigd_doubt_ms IS NOT NULL FROM projects ORDER BY id`)
	if err != nil {
		fallo(ctx, &g, err, textos.ProyectoBaseBIntegSinProyectos.T(textos.ProyectoBaseBEnEspanol))
		return g
	}
	todos, err := pgx.CollectRows(rows, pgx.RowToStructByPos[proyecto])
	if err != nil {
		fallo(ctx, &g, err, textos.ProyectoBaseBIntegSinProyectos.T(textos.ProyectoBaseBEnEspanol))
		return g
	}
	nombres, err := jig.Projects(ctx)
	if err != nil {
		fallo(ctx, &g, err, textos.ProyectoBaseBIntegSinJigd.T(textos.ProyectoBaseBEnEspanol))
		return g
	}
	hay := make(map[string]bool, len(nombres))
	for _, n := range nombres {
		hay[n] = true
	}
	for _, p := range todos {
		problema := Problema{ID: p.ID, Donde: p.Nombre}
		grave := false
		switch {
		case p.Desligado:
			problema.Problem = Desligado
		case p.EnDuda:
			problema.Problem = EnDuda
		case hay[p.Nombre]:
		default:
			// La lista trae solo lo que jighub puede leer: antes de darlo por perdido se pregunta por él.
			_, err := jig.Log(ctx, p.Nombre, 0, 0, 1)
			if ctx.Err() != nil {
				fallo(ctx, &g, ctx.Err(), "")
				return g
			}
			switch {
			case err == nil:
			case !sigue(ctx, pool, `SELECT EXISTS (SELECT 1 FROM projects WHERE id = $1)`, p.ID):
				continue // lo borraron mientras se miraba
			case jigd.IsNotFound(err):
				problema.Problem, grave = Falta, true
			default:
				problema.Problem = SinComprobar
			}
		}
		g.Total++
		if problema.Problem == "" {
			g.Good++
			continue
		}
		g.anota(problema, grave)
	}
	return g
}

// sigue dice si la fila que se estaba mirando todavía existe; ante la duda, sí.
func sigue(ctx context.Context, pool *pgxpool.Pool, consulta string, args ...any) bool {
	var hay bool
	if err := pool.QueryRow(ctx, consulta, args...).Scan(&hay); err != nil {
		return true
	}
	return hay
}

// tabla es una clase de archivos guardados en disco.
type tabla struct {
	clave, nombre, lista, existe, remedio string
	regenerable                           bool // jighub puede volver a construirlo
}

var tablas = []tabla{
	{clave: Adjuntos, nombre: textos.ProyectoBaseBIntegAdjuntos.T(textos.ProyectoBaseBEnEspanol),
		lista:   `SELECT id, storage_key, size, sha256 FROM release_attachments ORDER BY id`,
		existe:  `SELECT EXISTS (SELECT 1 FROM release_attachments WHERE id = $1 AND storage_key = $2)`,
		remedio: textos.ProyectoBaseBIntegRemedioAdjuntos.T(textos.ProyectoBaseBEnEspanol)},
	{clave: Descargas, nombre: textos.ProyectoBaseBIntegDescargas.T(textos.ProyectoBaseBEnEspanol),
		lista:   `SELECT id, storage_key, size, sha256 FROM release_assets WHERE state = 'ready' ORDER BY id`,
		existe:  `SELECT EXISTS (SELECT 1 FROM release_assets WHERE id = $1 AND storage_key = $2 AND state = 'ready')`,
		remedio: textos.ProyectoBaseBIntegRemedioDescargas.T(textos.ProyectoBaseBEnEspanol), regenerable: true},
	{clave: Paquetes, nombre: textos.ProyectoBaseBIntegPaquetes.T(textos.ProyectoBaseBEnEspanol),
		lista:   `SELECT id, storage_key, size, sha256 FROM package_files ORDER BY id`,
		existe:  `SELECT EXISTS (SELECT 1 FROM package_files WHERE id = $1 AND storage_key = $2)`,
		remedio: textos.ProyectoBaseBIntegRemedioPaquetes.T(textos.ProyectoBaseBEnEspanol)},
}

type archivo struct {
	ID    uuid.UUID
	Clave string
	Size  int64
	Sha   string
}

func archivos(ctx context.Context, pool *pgxpool.Pool, dir string, t tabla, o Opciones) Grupo {
	g := Grupo{Key: t.clave, Name: t.nombre, Remedy: t.remedio, Problems: []Problema{}}
	rows, err := pool.Query(ctx, t.lista)
	if err != nil {
		fallo(ctx, &g, err, textos.ProyectoBaseBIntegSinLista.T(textos.ProyectoBaseBEnEspanol))
		return g
	}
	todos, err := pgx.CollectRows(rows, pgx.RowToStructByPos[archivo])
	if err != nil {
		fallo(ctx, &g, err, textos.ProyectoBaseBIntegSinLista.T(textos.ProyectoBaseBEnEspanol))
		return g
	}
	for _, a := range todos {
		if ctx.Err() != nil {
			fallo(ctx, &g, ctx.Err(), "")
			return g
		}
		problema := mirar(ctx, dir, a, o)
		if problema != "" && !sigue(ctx, pool, t.existe, a.ID, a.Clave) {
			continue // lo borraron o lo cambiaron mientras se miraba
		}
		g.Total++
		if problema == "" {
			g.Good++
			continue
		}
		g.anota(Problema{ID: a.ID, Problem: problema, Donde: a.Clave}, !t.regenerable && problema != SinComprobar)
	}
	return g
}

// mirar dice qué le pasa a un archivo, o "" si está como dice la base.
func mirar(ctx context.Context, dir string, a archivo, o Opciones) string {
	if !filepath.IsLocal(a.Clave) {
		return Falta
	}
	ruta := filepath.Join(dir, a.Clave)
	info, err := os.Stat(ruta)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return Falta
	case err != nil:
		return SinComprobar
	case !info.Mode().IsRegular() || info.Size() != a.Size:
		return Tamano
	case !o.Sumas:
		return ""
	}
	f, err := os.Open(ruta)
	if err != nil {
		return SinComprobar
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, conPlazo{ctx, f}); err != nil {
		return SinComprobar
	}
	if hex.EncodeToString(h.Sum(nil)) != a.Sha {
		return Suma
	}
	return ""
}

// conPlazo corta la lectura de un archivo grande cuando vence el plazo.
type conPlazo struct {
	ctx context.Context
	r   io.Reader
}

func (c conPlazo) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// Texto de cada problema.
var dicho = map[string]idioma.Texto{
	Falta: textos.ProyectoBaseBIntegFalta, Tamano: textos.ProyectoBaseBIntegTamano, Suma: textos.ProyectoBaseBIntegSuma,
	SinComprobar: textos.ProyectoBaseBIntegSinComprobar, Desligado: textos.ProyectoBaseBIntegDesligado,
	EnDuda: textos.ProyectoBaseBIntegEnDuda, Sobra: textos.ProyectoBaseBIntegSobra,
}

// Los textos de un grupo se guardan en español; al escribirlos se buscan aquí.
var (
	nombresDeGrupo = map[string]idioma.Texto{Proyectos: textos.ProyectoBaseBIntegProyectos, Adjuntos: textos.ProyectoBaseBIntegAdjuntos,
		Descargas: textos.ProyectoBaseBIntegDescargas, Paquetes: textos.ProyectoBaseBIntegPaquetes,
		SobraEnJig: textos.ProyectoBaseBIntegSobraJig, SobraEnDisco: textos.ProyectoBaseBIntegSobraDisco}
	remedios = map[string]idioma.Texto{Proyectos: textos.ProyectoBaseBIntegRemedioProyectos, Adjuntos: textos.ProyectoBaseBIntegRemedioAdjuntos,
		Descargas: textos.ProyectoBaseBIntegRemedioDescargas, Paquetes: textos.ProyectoBaseBIntegRemedioPaquetes,
		SobraEnJig: textos.ProyectoBaseBIntegRemedioSobraJig, SobraEnDisco: textos.ProyectoBaseBIntegRemedioSobraDisco}
	motivos = []idioma.Texto{textos.ProyectoBaseBIntegSinTiempo, textos.ProyectoBaseBIntegSinProyectos, textos.ProyectoBaseBIntegSinJigd,
		textos.ProyectoBaseBIntegSinLista, textos.ProyectoBaseBIntegSinCarpeta}
)

// motivoEn dice en el idioma de ctx el motivo guardado en un grupo.
func motivoEn(ctx context.Context, s string) string {
	que, registro := strings.CutSuffix(s, textos.ProyectoBaseBIntegEnRegistro.En(idioma.ES))
	for _, t := range motivos {
		if que != t.En(idioma.ES) {
			continue
		}
		if que = t.T(ctx); registro {
			return que + textos.ProyectoBaseBIntegEnRegistro.T(ctx)
		}
		return que
	}
	return s
}

// traducido es el texto del grupo key en el idioma de ctx, o stored si no es de los de este paquete.
func traducido(ctx context.Context, known map[string]idioma.Texto, key, stored string) string {
	if t, ok := known[key]; ok && stored == t.En(idioma.ES) {
		return t.T(ctx)
	}
	return stored
}

// Escribir pone el informe en texto. Con nombres, dice además dónde está cada cosa (solo en la terminal del servidor).
func Escribir(w io.Writer, inf Informe, conNombres bool) {
	EscribirEn(textos.ProyectoBaseBEnEspanol, w, inf, conNombres)
}

// EscribirEn es Escribir en el idioma de ctx.
func EscribirEn(ctx context.Context, w io.Writer, inf Informe, conNombres bool) {
	for _, g := range inf.Groups {
		fmt.Fprintf(w, "%s%s\n", textos.ProyectoBaseBIntegCuentas.T(ctx, traducido(ctx, nombresDeGrupo, g.Key, g.Name), g.Total, g.Good),
			textos.ProyectoBaseBIntegMalas.T(ctx, g.Bad, g.Warn))
		if g.Error != "" {
			fmt.Fprintf(w, "  %s\n", textos.ProyectoBaseBIntegSinRevisar.T(ctx, motivoEn(ctx, g.Error)))
		}
		for _, p := range g.Problems {
			donde := p.ID.String()
			switch {
			case p.ID == uuid.Nil && conNombres && p.Donde != "":
				donde = p.Donde
			case p.ID == uuid.Nil:
				donde = textos.ProyectoBaseBIntegNombreEnServidor.T(ctx)
			case conNombres && p.Donde != "":
				donde = p.Donde + " (" + donde + ")"
			}
			problema := p.Problem
			if t, ok := dicho[p.Problem]; ok {
				problema = t.T(ctx)
			}
			fmt.Fprintf(w, "  %s: %s\n", problema, donde)
		}
		if n := g.Bad + g.Warn - len(g.Problems); n > 0 {
			fmt.Fprintf(w, "  %s\n", textos.ProyectoBaseBIntegMas.T(ctx, n))
		}
		if g.Bad > 0 || g.Warn > 0 {
			fmt.Fprintf(w, "  → %s\n", traducido(ctx, remedios, g.Key, g.Remedy))
		}
	}
	switch {
	case !inf.OK:
		fmt.Fprintln(w, "\n"+textos.ProyectoBaseBIntegHayDanos.T(ctx))
	case !inf.Complete:
		fmt.Fprintln(w, "\n"+textos.ProyectoBaseBIntegIncompleto.T(ctx))
	default:
		fmt.Fprintln(w, "\n"+textos.ProyectoBaseBIntegTodoEsta.T(ctx))
	}
	if !inf.Checksums {
		fmt.Fprintln(w, textos.ProyectoBaseBIntegSinSumas.T(ctx))
	}
}
