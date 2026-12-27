package terminal

// `jh subir-varios`: los repositorios de git de una carpeta, o de una lista de rutas, de una vez. Cada uno pasa por «jh subir»
// (subir_repo.go), primero solo para mirar: sale un plan y no se crea nada hasta repetir la orden con --si. No guarda nada
// propio para reanudar: lo ya subido lo sabe jighub, así que repetida manda solo lo que falta.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	loteCrear       = "crear"
	loteSubir       = "subir"
	loteAlDia       = "al_dia"
	loteNoCabe      = "no_cabe"
	loteCreado      = "creado"
	loteSubido      = "subido"
	loteFallo       = "fallo"
	loteSinIntentar = "sin_intentar"

	// maxRutasDeLote es cuántas rutas se pueden dar en la línea de órdenes; con más, --lista o la carpeta que las contiene.
	maxRutasDeLote = 1000

	// maxNombreProyecto es el de jighub (onboarding.MaxNameLen).
	maxNombreProyecto = 61
)

type repoDeLote struct {
	Carpeta    string   `json:"path"`
	Org        string   `json:"org,omitempty"`
	Nombre     string   `json:"name,omitempty"`
	Estado     string   `json:"status"`
	Porque     string   `json:"reason,omitempty"`
	Avisos     []string `json:"warnings,omitempty"`
	Pendientes int64    `json:"pending,omitempty"` // confirmaciones que se mandan
	URL        string   `json:"url,omitempty"`
	Tx         uint64   `json:"tx,omitempty"`
	Issues     string   `json:"issues_command,omitempty"`

	comoEs    repoLocal
	pedido    string // el nombre puesto en --lista
	recordado bool   // ya se subió desde aquí a ese proyecto
}

func (r *repoDeLote) descarta(porque string) { r.Estado, r.Porque = loteNoCabe, porque }

func (r *repoDeLote) donde() string {
	if r.Nombre == "" {
		return "-"
	}
	return r.Org + "/" + r.Nombre
}

type cupoDeLote struct {
	Org string `json:"org"`
	// nil: sin tope, o esta cuenta no puede verlo.
	ProyectosLibres *int   `json:"projects_left"`
	EspacioLibreMB  *int   `json:"storage_left_mb"`
	Visible         bool   `json:"visible"`
	Plan            string `json:"plan,omitempty"`
}

type lote struct {
	Aplicado  bool          `json:"applied"`
	Repos     []*repoDeLote `json:"repos"`
	Ignorados []string      `json:"ignored,omitempty"`
	Cupos     []cupoDeLote  `json:"quota,omitempty"`
	// AltasHoy es cuántos proyectos puede crear todavía en 24 horas; nil: sin tope o no se sabe.
	AltasHoy  *int     `json:"new_projects_left_today"`
	AvisoCupo []string `json:"quota_warnings,omitempty"`
	Siguiente string   `json:"next,omitempty"`
}

// hayRepo dice si la carpeta es la raíz de un repositorio de git, con archivos de trabajo o desnudo. Que sirva lo dice abrirRepo.
func hayRepo(dir string) bool {
	if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
		return true
	}
	for _, x := range []string{"HEAD", "objects", "refs"} {
		if _, err := os.Stat(filepath.Join(dir, x)); err != nil {
			return false
		}
	}
	return true
}

type rutaPedida struct{ ruta, nombre string }

// rutasDeLista lee «ruta» o «ruta<tabulador>nombre», una por línea; las líneas vacías y las que empiezan por # no cuentan.
func rutasDeLista(texto, casa string) []rutaPedida {
	var out []rutaPedida
	for l := range strings.Lines(texto) {
		l = strings.TrimRight(l, "\r\n")
		if strings.TrimSpace(l) == "" || strings.HasPrefix(strings.TrimSpace(l), "#") {
			continue
		}
		ruta, nombre, _ := strings.Cut(l, "\t")
		ruta = strings.TrimSpace(ruta)
		if resto, ok := strings.CutPrefix(ruta, "~/"); ok && casa != "" {
			ruta = filepath.Join(casa, resto)
		}
		out = append(out, rutaPedida{ruta, strings.TrimSpace(nombre)})
	}
	return out
}

// buscarRepos abre lo pedido: cada ruta es un repositorio o una carpeta cuyas subcarpetas directas lo son.
func (p *peticion) buscarRepos(pedidas []rutaPedida) (repos []*repoDeLote, ignorados []string) {
	vistas := map[string]bool{}
	mete := func(ruta, nombre string) {
		abs, err := filepath.Abs(ruta)
		if err != nil {
			abs = ruta
		}
		if vistas[abs] {
			return
		}
		vistas[abs] = true
		r := &repoDeLote{Carpeta: abs, pedido: nombre}
		if r.comoEs, err = abrirRepo(p.ctx, abs, ""); err != nil {
			r.descarta(err.Error())
		}
		repos = append(repos, r)
	}
	for _, x := range pedidas {
		info, err := os.Stat(x.ruta)
		switch {
		case err != nil || !info.IsDir():
			repos = append(repos, &repoDeLote{Carpeta: x.ruta, Estado: loteNoCabe, Porque: p.tr("No es una carpeta.")})
		case hayRepo(x.ruta):
			mete(x.ruta, x.nombre)
		case x.nombre != "":
			repos = append(repos, &repoDeLote{Carpeta: x.ruta, Estado: loteNoCabe, Porque: p.tr("En --lista el nombre vale para un repositorio, no para una carpeta.")})
		default:
			dentro, err := os.ReadDir(x.ruta)
			if err != nil {
				repos = append(repos, &repoDeLote{Carpeta: x.ruta, Estado: loteNoCabe, Porque: p.tr("No se pudo leer la carpeta.")})
				continue
			}
			for _, d := range dentro {
				sub := filepath.Join(x.ruta, d.Name())
				st, err := os.Stat(sub)
				if err != nil || !st.IsDir() || strings.HasPrefix(d.Name(), ".") {
					continue
				}
				if hayRepo(sub) {
					mete(sub, "")
				} else {
					ignorados = append(ignorados, sub)
				}
			}
		}
	}
	return sinCopiasDeTrabajo(repos, ignorados)
}

// sinCopiasDeTrabajo deja uno por repositorio: las copias de «git worktree» irían al mismo proyecto. Manda la carpeta
// principal si está; si no, la primera.
func sinCopiasDeTrabajo(repos []*repoDeLote, ignorados []string) ([]*repoDeLote, []string) {
	principal := map[string]*repoDeLote{}
	esPrincipal := func(r *repoDeLote) bool {
		return r.comoEs.desnudo || mismaCarpeta(filepath.Dir(r.comoEs.comun), r.comoEs.raiz)
	}
	for _, r := range repos {
		if c := r.comoEs.comun; c != "" && r.Estado == "" && (principal[c] == nil || esPrincipal(r)) {
			principal[c] = r
		}
	}
	// La lista se recoge antes de devolverla: la función de abajo apunta en ignorados mientras quita.
	quedan := slices.DeleteFunc(repos, func(r *repoDeLote) bool {
		otro := principal[r.comoEs.comun]
		if r.Estado != "" || otro == nil || otro == r {
			return false
		}
		ignorados = append(ignorados, r.Carpeta+" (copia de trabajo de "+otro.Carpeta+")")
		return true
	})
	return quedan, ignorados
}

// copiaPara es la petición de un «jh subir» de un solo repositorio, con las opciones del lote.
func (p *peticion) copiaPara(r *repoDeLote) *peticion {
	una := *p
	una.args = []string{r.Carpeta}
	una.marcas = map[string]bool{"json": true}
	una.valores = map[string]string{}
	for _, v := range []string{"dueno", "visibilidad", "servidor"} {
		if x, ok := p.valores[v]; ok {
			una.valores[v] = x
		}
	}
	if r.pedido != "" {
		una.valores["nombre"] = r.pedido
	}
	return &una
}

// ponerNombres dice a qué proyecto iría cada uno y descarta los que no sirven o chocan, antes de preguntar nada más.
func (p *peticion) ponerNombres(repos []*repoDeLote, t topesSubida) {
	juntos := map[string][]*repoDeLote{}
	for _, r := range repos {
		if r.Estado != "" {
			continue
		}
		org, nombre, rec, err := p.copiaPara(r).destinoDe(r.comoEs, t)
		otro := p.tr(" Dale otro nombre en --lista (ruta, un tabulador y el nombre), o súbelo aparte: jh subir ") + citar(r.Carpeta) + " --nombre NOMBRE"
		if err != nil {
			r.descarta(err.Error() + otro)
			continue
		}
		r.Org, r.Nombre, r.recordado = org, nombre, rec.Org != ""
		switch clave := strings.ToLower(org + "/" + nombre); {
		case len(nombre) > maxNombreProyecto:
			r.descarta(fmt.Sprintf(p.tr("El nombre pasa de %d caracteres."), maxNombreProyecto) + otro)
		case strings.EqualFold(nombre, "tarjeta.png"):
			r.descarta("«" + nombre + p.tr("» está reservado: jighub ya usa esa dirección.") + otro)
		default:
			juntos[clave] = append(juntos[clave], r)
		}
	}
	for _, mismos := range juntos {
		if len(mismos) < 2 {
			continue
		}
		// El que ya se subió a ese proyecto lo conserva; si no hay uno y solo uno, ninguno se adivina.
		var dueno *repoDeLote
		subidos := 0
		for _, r := range mismos {
			if r.recordado {
				dueno, subidos = r, subidos+1
			}
		}
		for _, r := range mismos {
			if subidos == 1 && r == dueno {
				continue
			}
			var otras []string
			for _, o := range mismos {
				if o != r {
					otras = append(otras, o.Carpeta+" ("+o.Nombre+")")
				}
			}
			r.descarta(p.tr("El nombre choca con ") + strings.Join(otras, ", ") + p.tr(": para jighub, dos que solo cambian en mayúsculas son el mismo proyecto. ") +
				p.tr("Dale otro en --lista (ruta, un tabulador y el nombre)."))
		}
	}
}

// vistaSubida es lo que «jh subir --json» escribe, mirando (subir_varios) o subiendo.
type vistaSubida struct {
	Estado     string          `json:"state"`
	Creado     bool            `json:"created"`
	Pendientes int64           `json:"pending"`
	Avisos     []string        `json:"warnings"`
	Proyecto   *proyectoSubido `json:"project"`
	Subida     struct {
		Tx        uint64 `json:"tx"`
		Excluidos int    `json:"excluded_count"`
		Excluded  []struct {
			Path string `json:"path"`
			Why  string `json:"why"`
		} `json:"excluded"`
	} `json:"upload"`
	Etiquetas *etiquetasSubidas `json:"tags"`
}

// diRevision es donde «jh subir» se para cuando solo se le pide mirar: pasó todas las comprobaciones y no ha creado nada.
func (p *peticion) diRevision(ya *proyectoSubido, pendientes int64, avisos []string) error {
	estado := loteSubir
	if ya == nil {
		estado = loteCrear
	}
	crudo, err := json.Marshal(map[string]any{"state": estado, "project": ya, "pending": pendientes, "warnings": avisos})
	if err != nil {
		return err
	}
	return escribeJSON(p.e.Salida, p.ocultos, crudo)
}

// pasarPorSubir corre «jh subir» sobre un repositorio y recoge lo que dice. Con mirar, no crea ni sube.
func (p *peticion) pasarPorSubir(r *repoDeLote, mirar bool) (vistaSubida, error) {
	var buf bytes.Buffer
	var v vistaSubida
	e := *p.e
	e.Salida = &buf
	una := p.copiaPara(r)
	una.e, una.out, una.soloRevisar = &e, &buf, mirar
	if err := una.subirRepo(); err != nil {
		return v, err
	}
	if json.Unmarshal(buf.Bytes(), &v) != nil {
		return v, fallo(salidaOtro, "No se entiende el resultado: mira el proyecto antes de repetir.")
	}
	return v, nil
}

func (p *peticion) mirarRepoDeLote(r *repoDeLote) {
	v, err := p.pasarPorSubir(r, true)
	if err != nil {
		r.descarta(err.Error())
		return
	}
	r.Avisos = v.Avisos
	if x := v.Proyecto; x != nil {
		r.Org, r.Nombre, r.URL = x.Org, x.Slug, x.URL
	}
	switch v.Estado {
	case loteCrear, loteSubir:
		r.Estado, r.Pendientes = v.Estado, v.Pendientes
		if r.Pendientes == 0 { // nuevo o vacío: va la historia entera
			n, err := salidaGit(p.ctx, r.comoEs.raiz, "rev-list", "--count", "--first-parent", r.comoEs.sha, "--")
			if err == nil {
				r.Pendientes, _ = strconv.ParseInt(n, 10, 64)
			}
		}
	case estadoJigAvanzo:
		r.Estado = loteAlDia
		r.Porque = p.tr("jighub tiene cambios que tu copia no: jh bajar ") + citar(r.Carpeta) + " --git"
	default:
		r.Estado = loteAlDia
	}
}

// mirarCupos aparta lo que no cabe en el plan antes de empezar. Lo que ya existe no gasta cupo de proyectos.
func (p *peticion) mirarCupos(l *lote) {
	var altas struct {
		Quedan *int `json:"new_projects_left"`
	}
	if datos, err := p.api(http.MethodGet, "/api/v1/user/upload", nil, nil); err == nil && json.Unmarshal(datos, &altas) == nil {
		l.AltasHoy = altas.Quedan
	}
	var orgs []string
	for _, r := range l.Repos {
		if (r.Estado == loteCrear || r.Estado == loteSubir) && !slices.Contains(orgs, r.Org) {
			orgs = append(orgs, r.Org)
		}
	}
	quedan := map[string]int{}
	for _, org := range orgs {
		c := p.cupoDe(org)
		l.Cupos = append(l.Cupos, c)
		if c.ProyectosLibres != nil {
			quedan[org] = *c.ProyectosLibres
		}
		if c.EspacioLibreMB == nil {
			continue
		}
		var bytesGit int64
		for _, r := range l.Repos {
			if r.Org != org || r.Estado != loteCrear {
				continue
			}
			s, err := salidaGit(p.ctx, r.comoEs.raiz, "rev-list", "--disk-usage", "--objects", r.comoEs.sha, "--")
			if n, errN := strconv.ParseInt(s, 10, 64); err == nil && errN == nil {
				bytesGit += n
			}
		}
		if mb := (bytesGit + 1<<20 - 1) >> 20; mb > int64(*c.EspacioLibreMB) {
			l.AvisoCupo = append(l.AvisoCupo, fmt.Sprintf(p.tr("Espacio: a %s le quedan %d MiB y los repositorios nuevos ocupan en git unos %d MiB. Los que no quepan fallarán y los demás seguirán."),
				org, *c.EspacioLibreMB, mb))
		}
	}
	hoy := -1
	if l.AltasHoy != nil {
		hoy = *l.AltasHoy
	}
	for _, r := range l.Repos {
		if r.Estado != loteCrear {
			continue
		}
		n, limitada := quedan[r.Org]
		switch {
		case limitada && n <= 0:
			r.descarta(p.tr("No cabe en el cupo de proyectos del plan de ") + r.Org + p.tr(". Libera cupo o pide un plan mayor (Plan y facturación) y repite."))
			continue
		case hoy == 0:
			r.descarta(p.tr("Ya no quedan altas de proyectos en las últimas 24 horas. Repite la orden más tarde: lo ya subido no se repite."))
			continue
		}
		if limitada {
			quedan[r.Org] = n - 1
		}
		hoy--
	}
}

// cupoDe lee el plan de una organización. Solo lo ve una persona que la mantiene; con otra cuenta no se sabe.
func (p *peticion) cupoDe(org string) cupoDeLote {
	c := cupoDeLote{Org: org}
	datos, err := p.api(http.MethodGet, "/api/v1/orgs/"+url.PathEscape(org), nil, nil)
	if err != nil {
		return c
	}
	type medida struct {
		Used  *int `json:"used"`
		Limit *int `json:"limit"`
	}
	var o struct {
		Plan *struct {
			Name string `json:"name"`
		} `json:"plan"`
		Usage map[string]medida `json:"usage"`
	}
	if json.Unmarshal(datos, &o) != nil || o.Plan == nil {
		return c
	}
	c.Visible, c.Plan = true, o.Plan.Name
	libre := func(u medida) *int {
		if u.Limit == nil || u.Used == nil {
			return nil
		}
		n := max(0, *u.Limit-*u.Used)
		return &n
	}
	c.ProyectosLibres, c.EspacioLibreMB = libre(o.Usage["projects"]), libre(o.Usage["storage_mb"])
	return c
}

var (
	reRemotoURL = regexp.MustCompile(`^(?:https?|ssh|git)://(?:[^/@]*@)?([A-Za-z0-9.-]+)(?::[0-9]+)?/(.+)$`)
	reRemotoSCP = regexp.MustCompile(`^(?:[A-Za-z0-9._-]+@)?([A-Za-z0-9.-]+):([^/].*)$`)
	reRutaRepo  = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]*(/[A-Za-z0-9_][A-Za-z0-9._-]*)+$`)
)

// ordenDeIssues es la orden que trae las issues y lo demás del sitio del que se clonó; «» si no es uno conocido. De la
// dirección solo se usan el nombre del servidor y la ruta: un usuario o un token puestos en ella no se enseñan.
func ordenDeIssues(remoto, proyecto string) string {
	m := reRemotoURL.FindStringSubmatch(remoto)
	if m == nil && !strings.Contains(remoto, "://") {
		m = reRemotoSCP.FindStringSubmatch(remoto)
	}
	if m == nil {
		return ""
	}
	ruta := strings.TrimSuffix(strings.Trim(m[2], "/"), ".git")
	origen, instancia := "", ""
	switch strings.ToLower(m[1]) {
	case "github.com":
		origen = "github"
	case "gitlab.com":
		origen = "gitlab"
	case "bitbucket.org":
		origen = "bitbucket"
	case "gitea.com":
		origen = "gitea"
	case "codeberg.org":
		origen, instancia = "gitea", " --instancia https://codeberg.org"
	}
	if origen == "" || !reRutaRepo.MatchString(ruta) || origen != "gitlab" && strings.Count(ruta, "/") != 1 {
		return ""
	}
	return "jh migrar " + proyecto + " " + origen + " " + ruta + instancia
}

// ordenParaRepetir es la misma orden con --si.
func (p *peticion) ordenParaRepetir() string {
	partes := []string{"jh subir-varios"}
	for _, a := range p.args {
		partes = append(partes, citar(a))
	}
	for _, v := range []string{"lista", "dueno", "visibilidad", "servidor"} {
		if x, ok := p.valores[v]; ok {
			partes = append(partes, "--"+v, citar(x))
		}
	}
	return strings.Join(append(partes, "--si"), " ")
}

var tituloDeLote = map[string]string{
	loteCrear: "crear", loteSubir: "subir", loteAlDia: "al día", loteNoCabe: "NO CABE",
	loteCreado: "creado", loteSubido: "subido", loteFallo: "FALLÓ", loteSinIntentar: "sin intentar",
}

func (p *peticion) pintarRepoDeLote(r *repoDeLote) {
	cuanto := ""
	switch {
	case r.Estado == loteCrear || r.Estado == loteSubir:
		cuanto = fmt.Sprintf(" (%d confirmaciones)", r.Pendientes)
	case (r.Estado == loteCreado || r.Estado == loteSubido) && r.Tx > 0:
		cuanto = fmt.Sprintf(p.tr(" (tronco en @%d) %s"), r.Tx, linea(r.URL))
	}
	p.di("  %-8s %s  %s%s", p.tr(tituloDeLote[r.Estado]), linea(r.donde()), linea(r.Carpeta), cuanto)
	if r.Porque != "" {
		p.di("      %s", strings.ReplaceAll(limpiar(r.Porque), "\n", "\n      "))
	}
	for _, a := range r.Avisos {
		p.di("      Aviso: %s", strings.ReplaceAll(limpiar(a), "\n", "\n      "))
	}
}

// ignoradosYCupos es lo que el plan dice además de cada repositorio.
func (p *peticion) ignoradosYCupos(l *lote) {
	if n := len(l.Ignorados); n > 0 {
		p.di("No son repositorios de git o ya van en otro (%d): %s. Para mirar dentro de una carpeta, pásala.", n, algunas(l.Ignorados, 8))
	}
	for _, c := range l.Cupos {
		switch {
		case !c.Visible:
			p.di("Plan de %s: esta cuenta no puede ver su cupo. Si se agota, esos fallan y los demás siguen.", linea(c.Org))
		case c.ProyectosLibres != nil && c.EspacioLibreMB != nil:
			p.di("Plan de %s: caben %d proyectos más y quedan %d MiB.", linea(c.Org), *c.ProyectosLibres, *c.EspacioLibreMB)
		case c.ProyectosLibres != nil:
			p.di("Plan de %s: caben %d proyectos más.", linea(c.Org), *c.ProyectosLibres)
		case c.EspacioLibreMB != nil:
			p.di("Plan de %s: quedan %d MiB.", linea(c.Org), *c.EspacioLibreMB)
		}
	}
	if l.AltasHoy != nil {
		p.di("En las últimas 24 horas te quedan %d altas de proyectos.", *l.AltasHoy)
	}
	for _, a := range l.AvisoCupo {
		p.di("Aviso: %s", limpiar(p.enIdioma(a)))
	}
}

func (l *lote) cuantos(estados ...string) int {
	n := 0
	for _, r := range l.Repos {
		if slices.Contains(estados, r.Estado) {
			n++
		}
	}
	return n
}

func (p *peticion) escribeLote(l *lote) error {
	crudo, err := json.Marshal(l)
	if err != nil {
		return err
	}
	return escribeJSON(p.e.Salida, p.ocultos, crudo)
}

func (p *peticion) subirVarios() error {
	switch p.valores["visibilidad"] {
	case "", "private", "internal", "public":
	default:
		return uso("--visibilidad es private, internal o public.")
	}
	var pedidas []rutaPedida
	for _, a := range p.args {
		pedidas = append(pedidas, rutaPedida{ruta: a})
	}
	if ruta := p.valores["lista"]; ruta != "" {
		texto, err := p.leerArchivo(ruta, maxTexto)
		if err != nil {
			return err
		}
		pedidas = append(pedidas, rutasDeLista(texto, p.e.Var("HOME"))...)
	}
	if len(pedidas) == 0 {
		return uso("Di qué subir: una carpeta con repositorios, varias rutas o --lista ARCHIVO. Por ejemplo: jh subir-varios ~/code")
	}
	t, err := p.dondeRecibe()
	if err != nil {
		return err
	}
	if p.valores["dueno"] == "" && t.Personal == "" {
		return p.sinEspacioPersonal(p.tr("dónde"))
	}
	if err := p.entraJig(t); err != nil {
		return err
	}
	l := &lote{}
	l.Repos, l.Ignorados = p.buscarRepos(pedidas)
	if len(l.Repos) == 0 {
		return uso("No hay repositorios de git: se miran las rutas que des y sus subcarpetas directas.")
	}
	p.ponerNombres(l.Repos, t)
	if !p.json() {
		p.di("Mirando %d repositorios…", len(l.Repos))
	}
	for _, r := range l.Repos {
		if p.ctx.Err() != nil {
			return fallo(salidaOtro, "Cancelado: no se creó ni se subió nada.")
		}
		if r.Estado == "" {
			p.mirarRepoDeLote(r)
		}
	}
	p.mirarCupos(l)

	porHacer := l.cuantos(loteCrear, loteSubir)
	if !p.marcas["si"] {
		for _, r := range l.Repos {
			p.issuesDe(r, loteCrear, loteSubir, loteAlDia)
		}
		if porHacer > 0 {
			l.Siguiente = p.ordenParaRepetir()
		}
		if p.json() {
			return p.escribeLote(l)
		}
		p.di("Plan (no se ha creado ni subido nada). Los proyectos nuevos nacen %s.", visibilidadDicha(p.valores["visibilidad"]))
		for _, r := range l.Repos {
			p.pintarRepoDeLote(r)
		}
		p.ignoradosYCupos(l)
		p.di("Por crear: %d. Por subir a lo que ya existe: %d. Al día: %d. No caben: %d.",
			l.cuantos(loteCrear), l.cuantos(loteSubir), l.cuantos(loteAlDia), l.cuantos(loteNoCabe))
		p.diIssues(l, p.tr("Cuando estén subidos"))
		if porHacer > 0 {
			p.di("Para hacerlo:\n  %s", limpiar(l.Siguiente))
		}
		return nil
	}

	l.Aplicado = true
	if !p.json() {
		p.ignoradosYCupos(l)
	}
	hechos := 0
	for _, r := range l.Repos {
		if r.Estado != loteCrear && r.Estado != loteSubir {
			continue
		}
		hechos++
		if p.ctx.Err() != nil {
			r.Estado = loteSinIntentar
			continue
		}
		p.subirDelLote(r)
		if !p.json() {
			p.di("[%d/%d]", hechos, porHacer)
			p.pintarRepoDeLote(r)
		}
	}
	for _, r := range l.Repos {
		p.issuesDe(r, loteCreado, loteSubido, loteAlDia)
	}
	mal := l.cuantos(loteNoCabe, loteFallo, loteSinIntentar)
	if mal > 0 {
		l.Siguiente = p.ordenParaRepetir()
	}
	if p.json() {
		if err := p.escribeLote(l); err != nil {
			return err
		}
	} else {
		p.di("Resumen: %d creados, %d subidos, %d al día, %d no caben, %d fallaron, %d sin intentar.",
			l.cuantos(loteCreado), l.cuantos(loteSubido), l.cuantos(loteAlDia), l.cuantos(loteNoCabe), l.cuantos(loteFallo), l.cuantos(loteSinIntentar))
		for _, r := range l.Repos {
			if r.Estado == loteNoCabe || r.Estado == loteFallo || r.Estado == loteSinIntentar {
				p.pintarRepoDeLote(r)
			}
		}
		p.diIssues(l, "Para")
		if mal > 0 {
			p.di("Cuando lo arregles, repite (lo ya subido no se repite ni se duplica):\n  %s", limpiar(l.Siguiente))
		}
	}
	if mal > 0 {
		return fallo(salidaRechazo, fmt.Sprintf("Quedaron %d de %d repositorios sin subir.", mal, len(l.Repos)))
	}
	return nil
}

func visibilidadDicha(v string) string {
	switch v {
	case "internal":
		return "internos"
	case "public":
		return "públicos"
	}
	return "privados"
}

func (p *peticion) subirDelLote(r *repoDeLote) {
	v, err := p.pasarPorSubir(r, false)
	if err != nil {
		var f *falla
		r.Estado, r.Porque = loteFallo, err.Error()
		if errors.As(err, &f) && f.salida == salidaSesion {
			r.Porque += p.tr("\nEntra otra vez y repite la orden.")
		}
		return
	}
	r.Avisos = v.Avisos
	if x := v.Proyecto; x != nil {
		r.Org, r.Nombre, r.URL = x.Org, x.Slug, x.URL
	}
	switch {
	case v.Estado != "": // no había nada que mandar
		r.Estado = loteAlDia
	case v.Creado:
		r.Estado, r.Tx = loteCreado, v.Subida.Tx
	default:
		r.Estado, r.Tx = loteSubido, v.Subida.Tx
	}
	if n := v.Subida.Excluidos; n > 0 {
		var fuera []string
		for _, x := range v.Subida.Excluded {
			fuera = append(fuera, x.Path+" ("+x.Why+")")
		}
		r.Avisos = append(r.Avisos, fmt.Sprintf("Quedaron fuera %d archivos: %s", n, algunas(fuera, 10)))
	}
	if t := v.Etiquetas; t != nil { // en un lote, de las etiquetas solo se cuenta lo que no quedó puesto
		t.Puestas = nil
		r.Avisos = append(r.Avisos, t.lineas(linea(r.Org+"/"+r.Nombre))...)
	}
}

func (p *peticion) issuesDe(r *repoDeLote, estados ...string) {
	if !slices.Contains(estados, r.Estado) {
		return
	}
	remoto, err := salidaGit(p.ctx, r.comoEs.raiz, "config", "--get", "remote.origin.url")
	if err == nil {
		r.Issues = ordenDeIssues(remoto, r.donde())
	}
}

func (p *peticion) diIssues(l *lote, cuando string) {
	var traer []string
	for _, r := range l.Repos {
		if r.Issues != "" {
			traer = append(traer, r.Issues)
		}
	}
	if len(traer) == 0 {
		return
	}
	p.di("%s traer las issues, etiquetas, versiones y pull requests (solo de repositorios públicos; uno privado se migra en la web, con su token):\n  %s",
		cuando, limpiar(strings.Join(traer, "\n  ")))
}
