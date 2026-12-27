package web

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/obs"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// La única pregunta a jig sobre las zonas protegidas de unas rutas (askZones). Por ruta hay tres respuestas: hay zona, no hay, o
// no se pudo saber. Ningún tope, error ni plazo acaba en «no hay». Es solo lo que se pinta: retener el cambio es cosa de jig.

const (
	maxZoneChecks = 60                // de un rango se guardan estos archivos y uno más (rangeHead)
	zoneScanFree  = maxZoneChecks + 1 // hasta cuántas rutas se preguntan sin puesto
	zoneScanBig   = 1000              // por encima, el puesto es de zoneScanSlots; si no, de zoneScanMidSlots
	zoneScanFails = 16                // rutas sin respuesta a partir de las cuales no se sigue preguntando

	zoneBadgeTime = 3 * time.Second  // lo que espera una insignia
	zoneAskTime   = 10 * time.Second // lo que espera una página que escribe o aprueba
)

// Las preguntas por zona de muchas rutas tienen un tope de la instalación (en /comparar siguen en segundo plano cuando la petición
// ya terminó): pocos puestos para las listas grandes, que están en memoria mientras tanto, y algunos más para las medianas. Sin
// puesto no se espera: la respuesta es que no se pudo saber.
var (
	zoneScanSlots    = make(chan struct{}, 2)
	zoneScanMidSlots = make(chan struct{}, 8)
)

// ZoneAnswer es lo que askZones sabe de unas rutas. Se comparte entre peticiones: no se cambia.
type ZoneAnswer struct {
	hits    map[string]*vbase.ZoneNote
	unknown map[string]bool
	Why     string        // por qué no se pudo saber de alguna; "" si se supo de todas
	lengua  idioma.Lengua // el de quien preguntó, para Unsure; una respuesta con dudas no se guarda en caché
}

// Note es la zona de la ruta; nil si no está en ninguna o no se pudo saber (Unknown lo distingue).
func (a ZoneAnswer) Note(path string) *vbase.ZoneNote { return a.hits[path] }

// Unknown dice que no se pudo saber si la ruta está en una zona.
func (a ZoneAnswer) Unknown(path string) bool { return a.unknown[path] }

// Missing es de cuántas rutas no se pudo saber.
func (a ZoneAnswer) Missing() int { return len(a.unknown) }

// Union junta las zonas de las rutas que caen en alguna; nil si ninguna de las que se supo.
func (a ZoneAnswer) Union() *vbase.ZoneNote {
	if len(a.hits) == 0 {
		return nil
	}
	paths := make([]string, 0, len(a.hits))
	for p := range a.hits {
		paths = append(paths, p)
	}
	slices.Sort(paths)
	out := &vbase.ZoneNote{}
	for _, p := range paths {
		out.Zones = appendNew(out.Zones, a.hits[p].Zones...)
		out.Rules = appendNew(out.Rules, a.hits[p].Rules...)
	}
	return out
}

// Unsure es el aviso para donde se escribe: lo que no se pudo saber se trata como si hubiera zona. "" si se supo de todas.
func (a ZoneAnswer) Unsure(what string) string {
	if len(a.unknown) == 0 {
		return ""
	}
	return unsureZoneText(idioma.Con(context.Background(), string(a.lengua)), what, a.Why)
}

func unsureZoneText(ctx context.Context, what, why string) string {
	// Lo que se pregunta y por qué no se supo llegan en español desde varias pantallas: los conocidos se traducen aquí.
	for _, t := range []idioma.Texto{textos.RevisionTroncoEsteCambio, textos.RevisionTroncoLoQueSubes, textos.RevisionTroncoLoQueToca,
		textos.RevisionTroncoLoQueEntra, textos.RevisionTroncoDemasiadosArchivos} {
		if what == t.En(idioma.ES) {
			what = t.T(ctx)
		}
		if why == t.En(idioma.ES) {
			why = t.T(ctx)
		}
	}
	return textos.RevisionTroncoZonaDudosa.T(ctx, what, why)
}

func unknownZones(ctx context.Context, paths []string, why idioma.Texto) ZoneAnswer {
	a := ZoneAnswer{unknown: make(map[string]bool, len(paths)), Why: why.T(ctx), lengua: idioma.Actual(ctx)}
	for _, p := range paths {
		a.unknown[p] = true
	}
	return a
}

// zonePolicy es la política de aprobación del tronco que se esté mirando (principal sin ninguno), guardada 30 s.
func (s *Server) zonePolicy(ctx context.Context, p store.Project) (jigd.ApprovalPolicy, error) {
	return memo(s.cache, "policy:"+s.ambito(ctx, p), 30*time.Second, func() (jigd.ApprovalPolicy, error) {
		return s.jd.ApprovalPolicy(ctx, p.JigdProject)
	})
}

// badgeZones es askZones para las insignias: solo en principal y con el plazo corto.
func (s *Server) badgeZones(ctx context.Context, p store.Project, paths []string) ZoneAnswer {
	if jigd.TrunkOf(ctx) != "" {
		return ZoneAnswer{}
	}
	return s.askZones(ctx, p, paths, zoneBadgeTime)
}

// zonesHash distingue en una clave de caché las zonas vigentes.
func zonesHash(pol jigd.ApprovalPolicy) string {
	b, _ := json.Marshal(pol.Zones) // nombres y patrones: no puede fallar
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

// askZones pregunta por las zonas de todas las rutas (las vacías no cuentan) con `zone_for`, 8 a la vez, dentro de budget.
func (s *Server) askZones(ctx context.Context, p store.Project, paths []string, budget time.Duration) ZoneAnswer {
	paths = slices.Clone(paths)
	slices.Sort(paths)
	paths = slices.Compact(paths)
	if len(paths) > 0 && paths[0] == "" {
		paths = paths[1:]
	}
	if len(paths) == 0 {
		return ZoneAnswer{}
	}
	pol, err := s.zonePolicy(ctx, p)
	switch {
	case err != nil:
		return unknownZones(ctx, paths, textos.RevisionTroncoNoLeerZonas)
	case !pol.Enabled || len(pol.Zones) == 0:
		return ZoneAnswer{}
	}
	prefix := s.ambito(ctx, p) + ":" + zonesHash(pol) + ":"
	// Pocas rutas se guardan una a una. Muchas echarían de la caché todo lo demás: se guarda la respuesta junta, si es completa.
	many := len(paths) > zoneScanFree
	setKey := ""
	if many {
		sum := sha256.Sum256([]byte(strings.Join(paths, "\x00")))
		setKey = "zoneset:" + prefix + hex.EncodeToString(sum[:])
		if a, ok := peek[ZoneAnswer](s.cache, setKey); ok {
			return a
		}
		slots := zoneScanMidSlots
		if len(paths) > zoneScanBig {
			slots = zoneScanSlots
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			return unknownZones(ctx, paths, textos.RevisionTroncoOtrasEnMarcha)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	cctx, stop := context.WithCancel(ctx)
	defer stop()
	ask := func(pth string) (jigd.ZoneFor, error) {
		load := func() (jigd.ZoneFor, error) { return s.jd.ZoneFor(cctx, p.JigdProject, pth) }
		if many {
			return load()
		}
		return memo(s.cache, "zonefor:"+prefix+pth, 30*time.Second, load)
	}
	notes := make([]*vbase.ZoneNote, len(paths))
	known := make([]bool, len(paths))
	var failed atomic.Int64
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for i, pth := range paths {
		if cctx.Err() != nil {
			break
		}
		sem <- struct{}{}
		wg.Add(1)
		go func() {
			defer func() { <-sem; wg.Done() }()
			defer obs.Rescue("web.zonas")
			zf, err := ask(pth)
			if err != nil {
				if failed.Add(1) >= zoneScanFails {
					stop()
				}
				return
			}
			known[i] = true
			if !zf.Held || len(zf.Zones) == 0 {
				return
			}
			n := &vbase.ZoneNote{}
			for _, z := range zf.Zones {
				n.Zones = appendNew(n.Zones, z.Zone)
				n.Rules = appendNew(n.Rules, z.Rule...)
			}
			notes[i] = n
		}()
	}
	wg.Wait()
	a := ZoneAnswer{hits: map[string]*vbase.ZoneNote{}, unknown: map[string]bool{}, lengua: idioma.Actual(ctx)}
	for i, pth := range paths {
		switch {
		case !known[i]:
			a.unknown[pth] = true
		case notes[i] != nil:
			a.hits[pth] = notes[i]
		}
	}
	switch {
	case len(a.unknown) == 0:
		if many {
			s.cache.put(setKey, a, 30*time.Second)
		}
	case ctx.Err() != nil:
		a.Why = textos.RevisionTroncoSinTiempo.T(ctx)
	default:
		a.Why = textos.RevisionTroncoJigNoContesto.T(ctx)
	}
	return a
}
