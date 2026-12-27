package db

// Varias lecturas en una sola ida a la base. No hay que reescribir consultas: cada lectura es una función corriente y lo que
// pide por Joined (lo de store.New(db.Joined{…}), y con ello permisos, cupos y lo recordado) se junta con lo que piden las
// demás y sale en un lote. Corren de una en una, no a la vez: cada una avanza hasta su siguiente consulta y entonces pasa a la
// siguiente, así que hay tantas idas como consultas seguidas haga la que más haga, y no hacen falta candados.

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/rls"
)

// Juntas corre las lecturas juntando sus consultas, y devuelve el error de la primera de la lista que falle (todas corren).
//
//	var avisos int64
//	var u store.User
//	err := db.Juntas(ctx,
//		func(ctx context.Context) (err error) { avisos, err = s.q.ContarAvisos(ctx, id); return },
//		func(ctx context.Context) (err error) { u, err = s.q.GetUser(ctx, id); return },
//	)
//
// Cada lectura usa el contexto que recibe (con él se juntan; con otro va sola), escribe solo en sus variables, no depende de
// lo que hagan las otras, no reparte ese contexto a otras goroutines y no se queda con un candado puesto mientras consulta.
// Cada consulta se hace con la organización y la transacción de su contexto, como si fuera sola. Las que pueden escribir no
// esperan al lote: salen en el acto. Se pueden anidar: las de dentro viajan con las de fuera.
func Juntas(ctx context.Context, lecturas ...func(context.Context) error) error {
	if len(lecturas) == 1 {
		return lecturas[0](ctx)
	}
	errs := make([]error, len(lecturas))
	vivas := make([]func() ([]*pedido, bool), len(lecturas))
	for i, lectura := range lecturas {
		next, stop := iter.Pull(func(yield func([]*pedido) bool) {
			r := &rama{yield: yield}
			defer func() { r.fuera = true }()
			errs[i] = lectura(context.WithValue(ctx, ramaKey{}, r))
		})
		defer stop()
		vivas[i] = next
	}
	fuera, anidada := ctx.Value(ramaKey{}).(*rama)
	var tipos *pgtype.Map
	for len(vivas) > 0 {
		var ronda []*pedido
		quedan := vivas[:0]
		for _, next := range vivas {
			if ps, ok := next(); ok {
				ronda = append(ronda, ps...)
				quedan = append(quedan, next)
			}
		}
		vivas = quedan
		switch {
		case len(ronda) == 0:
		case anidada && !fuera.fuera:
			fuera.pedir(ronda)
		default:
			if tipos == nil {
				tipos = tiposDeLote()
			}
			enviar(tipos, ronda)
		}
	}
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

// tiposDeLote decodifica lo leído en lote. Lleva lo mismo que se registra en las conexiones del pool (UUIDDirecto): la de la
// consulta ya se ha devuelto cuando se lee, y su mapa no se puede usar fuera de ella.
func tiposDeLote() *pgtype.Map {
	m := pgtype.NewMap()
	registrarUUID(m)
	return m
}

// Sola es ctx fuera de todo lote: para lo que desde una lectura se reparte a otras goroutines.
func Sola(ctx context.Context) context.Context {
	return context.WithValue(ctx, ramaKey{}, &rama{fuera: true})
}

type ramaKey struct{}

// rama es una de las lecturas de Juntas.
type rama struct {
	yield func([]*pedido) bool
	fuera bool // ya acabó: lo que aún lleve su contexto va solo
}

// pedir entrega las consultas de la ronda y vuelve cuando ya están contestadas.
func (r *rama) pedir(ps []*pedido) {
	if r.yield(ps) {
		return
	}
	r.fuera = true // otra lectura reventó y Juntas está saliendo
	for _, p := range ps {
		p.res = &resultado{err: errors.New("db: lectura abandonada")} // idioma: no
	}
}

type pedido struct {
	ctx  context.Context
	on   conn
	sql  string
	args []any
	res  *resultado
}

type resultado struct {
	tipos  *pgtype.Map
	campos []pgconn.FieldDescription
	filas  [][][]byte
	tag    pgconn.CommandTag
	err    error
}

// enLote es la lectura de Juntas a la que pertenece una consulta, si se puede juntar.
func enLote(ctx context.Context, sql string, args []any) *rama {
	r, ok := ctx.Value(ramaKey{}).(*rama)
	// set_config en un lote cambiaría lo que ven las que van detrás.
	if !ok || r.fuera || cambia(sql) || strings.Contains(sql, "set_config") {
		return nil
	}
	if len(args) > 0 {
		switch args[0].(type) { // opciones de la consulta, que un lote no admite
		case pgx.QueryExecMode, pgx.QueryResultFormats, pgx.QueryResultFormatsByOID, pgx.QueryRewriter:
			return nil
		}
	}
	return r
}

func (r *rama) consultar(ctx context.Context, on conn, sql string, args []any) *filasLote {
	p := &pedido{ctx: ctx, on: on, sql: sql, args: args}
	r.pedir([]*pedido{p})
	return &filasLote{r: p.res}
}

// sinFilas recuerda, por pool, si está sin seguridad por filas (Config copia toda la configuración en cada llamada).
var sinFilas sync.Map

// ciñe dice si lo que ve una consulta por on depende de sus organizaciones. Sin seguridad por filas (una sola empresa) todas
// ven lo mismo y caben en un lote.
func ciñe(on conn) bool {
	pool, ok := on.(*pgxpool.Pool)
	if !ok {
		return true
	}
	if v, ok := sinFilas.Load(pool); ok {
		return !v.(bool)
	}
	sin := !rls.Installed(pool.Config())
	sinFilas.Store(pool, sin)
	return !sin
}

// enviar contesta una ronda: un lote por cada sitio por donde va (el pool o una transacción) y alcance de organizaciones.
func enviar(tipos *pgtype.Map, ronda []*pedido) {
	for len(ronda) > 0 {
		primero := ronda[0]
		alcance, porAlcance := rls.From(primero.ctx), ciñe(primero.on)
		var lote, repetidos, resto []*pedido
		var originales []*pedido // el que contesta a cada repetido
	siguiente:
		for _, p := range ronda {
			if p.on != primero.on || porAlcance && !rls.From(p.ctx).Same(alcance) {
				resto = append(resto, p)
				continue
			}
			for _, q := range lote {
				if q.sql == p.sql && reflect.DeepEqual(q.args, p.args) {
					repetidos, originales = append(repetidos, p), append(originales, q)
					continue siguiente
				}
			}
			lote = append(lote, p)
		}
		mandar(tipos, lote)
		for i, p := range repetidos {
			p.res = originales[i].res
		}
		ronda = resto
	}
}

type conLotes interface {
	SendBatch(context.Context, *pgx.Batch) pgx.BatchResults
}

func mandar(tipos *pgtype.Map, lote []*pedido) {
	sola := func(p *pedido) {
		rows, err := p.on.Query(p.ctx, p.sql, p.args...)
		p.res = leer(tipos, rows, err)
	}
	primero := lote[0]
	envio, ok := primero.on.(conLotes)
	if len(lote) == 1 || !ok {
		for _, p := range lote {
			sola(p)
		}
		return
	}
	b := &pgx.Batch{}
	for _, p := range lote {
		b.Queue(p.sql, p.args...)
	}
	br := envio.SendBatch(primero.ctx, b)
	for _, p := range lote {
		rows, err := br.Query()
		p.res = leer(tipos, rows, err)
	}
	err := br.Close()
	// Un fallo en un lote arrastra a las demás. Fuera de una transacción se repiten solas, para que cada una tenga el suyo;
	// sin conexión libre a tiempo no, que sería esperar otra vez por cada una.
	if _, enTx := primero.on.(pgx.Tx); enTx || errors.Is(err, context.DeadlineExceeded) {
		return
	}
	for _, p := range lote {
		if p.res.err != nil && p.ctx.Err() == nil {
			sola(p)
		}
	}
}

// leer copia la respuesta entera para leerla después, sin tener cogida ninguna conexión.
func leer(tipos *pgtype.Map, rows pgx.Rows, err error) *resultado {
	res := &resultado{tipos: tipos, err: err}
	if err != nil {
		if rows != nil {
			rows.Close()
		}
		return res
	}
	res.campos = slices.Clone(rows.FieldDescriptions())
	for rows.Next() {
		crudos := rows.RawValues()
		n := 0
		for _, v := range crudos {
			n += len(v)
		}
		junto := make([]byte, 0, n)
		fila := make([][]byte, len(crudos))
		for i, v := range crudos {
			if v != nil {
				desde := len(junto)
				junto = append(junto, v...)
				fila[i] = junto[desde:len(junto):len(junto)]
			}
		}
		res.filas = append(res.filas, fila)
	}
	rows.Close()
	res.tag, res.err = rows.CommandTag(), rows.Err()
	return res
}

// filasLote es pgx.Rows sobre una respuesta ya copiada.
type filasLote struct {
	r       *resultado
	i       int // cuántas se han pasado
	cerrada bool
	err     error
}

func (f *filasLote) Close()                                       { f.cerrada = true }
func (f *filasLote) CommandTag() pgconn.CommandTag                { return f.r.tag }
func (f *filasLote) FieldDescriptions() []pgconn.FieldDescription { return f.r.campos }
func (f *filasLote) Conn() *pgx.Conn                              { return nil }
func (f *filasLote) TypeMap() *pgtype.Map                         { return f.r.tipos }

func (f *filasLote) Err() error {
	if f.err != nil {
		return f.err
	}
	return f.r.err
}

func (f *filasLote) Next() bool {
	if f.cerrada || f.Err() != nil || f.i >= len(f.r.filas) {
		f.cerrada = true
		return false
	}
	f.i++
	return true
}

func (f *filasLote) RawValues() [][]byte {
	if f.i == 0 || f.i > len(f.r.filas) {
		return nil
	}
	return f.r.filas[f.i-1]
}

func (f *filasLote) Scan(dest ...any) error {
	if len(dest) == 1 {
		if s, ok := dest[0].(pgx.RowScanner); ok {
			return s.ScanRow(f)
		}
	}
	if err := pgx.ScanRow(f.r.tipos, f.r.campos, f.RawValues(), dest...); err != nil {
		f.err, f.cerrada = err, true
		return err
	}
	return nil
}

func (f *filasLote) Values() ([]any, error) {
	crudos := f.RawValues()
	if crudos == nil {
		return nil, errors.New("db: no hay fila que leer") // idioma: no
	}
	out := make([]any, len(crudos))
	for i, v := range crudos {
		c := f.r.campos[i]
		if v == nil {
			continue
		}
		t, ok := f.r.tipos.TypeForOID(c.DataTypeOID)
		if !ok {
			if c.Format == pgtype.TextFormatCode {
				out[i] = string(v)
			} else {
				out[i] = slices.Clone(v)
			}
			continue
		}
		val, err := t.Codec.DecodeValue(f.r.tipos, c.DataTypeOID, c.Format, v)
		if err != nil {
			return nil, fmt.Errorf("db: columna %s: %w", c.Name, err) // idioma: no
		}
		out[i] = val
	}
	return out, nil
}

// filaLote es pgx.Row: lee la primera y cierra, como hace pgx.
type filaLote struct{ f *filasLote }

func (r filaLote) Scan(dest ...any) error {
	defer r.f.Close()
	if !r.f.Next() {
		if err := r.f.Err(); err != nil {
			return err
		}
		return pgx.ErrNoRows
	}
	if err := r.f.Scan(dest...); err != nil {
		return err
	}
	return r.f.Err()
}
