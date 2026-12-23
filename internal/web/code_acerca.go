package web

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"jighub/internal/jigd"
	"jighub/internal/lenguajes"
	"jighub/internal/licencia"
	"jighub/internal/obs"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// Panel «Acerca de» de la portada: descripción, licencia detectada, lenguajes, actividad y quién más aportó.
//
// Todo se calcula por @N visto y no cambia después: la licencia por el último @N que tocó su archivo, los lenguajes por carpeta y
// último @N que la tocó (un cambio nuevo solo obliga a recontar las carpetas por las que pasó), y los agentes y la actividad salen
// de una consulta al índice del tronco. Los lenguajes necesitan recorrer el árbol con `tree` (jig no tiene un `tree` recursivo),
// así que se calculan en segundo plano y la página los pide con htmx hasta que están (como la autoría por línea).

// AcercaVM es el dato del panel.
type AcercaVM struct {
	Base        string
	Trunk       string // "" es principal
	TroncoHref  string // la lista de cambios del tronco que se mira
	HrefPrimero string
	HrefUltimo  string
	Contados    int64 // si no es 0, «Quién más aportó» solo cuenta estos últimos cambios
	Descripcion string
	Licencia    LicenciaVM
	Guias       []GuiaAgentes // guías para agentes de la raíz (AGENTS.md, CLAUDE.md…)
	Cambios     int64
	Primero     uint64
	Ultimo      uint64
	Desde       time.Time
	Hasta       time.Time
	Agentes     []AgenteAporte
	MasAgentes  int64 // agentes que no caben en la lista
	Lenguajes   LenguajesVM
}

// LicenciaVM es la licencia que se detectó en la raíz.
type LicenciaVM struct {
	Hay      bool // hay un archivo de licencia
	Archivo  string
	Href     string
	Etiqueta string // «MIT», «parecida a MIT», «personalizada», «vacía»
	Nombre   string // nombre completo de la licencia más cercana, si hay
	Parecido int    // 0 a 100
	Nivel    licencia.Nivel
}

// GuiaAgentes es un archivo de la raíz escrito para los agentes.
type GuiaAgentes struct{ Nombre, Href string }

// guiasDeAgentes son las de la raíz, en el orden en que se listan.
func guiasDeAgentes(entries []Entry, l codeLinks) []GuiaAgentes {
	var out []GuiaAgentes
	for _, e := range entries {
		if e.Dir || e.Symlink {
			continue
		}
		switch strings.ToLower(e.Name) {
		case "agents.md", "claude.md", "gemini.md":
			out = append(out, GuiaAgentes{Nombre: e.Name, Href: l.File(e.Path)})
		}
	}
	return out
}

// AgenteAporte es un agente de la lista de quienes más cambios entraron.
type AgenteAporte struct {
	Agent   string
	Cambios int64
	Ultimo  uint64
	Href    string // su trabajo en el tronco
	HrefTx  string // su último cambio
}

// LenguajesVM es la barra y la lista de lenguajes, o el estado en que va su cálculo.
type LenguajesVM struct {
	Estado  string // "lista", "calculando", "error", "vacia"
	Partes  []ParteLenguaje
	Parcial bool   // el árbol era demasiado grande y solo se contó una parte
	Poll    string // dirección que se vuelve a pedir mientras se calcula
	Nota    string
	Ancho   int // ancho del dibujo de la barra, en unidades
	Tx      uint64
}

// ParteLenguaje es un lenguaje con lo necesario para dibujarlo.
type ParteLenguaje struct {
	lenguajes.Parte
	Clase    string // lg-0..lg-5 o lg-otros: el color
	Trama    string // relleno que se suma al color para no depender solo de él ("" = sólido)
	X, Ancho float64
	Texto    string // «Go 62,1 %»
}

const (
	maxAgentesAcerca = 8
	maxLenguajes     = 7
	barraAncho       = 288 // unidades del dibujo SVG de la barra
	maxCarpetasCalc  = 5000
	paralelismoCalc  = 8
	tiempoCalculo    = 90 * time.Second
)

// acercaEstado guarda lo calculado del panel. El valor cero sirve.
type acercaEstado struct {
	mu      sync.Mutex
	carpeta map[string]lenguajes.Desglose // (proyecto, carpeta, último @N que la tocó)
	calculo map[string]*calculoLenguajes  // (proyecto, @N)
}

type calculoLenguajes struct {
	hecho   chan struct{}
	res     lenguajes.Desglose
	parcial bool
	err     error
	fin     time.Time
}

// ---------- armado del panel ----------

// acercaFor arma el panel de la raíz del proyecto a @tx. entries es la lista de la raíz, que codeList ya tiene.
func (s *Server) acercaFor(ctx context.Context, ref ProjectRef, rf RefInfo, entries []Entry) *AcercaVM {
	p := ref.Project
	a := &AcercaVM{Base: ref.Base(), Descripcion: strings.TrimSpace(p.Description)}
	l := codeLinks{Base: ref.Base(), Trunk: ref.Trunk, Tx: rf.Tx, AtTip: rf.AtTip}
	a.Trunk, a.TroncoHref = ref.Trunk, ref.TroncoHref(0)
	a.Licencia = s.licenciaDe(ctx, p, rf.Tx, entries, l)
	a.Guias = guiasDeAgentes(entries, l)
	if ref.Trunk == "" {
		s.actividadDe(ctx, p, rf, a)
		a.HrefPrimero, a.HrefUltimo = ref.TxHref(a.Primero), ref.TxHref(a.Ultimo)
	} else {
		s.actividadTronco(ctx, ref, rf, a)
	}
	a.Lenguajes = s.lenguajesPanel(ctx, ref, rf.Tx, entries, 1)
	return a
}

// licenciaDe busca el archivo de licencia de la raíz, lo lee y lo compara con las licencias conocidas.
func (s *Server) licenciaDe(ctx context.Context, p store.Project, tx uint64, entries []Entry, l codeLinks) LicenciaVM {
	var nombres []string
	byName := map[string]Entry{}
	for _, e := range entries {
		if !e.Dir && !e.Symlink {
			nombres = append(nombres, e.Name)
			byName[e.Name] = e
		}
	}
	nombre, ok := licencia.ElegirArchivo(nombres)
	if !ok {
		return LicenciaVM{}
	}
	e := byName[nombre]
	v := LicenciaVM{Hay: true, Archivo: nombre, Href: l.File(e.Path)}
	// el resultado solo cambia cuando cambia el archivo: se guarda por el último @N que lo tocó (o, sin él, por este @N)
	marca := e.LastTx
	if marca == 0 {
		marca = tx
	}
	r, err := memo(s.cache, fmt.Sprintf("licencia:%s:%s:%d", scopeKey(ctx, p), e.Path, marca), forever, func() (licencia.Resultado, error) {
		b, _, err := s.jd.ReadFile(ctx, p.JigdProject, tx, e.Path, 256<<10)
		if err != nil {
			return licencia.Resultado{}, err
		}
		return licencia.Detectar(b), nil
	})
	if err != nil {
		v.Etiqueta = "sin leer"
		return v
	}
	v.Nivel, v.Nombre, v.Parecido = r.Nivel, r.Nombre, int(r.Similitud*100+0.5)
	switch r.Nivel {
	case licencia.Vacia:
		v.Etiqueta = "vacía"
	default:
		v.Etiqueta = r.Etiqueta()
	}
	return v
}

// actividadDe pone cuántos cambios hay hasta @tx, desde y hasta cuándo, y quién más aportó.
func (s *Server) actividadDe(ctx context.Context, p store.Project, rf RefInfo, a *AcercaVM) {
	_ = s.refreshInline(ctx, p, rf.Tx) // el índice del tronco puede ir atrasado
	ttl := forever
	if rf.AtTip {
		ttl = 15 * time.Second
	}
	type act struct {
		res     store.AcercaResumenRow
		agentes []store.AcercaAgentesRow
		total   int64
	}
	v, err := memo(s.cache, fmt.Sprintf("acerca-act:%s:%d", jigKey(p), rf.Tx), ttl, func() (act, error) {
		var o act
		var err error
		if o.res, err = s.q.AcercaResumen(ctx, store.AcercaResumenParams{ProjectID: p.ID, Tx: int64(rf.Tx)}); err != nil {
			return o, err
		}
		if o.agentes, err = s.q.AcercaAgentes(ctx, store.AcercaAgentesParams{ProjectID: p.ID, Tx: int64(rf.Tx), Limit: maxAgentesAcerca}); err != nil {
			return o, err
		}
		o.total, err = s.q.AcercaContarAgentes(ctx, store.AcercaContarAgentesParams{ProjectID: p.ID, Tx: int64(rf.Tx)})
		return o, err
	})
	if err != nil {
		return
	}
	a.Cambios, a.Primero, a.Ultimo = v.res.Cambios, uint64(v.res.Primero), uint64(v.res.Ultimo)
	a.Desde, a.Hasta = v.res.Desde.Time, v.res.Hasta.Time
	for _, g := range v.agentes {
		if g.Agent == "jighub" { // el primer cambio lo entra jighub al crear el proyecto: no es alguien que aportó
			continue
		}
		a.Agentes = append(a.Agentes, AgenteAporte{
			Agent: g.Agent, Cambios: g.Cambios, Ultimo: uint64(g.Ultimo),
			Href: a.Base + "/tronco?agente=" + url.QueryEscape(g.Agent), HrefTx: txHref(a.Base, uint64(g.Ultimo)),
		})
	}
	a.MasAgentes = max(0, v.total-int64(len(v.agentes)))
}

// acercaTroncoCambios son los cambios de otro tronco que se miran para saber quién aportó: el índice es de principal y a jig se le
// piden en una sola lectura.
const acercaTroncoCambios = 1000

// actividadTronco es actividadDe en otro tronco, leída de jig. El tronco es lineal: hasta @tx hay tx cambios.
func (s *Server) actividadTronco(ctx context.Context, ref ProjectRef, rf RefInfo, a *AcercaVM) {
	p := ref.Project
	type act struct {
		primero, ultimo jigd.Record
		recientes       []jigd.Record
	}
	v, err := memo(s.cache, fmt.Sprintf("acerca-act:%s:%d", scopeKey(ctx, p), rf.Tx), forever, func() (act, error) {
		var o act
		from := uint64(1)
		if rf.Tx > acercaTroncoCambios {
			from = rf.Tx - acercaTroncoCambios + 1
		}
		lr, err := s.jd.Log(ctx, p.JigdProject, from, rf.Tx, acercaTroncoCambios)
		if err != nil {
			return o, err
		}
		o.recientes = lr.Records
		for _, rec := range lr.Records {
			if rec.Tx > o.ultimo.Tx {
				o.ultimo = rec
			}
			if rec.Tx == 1 {
				o.primero = rec
			}
		}
		if o.primero.Tx == 0 {
			first, err := s.jd.Log(ctx, p.JigdProject, 1, 1, 1)
			if err != nil {
				return o, err
			}
			if len(first.Records) > 0 {
				o.primero = first.Records[0]
			}
		}
		return o, nil
	})
	if err != nil || v.ultimo.Tx == 0 {
		return
	}
	a.Cambios, a.Primero, a.Ultimo = int64(rf.Tx), v.primero.Tx, v.ultimo.Tx
	a.Desde, a.Hasta = v.primero.Time(), v.ultimo.Time()
	a.HrefPrimero, a.HrefUltimo = ref.TxHref(a.Primero), ref.TxHref(a.Ultimo)
	if rf.Tx > acercaTroncoCambios {
		a.Contados = acercaTroncoCambios
	}
	by := map[string]*AgenteAporte{}
	for _, rec := range v.recientes {
		if rec.Agent == "jighub" {
			continue
		}
		g := by[rec.Agent]
		if g == nil {
			g = &AgenteAporte{Agent: rec.Agent, Href: a.TroncoHref + "&agente=" + url.QueryEscape(rec.Agent)}
			by[rec.Agent] = g
		}
		g.Cambios++
		g.Ultimo = max(g.Ultimo, rec.Tx)
	}
	for _, g := range by {
		g.HrefTx = ref.TxHref(g.Ultimo)
		a.Agentes = append(a.Agentes, *g)
	}
	slices.SortFunc(a.Agentes, func(x, y AgenteAporte) int {
		return cmp.Or(cmp.Compare(y.Cambios, x.Cambios), cmp.Compare(x.Agent, y.Agent))
	})
	if len(a.Agentes) > maxAgentesAcerca {
		a.MasAgentes, a.Agentes = int64(len(a.Agentes)-maxAgentesAcerca), a.Agentes[:maxAgentesAcerca]
	}
}

// ---------- lenguajes ----------

// lenguajesPanel devuelve los lenguajes si ya están calculados; si no, arranca el cálculo y devuelve el estado «calculando».
func (s *Server) lenguajesPanel(ctx context.Context, ref ProjectRef, tx uint64, root []Entry, intento int) LenguajesVM {
	c := s.calcularLenguajes(ctx, ref.Project, tx, root)
	select {
	case <-c.hecho:
		return lenguajesVM(c, tx)
	default:
	}
	return lenguajesEnEspera(ref, tx, intento)
}

func lenguajesEnEspera(ref ProjectRef, tx uint64, intento int) LenguajesVM {
	base := ref.Base()
	v := LenguajesVM{Estado: "calculando", Tx: tx}
	if intento > 40 {
		v.Estado, v.Nota = "error", "El cálculo tarda más de lo normal. Recarga la página para volver a intentarlo."
		return v
	}
	v.Poll = base + "/acerca/lenguajes?tx=" + strconv.FormatUint(tx, 10) + "&intento=" + strconv.Itoa(intento+1)
	if ref.Trunk != "" {
		v.Poll += "&tronco=" + url.QueryEscape(ref.Trunk)
	}
	return v
}

func lenguajesVM(c *calculoLenguajes, tx uint64) LenguajesVM {
	if c.err != nil {
		slog.Warn("lenguajes: no se pudo recorrer el árbol", "error", c.err)
		return LenguajesVM{Estado: "error", Tx: tx, Nota: "No pudimos calcular los lenguajes ahora."}
	}
	partes := lenguajes.Partes(c.res, maxLenguajes)
	if len(partes) == 0 {
		return LenguajesVM{Estado: "vacia", Tx: tx}
	}
	v := LenguajesVM{Estado: "lista", Parcial: c.parcial, Ancho: barraAncho, Tx: tx}
	x := 0.0
	for i, pt := range partes {
		w := pt.Porcentaje * barraAncho / 100
		pl := ParteLenguaje{Parte: pt, Clase: "lg-" + strconv.Itoa(i%6), X: x, Ancho: w, Texto: pt.Nombre + " " + porcentajeTexto(pt.Porcentaje)}
		switch {
		case pt.Nombre == lenguajes.Otros:
			pl.Clase = "lg-otros"
		case i%3 == 1:
			pl.Trama = "url(#lg-rayas)"
		case i%3 == 2:
			pl.Trama = "url(#lg-puntos)"
		}
		v.Partes = append(v.Partes, pl)
		x += w
	}
	if c.parcial {
		v.Nota = "El árbol es muy grande: se contaron las primeras " + strconv.Itoa(maxCarpetasCalc) + " carpetas."
	}
	return v
}

// porcentajeTexto escribe un porcentaje con coma decimal: «62,1 %», «<0,1 %».
func porcentajeTexto(p float64) string {
	if p < 0.05 {
		return "<0,1 %"
	}
	return strings.Replace(strconv.FormatFloat(p, 'f', 1, 64), ".", ",", 1) + " %"
}

// calcularLenguajes devuelve el cálculo de @tx, arrancándolo en segundo plano si no existe (o si falló hace rato).
func (s *Server) calcularLenguajes(ctx context.Context, p store.Project, tx uint64, root []Entry) *calculoLenguajes {
	key := fmt.Sprintf("%s\x00%d", scopeKey(ctx, p), tx) // el mismo @N de otro tronco es otro árbol
	trunk := jigd.TrunkOf(ctx)
	st := &s.acerca
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.calculo == nil {
		st.calculo, st.carpeta = map[string]*calculoLenguajes{}, map[string]lenguajes.Desglose{}
	}
	if c, ok := st.calculo[key]; ok {
		select {
		case <-c.hecho:
			if c.err == nil || time.Since(c.fin) < 10*time.Second {
				return c
			}
		default:
			return c
		}
	}
	if len(st.calculo) >= 256 {
		for k, c := range st.calculo {
			select {
			case <-c.hecho:
				delete(st.calculo, k)
			default:
			}
		}
	}
	c := &calculoLenguajes{hecho: make(chan struct{})}
	st.calculo[key] = c
	go func() {
		bg := rls.WithOrg(context.Background(), p.OrgID)
		if trunk != "" {
			bg = jigd.WithTrunk(bg, trunk)
		}
		ctx, cancel := context.WithTimeout(bg, tiempoCalculo)
		defer cancel()
		defer func() {
			c.fin = time.Now()
			close(c.hecho)
		}()
		defer obs.Rescue("web.lenguajes", &c.err)
		c.res, c.parcial, c.err = s.recorrerLenguajes(ctx, p, tx, root)
	}()
	return c
}

// caminante recorre el árbol sumando bytes por lenguaje.
type caminante struct {
	s       *Server
	p       store.Project
	tx      uint64
	sem     chan struct{}
	attrs   lenguajes.Atributos // el .gitattributes de la raíz
	marca   string              // cuándo cambió: el reparto de una carpeta depende de él
	vistas  atomic.Int64
	parcial atomic.Bool
}

func (s *Server) recorrerLenguajes(ctx context.Context, p store.Project, tx uint64, root []Entry) (lenguajes.Desglose, bool, error) {
	c := &caminante{s: s, p: p, tx: tx, sem: make(chan struct{}, paralelismoCalc)}
	for _, e := range root {
		if e.Path != lenguajes.ArchivoAtributos || e.Dir || e.Symlink {
			continue
		}
		b, _, err := s.jd.ReadHead(ctx, p.JigdProject, tx, e.Path, lenguajes.MaxAtributos)
		if err != nil {
			return lenguajes.Desglose{}, false, err
		}
		c.attrs = lenguajes.LeerAtributos(b)
		last := e.LastTx
		if last == 0 {
			last = tx
		}
		c.marca = strconv.FormatUint(last, 10)
	}
	d, err := c.entradas(ctx, root)
	return d, c.parcial.Load(), err
}

// entradas suma los archivos de una lista y baja a sus carpetas (en paralelo).
func (c *caminante) entradas(ctx context.Context, es []Entry) (lenguajes.Desglose, error) {
	var d lenguajes.Desglose
	var dirs []Entry
	for _, e := range es {
		switch {
		case e.Symlink:
		case e.Dir:
			if !lenguajes.CarpetaExcluida(e.Name) {
				dirs = append(dirs, e)
			}
		default:
			if l, ok := c.attrs.Clasificar(e.Path, e.Path, e.Size); ok {
				d.Sumar(l, e.Size)
			}
		}
	}
	res := make([]lenguajes.Desglose, len(dirs))
	errs := make([]error, len(dirs))
	var wg sync.WaitGroup
	for i, e := range dirs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer obs.Rescue("web.lenguajes", &errs[i])
			res[i], errs[i] = c.carpeta(ctx, e)
		}()
	}
	wg.Wait()
	for i := range dirs {
		if errs[i] != nil {
			return d, errs[i]
		}
		d.SumarDesglose(res[i])
	}
	return d, nil
}

// carpeta devuelve el desglose de una carpeta: de la memoria si no cambió desde la última vez, y si no listándola (o con lo que el explorador ya leyó).
func (c *caminante) carpeta(ctx context.Context, e Entry) (lenguajes.Desglose, error) {
	marca := e.LastTx
	if marca == 0 {
		marca = c.tx // jigd no dijo cuándo cambió: solo vale para este @N
	}
	key := scopeKey(ctx, c.p) + "\x00" + e.Path + "\x00" + strconv.FormatUint(marca, 10) + "\x00" + c.marca
	st := &c.s.acerca
	st.mu.Lock()
	d, ok := st.carpeta[key]
	st.mu.Unlock()
	if ok {
		return d, nil
	}
	if c.vistas.Add(1) > maxCarpetasCalc {
		c.parcial.Store(true)
		return lenguajes.Desglose{}, nil
	}
	select {
	case c.sem <- struct{}{}:
	case <-ctx.Done():
		return lenguajes.Desglose{}, ctx.Err()
	}
	sub, err := c.s.treeSeen(ctx, c.p, c.tx, e.Path)
	<-c.sem
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return lenguajes.Desglose{}, nil // la carpeta desapareció entre el listado y la lectura: no suma nada
		}
		return lenguajes.Desglose{}, err
	}
	d, err = c.entradas(ctx, sub)
	if err != nil {
		return d, err
	}
	if !c.parcial.Load() { // un desglose a medias no se guarda: valdría de menos para siempre
		st.mu.Lock()
		if len(st.carpeta) >= 60000 {
			clear(st.carpeta)
		}
		st.carpeta[key] = d
		st.mu.Unlock()
	}
	return d, nil
}

// ---------- fragmento de lenguajes ----------

// acercaLenguajes sirve el bloque de lenguajes: lo que esté listo en el momento o, si no, el mismo bloque pidiéndose otra vez.
func (s *Server) acercaLenguajes(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	tx, err := strconv.ParseUint(r.URL.Query().Get("tx"), 10, 64)
	if err != nil || tx == 0 {
		s.notFound(w, r)
		return
	}
	intento, _ := strconv.Atoi(r.URL.Query().Get("intento"))
	var tip uint64
	if trunk := s.otroTronco(r, ref.Project); trunk != "" {
		info, _, err := s.trunkInfo(ctx, ref.Project, trunk)
		if err != nil {
			s.jigdFail(w, r, err)
			return
		}
		tip = info.Tip
		ctx, ref = inTrunk(ctx, ref, trunk)
	} else {
		st, err := s.loadStatus(ctx, ref.Project)
		if err != nil {
			s.jigdFail(w, r, err)
			return
		}
		tip = st.Tip
	}
	if tx > tip {
		s.notFound(w, r)
		return
	}
	p := ref.Project
	root, err := s.treeMemo(ctx, p, tx, "")
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			s.notFound(w, r)
			return
		}
		s.jigdFail(w, r, err)
		return
	}
	c := s.calcularLenguajes(ctx, p, tx, root)
	espera := time.NewTimer(2500 * time.Millisecond)
	defer espera.Stop()
	select {
	case <-c.hecho:
	case <-espera.C:
	case <-ctx.Done():
		return
	}
	var vm LenguajesVM
	select {
	case <-c.hecho:
		vm = lenguajesVM(c, tx)
	default:
		vm = lenguajesEnEspera(ref, tx, intento)
	}
	s.render(w, r, http.StatusOK, lenguajesBloque(vm))
}

// copiable dice si la vista ofrece «Copiar contenido»: texto (se pinte como código o con un visor) de hasta maxViewBytes, que es lo
// que el navegador va a pedir a /crudo y poner en el portapapeles.
func (vm FileVM) copiable() bool {
	if vm.Encoding != "" { // lo que se copiaría son los bytes originales leídos como UTF-8
		return false
	}
	switch vm.Kind {
	case KindText, KindHuge, KindMarkdown, KindTable, KindNotebook, KindSVG, KindJSON, KindGeo:
		return vm.Size <= maxViewBytes
	}
	return false
}
