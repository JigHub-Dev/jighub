// Package migcheck dice si una migración de goose sirve también para la versión anterior de jighub. Al actualizar sin cortes, la
// versión nueva migra la base mientras la vieja sigue atendiendo contra ella: todo lo que la vieja lee o escribe tiene que
// seguir existiendo y aceptando lo mismo, y ningún paso puede dejarla bloqueada. Lo que no cumple se hace en dos versiones
// (expandir y contraer) o, si no hay otra, con corte avisado (docs/ACTUALIZAR.md «Migraciones compatibles»).
//
// Es una comprobación por el texto del SQL: conservadora, no demuestra nada. Cuando marca algo que de verdad es compatible, se
// dice encima de la sentencia con `-- jighub:compatible: <por qué>`; cuando no lo es y se acepta el corte, con
// `-- jighub:corte: <por qué>`.
package migcheck

import (
	"context"
	"fmt"
	"io/fs"
	"strings"
	"time"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// PlazoBloqueo es lo que migrar espera un candado antes de rendirse y reintentar: mientras espera, todo lo que llega a esa
// tabla hace cola detrás, también las peticiones de la versión anterior. Ninguna migración nueva lo alarga.
const PlazoBloqueo = 1500 * time.Millisecond

// Hallazgo es algo de una sentencia que la versión anterior puede no soportar.
type Hallazgo struct {
	Archivo string
	Linea   int
	Detalle string
	// Rompe separa lo que impide actualizar sin corte de lo que solo conviene mirar.
	Rompe bool
	// Marca es "compatible", "corte" o vacío; Razon, lo escrito junto a ella.
	Marca string
	Razon string
	frase *frase
}

// frase dice Detalle en el idioma que se pida.
type frase struct{ dice func(context.Context) string }

// DetalleEn es Detalle en el idioma de ctx.
func (h Hallazgo) DetalleEn(ctx context.Context) string {
	if h.frase == nil {
		return h.Detalle
	}
	return h.frase.dice(ctx)
}

// Corte dice si este hallazgo obliga a parar la versión anterior antes de migrar.
func (h Hallazgo) Corte() bool { return h.Marca == "corte" || h.Rompe && h.Marca == "" }

// SinJustificar dice si rompe y nadie escribió por qué se acepta: en una migración nueva es un fallo de las pruebas.
func (h Hallazgo) SinJustificar() bool { return h.Rompe && h.Marca == "" }

func (h Hallazgo) String() string {
	s := fmt.Sprintf("%s:%d: %s", h.Archivo, h.Linea, h.Detalle)
	switch h.Marca {
	case "compatible":
		s += " (declarada compatible: " + h.Razon + ")"
	case "corte":
		s += " (requiere corte: " + h.Razon + ")"
	}
	return s
}

// grandes son las tablas que crecen sin tope: en ellas, lo que las bloquea mientras las recorre deja a la web esperando.
var grandes = map[string]bool{
	"audit_events": true, "audit_events_default": true, "blame_cache": true, "change_authorship": true, "change_check_history": true,
	"change_checks": true, "code_file": true, "conv_comments": true, "conv_events": true, "events": true, "move_diff_cache": true, "notifications": true,
	"river_job": true, "source_commits": true, "symbol_def": true, "symbol_file": true, "trunk_index": true, "webhook_deliveries": true,
}

// Revisor revisa migraciones en orden. Recuerda las tablas que crean las ya revisadas: la versión anterior no las conoce, así que
// lo que se haga en ellas no la afecta.
type Revisor struct {
	fsys   fs.FS
	unicos map[string]bool // índices y restricciones únicos de todo el historial: quitarlos rompe los `ON CONFLICT`
	nuevas map[string]bool
	// suelto: migraciones de un proyecto alojado, donde org_id es una columna como otra cualquiera.
	suelto bool
}

// NuevoRevisor lee el historial de migraciones de fsys.
func NuevoRevisor(fsys fs.FS) (*Revisor, error) {
	r := &Revisor{fsys: fsys, unicos: map[string]bool{}, nuevas: map[string]bool{}}
	nombres, err := fs.Glob(fsys, "*.sql")
	if err != nil {
		return nil, err
	}
	for _, n := range nombres {
		src, err := fs.ReadFile(fsys, n)
		if err != nil {
			return nil, err
		}
		for _, s := range partir(seccionUp(string(src))) {
			l := &lector{p: s.piezas}
			for ; !l.fin(); l.i++ {
				k := &lector{p: l.p, i: l.i}
				switch {
				case k.come("UNIQUE", "INDEX"):
					k.come("CONCURRENTLY")
					k.come("IF", "NOT", "EXISTS")
					r.unicos[k.nombre()] = true
				case k.come("CONSTRAINT"):
					nombre := k.nombre()
					if k.es(0, "UNIQUE") || k.es(0, "PRIMARY") {
						r.unicos[nombre] = true
					}
				}
			}
		}
	}
	return r, nil
}

// Olvidar hace que la siguiente migración se revise como si la versión anterior conociera todas las tablas.
func (r *Revisor) Olvidar() { r.nuevas = map[string]bool{} }

// Revisar devuelve los hallazgos de la migración de ese nombre.
func (r *Revisor) Revisar(nombre string) ([]Hallazgo, error) {
	src, err := fs.ReadFile(r.fsys, nombre)
	if err != nil {
		return nil, err
	}
	return r.revisarTexto(nombre, string(src)), nil
}

func (r *Revisor) revisarTexto(nombre, src string) []Hallazgo {
	sentencias := partir(seccionUp(src))
	recreadas := map[string]bool{} // funciones y vistas que el propio archivo vuelve a crear
	for _, s := range sentencias {
		l := &lector{p: s.piezas}
		if !l.come("CREATE") {
			continue
		}
		l.come("OR", "REPLACE")
		l.come("MATERIALIZED")
		if l.come("FUNCTION") || l.come("VIEW") {
			recreadas[l.nombre()] = true
		}
	}
	var out []Hallazgo
	for _, s := range sentencias {
		antes := len(out)
		anota := func(rompe bool, dice func(context.Context) string) {
			out = append(out, Hallazgo{Archivo: nombre, Linea: s.linea, Detalle: dice(textos.ProyectoBaseBEnEspanol), Rompe: rompe,
				Marca: s.marca, Razon: s.razon, frase: &frase{dice}})
		}
		r.sentencia(&lector{p: s.piezas}, recreadas, anota)
		if s.marca == "corte" && len(out) == antes {
			anota(true, textos.ProyectoBaseBMigIncompatible.T)
		}
	}
	return out
}

type anotar func(rompe bool, dice func(context.Context) string)

// con y con2 son un texto con los datos que ya se saben.
func con(t idioma.Con1[string], a string) func(context.Context) string {
	return func(ctx context.Context) string { return t.T(ctx, a) }
}

func con2(t idioma.Con2[string, string], a, b string) func(context.Context) string {
	return func(ctx context.Context) string { return t.T(ctx, a, b) }
}

func (r *Revisor) sentencia(l *lector, recreadas map[string]bool, nota anotar) {
	switch {
	case l.come("CREATE"):
		r.crear(l, nota)
	case l.come("ALTER", "TABLE"):
		l.come("IF", "EXISTS")
		l.come("ONLY")
		tabla := l.nombre()
		if r.nuevas[tabla] {
			return
		}
		for _, a := range l.acciones() {
			r.accion(tabla, a, nota)
		}
	case l.come("ALTER"):
		if l.contiene("RENAME", "VALUE") || l.contiene("RENAME", "TO") && !l.es(0, "INDEX") || l.contiene("SET", "SCHEMA") {
			nota(true, textos.ProyectoBaseBMigRenombraObjeto.T)
		} else if l.es(0, "TYPE") && l.contiene("ADD", "VALUE") {
			nota(false, textos.ProyectoBaseBMigValorDeTipo.T)
		}
	case l.come("DROP"):
		r.borrar(l, recreadas, nota)
	case l.come("TRUNCATE"):
		nota(true, textos.ProyectoBaseBMigVaciaTabla.T)
	case l.come("LOCK"):
		nota(true, textos.ProyectoBaseBMigBloqueoExplicito.T)
	case l.come("VACUUM", "FULL"), l.come("CLUSTER"):
		nota(true, textos.ProyectoBaseBMigReescribe.T)
	case l.come("REINDEX"):
		if !l.contiene("CONCURRENTLY") {
			nota(true, textos.ProyectoBaseBMigReindex.T)
		}
	case l.come("REVOKE"):
		nota(true, textos.ProyectoBaseBMigRevoke.T)
	case l.come("UPDATE"):
		l.come("ONLY")
		if t := l.nombre(); grandes[t] && !r.nuevas[t] {
			nota(false, con(textos.ProyectoBaseBMigReescribeFilas, t))
		}
	case l.come("DELETE", "FROM"):
		l.come("ONLY")
		if t := l.nombre(); grandes[t] && !r.nuevas[t] {
			nota(false, con(textos.ProyectoBaseBMigBorraFilas, t))
		}
	case l.come("SELECT"):
		if r.suelto || !strings.EqualFold(l.nombre(), "jighub_rls_aplicar") {
			return
		}
		for _, p := range l.p[l.i:] {
			if p.clase == cadena {
				if !r.nuevas[p.texto] {
					nota(true, con(textos.ProyectoBaseBMigAisla, p.texto))
				}
				return
			}
		}
	case l.come("DO"):
		for _, p := range l.p[l.i:] {
			if p.clase != dolar {
				continue
			}
			for _, s := range partir(p.texto) {
				b := &lector{p: s.piezas}
				texto := strings.ToUpper(p.texto)
				if b.contiene("DROP") || b.contiene("RENAME") || b.contiene("TRUNCATE") || b.contiene("ALTER") ||
					strings.Contains(texto, "'ALTER ") || strings.Contains(texto, "'DROP ") {
					nota(true, textos.ProyectoBaseBMigBloqueDo.T)
					return
				}
			}
		}
	}
}

func (r *Revisor) crear(l *lector, nota anotar) {
	l.come("OR", "REPLACE")
	l.come("GLOBAL")
	if !l.come("TEMP") && !l.come("TEMPORARY") {
		l.come("UNLOGGED")
	}
	unico := l.come("UNIQUE")
	switch {
	case l.come("TABLE"):
		l.come("IF", "NOT", "EXISTS")
		r.nuevas[l.nombre()] = true
	case l.come("MATERIALIZED", "VIEW"), l.come("VIEW"):
		l.come("IF", "NOT", "EXISTS")
		r.nuevas[l.nombre()] = true
	case l.come("INDEX"):
		concurrente := l.come("CONCURRENTLY")
		l.come("IF", "NOT", "EXISTS")
		if !l.es(0, "ON") {
			l.nombre()
		}
		l.come("ON")
		l.come("ONLY")
		t := l.nombre()
		switch {
		case r.nuevas[t]:
		case unico:
			nota(true, con(textos.ProyectoBaseBMigIndiceUnico, t))
		case !concurrente && grandes[t]:
			nota(true, con(textos.ProyectoBaseBMigIndiceSinConcurrently, t))
		case !concurrente:
			nota(false, con(textos.ProyectoBaseBMigIndiceSinConcurrently, t))
		}
	case l.come("TRIGGER"), l.come("CONSTRAINT", "TRIGGER"):
		for !l.fin() && !l.come("ON") {
			l.i++
		}
		if t := l.nombre(); !r.nuevas[t] {
			nota(false, con(textos.ProyectoBaseBMigDisparador, t))
		}
	case l.come("POLICY"):
		l.nombre()
		l.come("ON")
		if t := l.nombre(); !r.nuevas[t] {
			nota(l.contiene("AS", "RESTRICTIVE"), con(textos.ProyectoBaseBMigPolitica, t))
		}
	}
}

func (r *Revisor) accion(tabla string, a *lector, nota anotar) {
	switch {
	case a.come("RENAME", "CONSTRAINT"):
		nota(false, con(textos.ProyectoBaseBMigRenombraRestriccion, tabla))
	case a.come("RENAME"):
		nota(true, con(textos.ProyectoBaseBMigRenombraColumna, tabla))
	case a.come("SET", "SCHEMA"):
		nota(true, con(textos.ProyectoBaseBMigMueveEsquema, tabla))
	case a.come("DROP", "CONSTRAINT"):
		a.come("IF", "EXISTS")
		c := a.nombre()
		if r.unicos[c] || strings.HasSuffix(c, "_pkey") || strings.HasSuffix(c, "_key") {
			nota(true, con2(textos.ProyectoBaseBMigQuitaUnica, c, tabla))
		} else {
			nota(false, con2(textos.ProyectoBaseBMigQuitaRestriccion, c, tabla))
		}
	case a.come("DROP"):
		a.come("COLUMN")
		a.come("IF", "EXISTS")
		nota(true, con2(textos.ProyectoBaseBMigBorraColumna, tabla, a.nombre()))
	case a.come("ALTER"):
		a.come("COLUMN")
		col := a.nombre()
		switch {
		case a.come("TYPE"), a.come("SET", "DATA", "TYPE"):
			nota(true, con2(textos.ProyectoBaseBMigCambiaTipo, tabla, col))
		case a.come("SET", "NOT", "NULL"):
			nota(true, con2(textos.ProyectoBaseBMigPasaNotNull, tabla, col))
		case a.come("DROP", "DEFAULT"):
			nota(true, con2(textos.ProyectoBaseBMigQuitaDefault, tabla, col))
		case a.come("DROP", "NOT", "NULL"):
			nota(false, con2(textos.ProyectoBaseBMigAdmiteNulos, tabla, col))
		}
	case a.come("ADD"):
		if a.es(0, "CONSTRAINT") || a.es(0, "UNIQUE") || a.es(0, "PRIMARY") || a.es(0, "CHECK") || a.es(0, "FOREIGN") || a.es(0, "EXCLUDE") {
			nota(true, con(textos.ProyectoBaseBMigRestriccionNueva, tabla))
			return
		}
		a.come("COLUMN")
		a.come("IF", "NOT", "EXISTS")
		col := a.nombre()
		tienePorDefecto := a.contiene("DEFAULT") || a.contiene("GENERATED") || a.es(0, "serial") || a.es(0, "bigserial") || a.es(0, "smallserial")
		switch {
		case !r.suelto && strings.EqualFold(col, "org_id"): // rls.VerifySchema de la anterior rechaza una tabla global con org_id
			nota(true, con(textos.ProyectoBaseBMigGanaOrgID, tabla))
		case a.contiene("PRIMARY", "KEY"):
			nota(true, con(textos.ProyectoBaseBMigClavePrimaria, tabla))
		case a.contiene("NOT", "NULL") && !tienePorDefecto:
			nota(true, con2(textos.ProyectoBaseBMigNotNullSinDefault, tabla, col))
		case a.contiene("GENERATED") || a.contiene("gen_random_uuid") || a.contiene("random") || a.contiene("clock_timestamp") || a.contiene("nextval") || a.es(0, "serial") || a.es(0, "bigserial"):
			nota(grandes[tabla], con2(textos.ProyectoBaseBMigColumnaCalculada, tabla, col))
		case a.contiene("UNIQUE"):
			nota(grandes[tabla], con2(textos.ProyectoBaseBMigColumnaUnica, tabla, col))
		case a.contiene("REFERENCES"):
			nota(grandes[tabla], con2(textos.ProyectoBaseBMigColumnaReferencia, tabla, col))
		}
	case a.come("ENABLE", "ROW"), a.come("FORCE", "ROW"):
		nota(true, con(textos.ProyectoBaseBMigAislaFilas, tabla))
	case a.come("DETACH"):
		nota(true, con(textos.ProyectoBaseBMigSeparaParticion, tabla))
	case a.come("ATTACH"):
		nota(false, con(textos.ProyectoBaseBMigAnadeParticion, tabla))
	}
}

func (r *Revisor) borrar(l *lector, recreadas map[string]bool, nota anotar) {
	var que idioma.Con1[string]
	entero := false // una tabla o un esquema: volver a crearlo no lo salva
	switch {
	case l.come("TABLE"):
		que, entero = textos.ProyectoBaseBMigBorraTabla, true
	case l.come("VIEW"), l.come("MATERIALIZED", "VIEW"):
		que = textos.ProyectoBaseBMigBorraVista
	case l.come("FUNCTION"), l.come("PROCEDURE"):
		que = textos.ProyectoBaseBMigBorraFuncion
	case l.come("SCHEMA"):
		que, entero = textos.ProyectoBaseBMigBorraEsquema, true
	case l.come("TYPE"), l.come("DOMAIN"):
		que = textos.ProyectoBaseBMigBorraTipo
	case l.come("SEQUENCE"):
		que = textos.ProyectoBaseBMigBorraSecuencia
	case l.come("INDEX"):
		l.come("CONCURRENTLY")
		l.come("IF", "EXISTS")
		for _, a := range l.acciones() {
			if n := a.nombre(); r.unicos[n] {
				nota(true, con(textos.ProyectoBaseBMigBorraIndiceUnico, n))
			} else {
				nota(false, con(textos.ProyectoBaseBMigBorraIndice, n))
			}
		}
		return
	case l.come("TRIGGER"):
		nota(false, textos.ProyectoBaseBMigBorraDisparador.T)
		return
	default:
		return // políticas, extensiones: no los usa el código por su nombre
	}
	l.come("IF", "EXISTS")
	for _, a := range l.acciones() {
		n := a.nombre()
		if r.nuevas[n] || recreadas[n] && !entero {
			continue
		}
		nota(true, con(que, n))
	}
}
