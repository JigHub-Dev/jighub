package terminal

// Las dependencias de un proyecto y sus avisos de fallos (OSV), sobre …/dependencies. Los permisos los pone la API: la lista y el
// SBOM, leer el código; los avisos, entrar cambios; descartar y reabrir, project.settings de quien mantiene.

import (
	"cmp"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Las de varias palabras van antes que «dependencias»: manda la primera que encaja.
func ordenesDependencias() []orden {
	return []orden{
		{ruta: "dependencias estado", args: "<org/proyecto>", n: 1, hacer: (*peticion).depsEstado,
			ayuda: "Hasta qué @N están calculadas las dependencias, qué archivos de bloqueo no se leyeron y de cuándo es la base de fallos."},
		{ruta: "dependencias revisar", args: "<org/proyecto>", opts: "[--propuesta N] [--cambio @N [--desde @N]]", n: 1, valores: []string{"propuesta", "cambio", "desde"}, hacer: (*peticion).depsRevisar,
			ayuda: "Qué paquetes añade, quita o cambia de versión una propuesta (--propuesta) o un @N (--cambio) y, si puedes entrar\ncambios, qué fallos conocidos trae y cuáles arregla. Con --cambio y --desde, todo lo cambiado entre los dos."},
		{ruta: "dependencias dependientes", args: "<org/proyecto>", n: 1, hacer: (*peticion).depsDependientes,
			ayuda: "Qué otros proyectos que puedes ver tienen en sus archivos de bloqueo lo que este publica, y en qué versión."},
		{ruta: "dependencias mapa", args: "<org>", opts: "[--desde PROYECTO,…]", n: 1, valores: []string{"desde"}, hacer: (*peticion).depsMapa,
			ayuda: "Quién usa a quién entre los proyectos de la organización que puedes leer, en qué orden entrar un cambio (primero lo usado) y\nqué paquetes se declaran con versiones distintas. Con --desde, el orden de esos proyectos y de los que los usan."},
		{ruta: "dependencias paquetes", args: "<org/proyecto>", opts: "[--buscar Q] [--archivo RUTA] [--ecosistema E] [--licencia L] " + optPagina, n: 1,
			valores: append([]string{"buscar", "archivo", "ecosistema", "licencia"}, paginadas...), hacer: (*peticion).depsPaquetes,
			ayuda: "Los paquetes del tronco: la versión que dicen los archivos de bloqueo, lo que pide cada manifiesto y quién depende de cada uno."},
		{ruta: "dependencias uso", args: "<org> <paquete>", opts: "[--ecosistema E] [--version V] " + optPagina, n: 2,
			valores: append([]string{"ecosistema", "version"}, paginadas...), hacer: (*peticion).depsUso,
			ayuda: "En qué proyectos de la organización, de los que puedes leer, está un paquete y en qué versión, según sus archivos de bloqueo."},
		{ruta: "dependencias sbom", args: "<org/proyecto>", opts: "[--formato spdx|cyclonedx] [--cambio @N] [--version ETIQUETA] [--a ARCHIVO]", n: 1, valores: []string{"formato", "cambio", "version", "a"}, hacer: (*peticion).depsSBOM,
			ayuda: "La lista de paquetes en SPDX (por defecto) o CycloneDX: la del tronco, la de un @N (--cambio) o la de una versión\n(--version; latest es la última). Con --a la guarda en un archivo nuevo."},
		{ruta: "dependencias", args: "<org/proyecto|org>", opts: "[--estado open|dismissed|resolved|all] [--gravedad critical|high|medium|low|unknown] [--archivo RUTA] " + optPagina, n: 1,
			valores: append([]string{"estado", "gravedad", "archivo"}, paginadas...), hacer: (*peticion).depsAvisos,
			ayuda: "Los avisos de fallos en las dependencias, los más graves primero; sin --estado, los abiertos. Para arreglar uno, sube la versión\ny propón o entra el cambio. Pide poder entrar cambios.\nCon solo la organización, los abiertos de todos sus proyectos en los que puedes."},
		{ruta: "dependencia ver", args: "<org/proyecto> <id>", n: 2, hacer: (*peticion).depsVer, ayuda: "Un aviso de fallos; el id lo enseña «dependencias»."},
		{ruta: "dependencia descartar", args: "<org/proyecto> <id>", opts: "--motivo T", n: 2, valores: []string{"motivo"}, hacer: (*peticion).depsDescartar,
			ayuda: "Descarta un aviso diciendo por qué. Es de quien mantiene el proyecto y pide ajustarlo (project.settings)."},
		{ruta: "dependencia reabrir", args: "<org/proyecto> <id>", n: 2, hacer: (*peticion).depsReabrir, ayuda: "Deshace el descarte de un aviso."},
	}
}

type avisoDep struct {
	ID        string   `json:"id"`
	State     string   `json:"state"`
	Ecosystem string   `json:"ecosystem"`
	Name      string   `json:"name"`
	Version   string   `json:"version"`
	VulnID    string   `json:"vuln_id"`
	Aliases   []string `json:"aliases"`
	Summary   string   `json:"summary"`
	Severity  string   `json:"severity"`
	FixedIn   string   `json:"fixed_in"`
	UpgradeTo string   `json:"upgrade_to"`
	ClosesAll bool     `json:"upgrade_closes_all"`
	URL       string   `json:"url"`
	SinceTx   uint64   `json:"since_tx"`
	Files     []string `json:"files"`
	Via       []string `json:"via"`
	Dismissed *struct {
		By     string `json:"by"`
		Reason string `json:"reason"`
	} `json:"dismissed"`
	ResolvedAt *time.Time `json:"resolved_at"`
}

func (p *peticion) pintaAvisoDep(x avisoDep) {
	gravedad := linea(x.Severity)
	if gravedad == "" {
		gravedad = "unknown"
	}
	p.di("%s", partes(linea(x.ID), "["+gravedad+"]", linea(x.Ecosystem+" "+x.Name+" "+x.Version), linea(x.VulnID), "@"+n10(x.SinceTx), p.enClaro(x.State)))
	if x.Summary != "" {
		p.di("  %s", linea(x.Summary))
	}
	switch {
	case x.FixedIn == "":
		p.di("  Sin arreglo publicado.")
	case x.UpgradeTo != "":
		p.di("  Subir a %s", linea(x.UpgradeTo))
		if !x.ClosesAll {
			p.di("  (No cierra todos: queda un fallo del paquete sin arreglo publicado.)")
		}
	default:
		p.di("  Arreglado en %s", linea(x.FixedIn))
	}
	if len(x.Files) > 0 {
		p.di("  en %s", linea(strings.Join(x.Files, ", ")))
	}
	if len(x.Via) > 1 {
		p.di("  llega por %s", linea(strings.Join(x.Via, " > ")))
	}
	if x.ResolvedAt != nil {
		p.di("  Arreglado: dejó de estar en el tronco el %s", fecha(*x.ResolvedAt))
	}
	if d := x.Dismissed; d != nil {
		p.di("  Descartado %s: %s", arroba(d.By), linea(d.Reason))
	}
}

func (p *peticion) depsRuta() (string, error) {
	base, err := p.proyecto(0)
	return base + "/dependencies", err
}

// depsAvisoRuta es la del aviso del segundo argumento.
func (p *peticion) depsAvisoRuta() (ruta, id string, err error) {
	base, err := p.depsRuta()
	if err != nil {
		return "", "", err
	}
	if id, err = p.idArg(1); err != nil {
		return "", "", err
	}
	return base + "/alerts/" + url.PathEscape(id), id, nil
}

// depsFiltros pasa las opciones dadas a la consulta de la API.
func (p *peticion) depsFiltros(nombres map[string]string) (url.Values, error) {
	q, err := p.pagina()
	if err != nil {
		return nil, err
	}
	for opcion, param := range nombres {
		if v := p.valores[opcion]; v != "" {
			q.Set(param, v)
		}
	}
	return q, nil
}

// depsAvisosOrg son los avisos abiertos de todos los proyectos de una organización en los que puedes entrar cambios.
func (p *peticion) depsAvisosOrg() error {
	base, err := p.orgBase()
	if err != nil {
		return err
	}
	if p.valores["estado"] != "" || p.valores["archivo"] != "" {
		return uso("De una organización solo salen los avisos abiertos: quita --estado y --archivo o di organización/proyecto.")
	}
	q, err := p.depsFiltros(map[string]string{"gravedad": "severity"})
	if err != nil {
		return err
	}
	return lista(p, base+"/dependency-alerts", q, "No hay avisos abiertos en los proyectos en los que puedes entrar cambios.", func(x struct {
		avisoDep
		Project string `json:"project"`
	}) {
		gravedad := linea(x.Severity)
		if gravedad == "" {
			gravedad = "unknown"
		}
		arreglo := p.tr("sin arreglo publicado")
		if x.FixedIn != "" {
			arreglo = p.tr("arreglado en ") + x.FixedIn
		}
		p.di("%s", partes(linea(x.Project), linea(x.ID), "["+gravedad+"]", linea(x.Name+" "+x.Version), linea(x.VulnID), linea(arreglo), "@"+n10(x.SinceTx)))
		if x.Summary != "" {
			p.di("  %s", linea(x.Summary))
		}
	})
}

func (p *peticion) depsAvisos() error {
	if !strings.Contains(p.args[0], "/") {
		return p.depsAvisosOrg()
	}
	base, err := p.depsRuta()
	if err != nil {
		return err
	}
	q, err := p.depsFiltros(map[string]string{"estado": "state", "gravedad": "severity", "archivo": "file"})
	if err != nil {
		return err
	}
	return lista(p, base+"/alerts", q, "No hay avisos que cumplan eso. «dependencias estado» dice qué se calculó y si hay base de fallos.", p.pintaAvisoDep)
}

func (p *peticion) depsRevisar() error {
	base, err := p.depsRuta()
	if err != nil {
		return err
	}
	q := url.Values{}
	cambio, conCambio := p.valores["cambio"]
	propuesta, conPropuesta := p.valores["propuesta"]
	switch {
	case conCambio == conPropuesta:
		return uso("Di --cambio @N o --propuesta N, uno de los dos.")
	case conCambio:
		n, err := numero(strings.TrimPrefix(cambio, "@"), "--cambio")
		if err != nil {
			return err
		}
		q.Set("change", n10(n))
	default:
		n, err := numero(strings.TrimPrefix(propuesta, "#"), "--propuesta")
		if err != nil {
			return err
		}
		q.Set("proposal", n10(n))
	}
	if desde, ok := p.valores["desde"]; ok {
		if !conCambio {
			return uso("--desde va con --cambio.")
		}
		n, err := numero(strings.TrimPrefix(desde, "@"), "--desde")
		if err != nil {
			return err
		}
		q.Set("since", n10(n))
	}
	type fallo struct {
		ID       string `json:"id"`
		Severity string `json:"severity"`
		Summary  string `json:"summary"`
		FixedIn  string `json:"fixed_in"`
		Version  string `json:"version"`
	}
	return leer(p, base+"/review", q, func(x struct {
		Files   []string `json:"files"`
		Changes []struct {
			Path      string   `json:"path"`
			Ecosystem string   `json:"ecosystem"`
			Name      string   `json:"name"`
			From      []string `json:"from"`
			To        []string `json:"to"`
			Added     []fallo  `json:"added"`
			Fixed     []fallo  `json:"fixed"`
		} `json:"changes"`
		Faults  bool     `json:"faults"`
		Unread  []string `json:"unread"`
		NoBase  []string `json:"no_base"`
		Omitted int      `json:"omitted"`
	}) {
		if len(x.Files) == 0 && len(x.Unread) == 0 && x.Omitted == 0 {
			p.di("No toca ningún archivo de bloqueo que se lea.")
			return
		}
		p.di("%d paquete(s) cambian en %d archivo(s) de bloqueo.", len(x.Changes), len(x.Files))
		if !x.Faults {
			p.di("Los fallos conocidos solo los ve quien puede entrar cambios: aquí no se miraron.")
		}
		for _, c := range x.Changes {
			que := strings.Join(c.From, ", ") + " → " + strings.Join(c.To, ", ")
			switch {
			case len(c.From) == 0:
				que = "nuevo " + strings.Join(c.To, ", ")
			case len(c.To) == 0:
				que = "quitado " + strings.Join(c.From, ", ")
			}
			p.di("%s", partes(linea(c.Ecosystem+" "+c.Name), linea(que), linea(c.Path)))
			for _, f := range c.Added {
				gravedad := f.Severity
				if gravedad == "" {
					gravedad = "unknown"
				}
				arreglo := p.tr("sin arreglo publicado")
				if f.FixedIn != "" {
					arreglo = p.tr("arreglado en ") + f.FixedIn
				}
				p.di("  TRAE [%s] %s en %s (%s): %s", linea(gravedad), linea(f.ID), linea(f.Version), linea(arreglo), linea(f.Summary))
			}
			for _, f := range c.Fixed {
				p.di("  arregla %s (de %s): %s", linea(f.ID), linea(f.Version), linea(f.Summary))
			}
		}
		for _, ruta := range x.Unread {
			p.di("No se leyó entero: %s", linea(ruta))
		}
		if len(x.NoBase) > 0 {
			p.di("%s no cuenta como revisado: su base de fallos falta o tiene más de 48 horas.", linea(strings.Join(x.NoBase, ", ")))
		}
		if x.Omitted > 0 {
			p.di("Fuera de los topes: %d.", x.Omitted)
		}
	})
}

func (p *peticion) depsDependientes() error {
	base, err := p.depsRuta()
	if err != nil {
		return err
	}
	return leer(p, base+"/dependents", nil, func(x struct {
		Packages []struct {
			Ecosystem string `json:"ecosystem"`
			Name      string `json:"name"`
		} `json:"packages"`
		Dependents []struct {
			Project string `json:"project"`
			Name    string `json:"name"`
			Version string `json:"version"`
			File    string `json:"file"`
			Direct  *bool  `json:"direct"`
		} `json:"dependents"`
		Partial bool `json:"partial"`
		More    bool `json:"more"`
	}) {
		if len(x.Packages) == 0 {
			p.di("Este proyecto no declara ningún paquete en sus manifiestos.")
			return
		}
		for _, q := range x.Packages {
			p.di("Publica %s %s", linea(q.Ecosystem), linea(q.Name))
		}
		for _, d := range x.Dependents {
			como := ""
			if d.Direct != nil && *d.Direct {
				como = "directa"
			} else if d.Direct != nil {
				como = "indirecta"
			}
			p.di("%s", partes(linea(d.Project), linea(d.Name+" "+d.Version), como, linea(d.File)))
		}
		if len(x.Dependents) == 0 {
			p.di("Ningún otro proyecto de los que puedes ver lo tiene en sus archivos de bloqueo.")
		}
		if x.More || x.Partial {
			p.di("La lista puede estar incompleta por los topes.")
		}
		p.di("Es por nombre: un paquete público puede llamarse igual.")
	})
}

func (p *peticion) depsVer() error {
	ruta, _, err := p.depsAvisoRuta()
	if err != nil {
		return err
	}
	abierto := false
	if err := leer(p, ruta, nil, func(x avisoDep) {
		abierto = x.State == "open"
		p.pintaAvisoDep(x)
		if len(x.Aliases) > 0 {
			p.di("  También: %s", linea(strings.Join(x.Aliases, ", ")))
		}
		if x.URL != "" {
			p.di("  %s", linea(x.URL))
		}
	}); err != nil || !abierto { // con --json no se lee el aviso: no se añade nada
		return err
	}
	base, err := p.depsRuta()
	if err != nil {
		return err
	}
	var st struct {
		Computed bool   `json:"computed"`
		Tx       uint64 `json:"tx"`
		Archived bool   `json:"archived"`
	}
	datos, err := p.api(http.MethodGet, base+"/status", nil, nil)
	leido := err == nil && json.Unmarshal(datos, &st) == nil
	if leido && st.Archived {
		p.di("  Proyecto archivado: se calculó en @%d y ya no se recalcula. Para arreglarlo hay que reabrirlo.", st.Tx)
		return nil
	}
	if leido && st.Computed {
		p.di("  Calculado en @%d: un arreglo que entró después todavía no cuenta.", st.Tx)
	}
	p.di("  Arreglado sale como «resolved» al repetir esta orden. Descartarlo es de quien mantiene el proyecto: %s", p.paginaWeb("dependencias"))
	return nil
}

// paginaWeb es la dirección en la web de una página del proyecto del primer argumento, para dársela a una persona.
func (p *peticion) paginaWeb(pagina string) string {
	ruta := "/" + strings.Trim(p.args[0], "/") + "/" + pagina
	s, err := p.sesionVigente("")
	if err != nil {
		return linea(ruta)
	}
	return linea(strings.TrimRight(s.Servidor, "/") + ruta)
}

func (p *peticion) depsDescartar() error {
	ruta, id, err := p.depsAvisoRuta()
	if err != nil {
		return err
	}
	motivo := p.valores["motivo"]
	if strings.TrimSpace(motivo) == "" {
		return uso("Falta --motivo: por qué no hay que arreglarlo.")
	}
	return hecho(p, http.MethodPost, ruta+"/dismiss", nil, map[string]string{"reason": motivo}, func(struct{}) {
		p.di("Descartado %s. Queda con tu motivo y en la auditoría.", linea(id))
	})
}

func (p *peticion) depsReabrir() error {
	ruta, id, err := p.depsAvisoRuta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPost, ruta+"/reopen", nil, nil, func(struct{}) { p.di("Reabierto %s.", linea(id)) })
}

func (p *peticion) depsEstado() error {
	base, err := p.depsRuta()
	if err != nil {
		return err
	}
	return leer(p, base+"/status", nil, func(x struct {
		Computed     bool   `json:"computed"`
		Tx           uint64 `json:"tx"`
		Archived     bool   `json:"archived"`
		OmittedFiles int    `json:"omitted_files"`
		Omitted      int    `json:"omitted_alerts"`
		Files        []struct {
			Path     string `json:"path"`
			Packages int    `json:"packages"`
			Error    string `json:"error"`
			Cortado  bool   `json:"truncated"`
		} `json:"files"`
		Database map[string]time.Time `json:"database"`
		Missing  []string             `json:"missing"`
	}) {
		if !x.Computed && len(x.Files) == 0 {
			if x.Archived {
				p.di("El proyecto está archivado y no tiene las dependencias calculadas.")
				return
			}
			p.di("Las dependencias todavía no se calcularon.")
			return
		}
		p.di("Calculado en @%d, %d archivos de bloqueo.", x.Tx, len(x.Files))
		for _, f := range x.Files {
			corte := ""
			if f.Cortado {
				corte = p.tr("hay más paquetes de los que se leen: el resto no se revisa")
			}
			p.di("%s", partes(linea(f.Path), strconv.Itoa(f.Packages)+" paquetes", linea(f.Error), corte))
		}
		if x.OmittedFiles > 0 {
			p.di("Archivos de bloqueo fuera del tope: %d.", x.OmittedFiles)
		}
		if x.Omitted > 0 {
			p.di("Fallos menos graves fuera del tope de avisos: %d.", x.Omitted)
		}
		if x.Archived {
			p.di("Proyecto archivado: ya no se recalcula y los fallos publicados después no se revisan. Las bases de abajo son con las que se comparó.")
		}
		if len(x.Missing) > 0 {
			sinRevisar := p.tr("Aún sin revisar")
			if x.Archived {
				sinRevisar = p.tr("No se llegó a revisar")
			}
			p.di("%s, que no salgan avisos no dice nada: %s", sinRevisar, linea(strings.Join(x.Missing, ", ")))
		}
		if len(x.Database) == 0 {
			if len(x.Missing) == 0 {
				p.di("No hay base de fallos: que no salgan avisos no dice nada.")
			}
			return
		}
		ecos := make([]string, 0, len(x.Database))
		for eco := range x.Database {
			ecos = append(ecos, eco)
		}
		slices.Sort(ecos)
		for _, eco := range ecos {
			p.di("Base de %s: %s", linea(eco), fecha(x.Database[eco]))
		}
	})
}

func (p *peticion) depsPaquetes() error {
	base, err := p.depsRuta()
	if err != nil {
		return err
	}
	q, err := p.depsFiltros(map[string]string{"buscar": "q", "archivo": "file", "ecosistema": "ecosystem", "licencia": "license"})
	if err != nil {
		return err
	}
	q.Set("declared", "true")
	return lista(p, base, q, "Ningún paquete.", func(x struct {
		Ecosystem string   `json:"ecosystem"`
		Name      string   `json:"name"`
		Version   string   `json:"version"`
		File      string   `json:"file"`
		Direct    *bool    `json:"direct"`
		Dev       *bool    `json:"dev"`
		UsedBy    []string `json:"used_by"`
		License   string   `json:"license"`
		Declared  []struct {
			Manifest string `json:"manifest"`
			Spec     string `json:"spec"`
		} `json:"declared"`
	}) {
		// Solo lo que el formato aclara: sin dato no es «indirecta» ni «de producción».
		var marcas []string
		if x.Direct != nil && *x.Direct {
			marcas = append(marcas, "directa")
		}
		if x.Direct != nil && !*x.Direct {
			marcas = append(marcas, "indirecta")
		}
		if x.Dev != nil && *x.Dev {
			marcas = append(marcas, "desarrollo")
		}
		version := x.Version
		if version == "" {
			version = p.tr("sin bloqueo")
		}
		p.di("%s", partes(linea(x.Ecosystem), linea(x.Name), linea(version), linea(x.File), strings.Join(marcas, ", ")))
		if x.License != "" {
			p.di("  licencia: %s", linea(x.License))
		}
		for _, d := range x.Declared {
			p.di("  declarada %s en %s", linea(cmp.Or(d.Spec, p.tr("(sin versión)"))), linea(d.Manifest))
		}
		if len(x.UsedBy) > 0 {
			p.di("  lo usa: %s", linea(strings.Join(x.UsedBy, ", ")))
		}
	})
}

func (p *peticion) depsSBOM() error {
	base, err := p.depsRuta()
	if err != nil {
		return err
	}
	q := url.Values{}
	if v := p.valores["formato"]; v != "" {
		q.Set("format", v)
	}
	cambio, conCambio := p.valores["cambio"]
	version, conVersion := p.valores["version"]
	switch {
	case conCambio && conVersion:
		return uso("Di --cambio @N o --version ETIQUETA, uno solo.")
	case conCambio:
		n, err := numero(strings.TrimPrefix(cambio, "@"), "--cambio")
		if err != nil {
			return err
		}
		q.Set("change", n10(n))
	case conVersion:
		if strings.TrimSpace(version) == "" {
			return uso("Falta la etiqueta en --version.")
		}
		q.Set("release", version)
	}
	destino := p.valores["a"]
	if destino != "" && p.json() {
		return uso("Usa --a o --json, no los dos.")
	}
	datos, err := p.api(http.MethodGet, base+"/sbom", q, nil)
	if err != nil {
		return err
	}
	if destino == "" {
		if err := escribeJSON(p.e.Salida, p.ocultos, datos); err != nil {
			return fallo(salidaServidor, err.Error())
		}
		return nil
	}
	if err := guardarNuevo(destino, string(datos)); err != nil {
		return err
	}
	p.di("SBOM guardado en %s.", linea(destino))
	return nil
}

func (p *peticion) depsMapa() error {
	base, err := p.orgBase()
	if err != nil {
		return err
	}
	q := url.Values{}
	if desde, ok := p.valores["desde"]; ok {
		for _, nombre := range strings.Split(desde, ",") {
			if nombre = strings.TrimSpace(nombre); nombre != "" {
				q.Add("from", nombre)
			}
		}
		if len(q) == 0 {
			return uso("Falta el proyecto en --desde.")
		}
	}
	return leer(p, base+"/dependency-map", q, func(x struct {
		Edges []struct {
			Project  string `json:"project"`
			Uses     string `json:"uses"`
			Packages []struct {
				Name    string `json:"name"`
				Spec    string `json:"spec"`
				Version string `json:"version"`
			} `json:"packages"`
			ImportFiles     int  `json:"import_files"`
			ImportsComplete bool `json:"imports_complete"`
			Ambiguous       bool `json:"ambiguous"`
		} `json:"edges"`
		Order []struct {
			Level    int      `json:"level"`
			Projects []string `json:"projects"`
			Cycle    bool     `json:"cycle"`
		} `json:"order"`
		Versions []struct {
			Ecosystem string `json:"ecosystem"`
			Name      string `json:"name"`
			Declared  []struct {
				Project string `json:"project"`
				Spec    string `json:"spec"`
				Version string `json:"version"`
			} `json:"declared"`
		} `json:"versions"`
		Partial []string `json:"partial"`
	}) {
		if len(x.Edges) == 0 {
			p.di("No consta que ningún proyecto que puedes leer use un paquete de otro.")
		}
		for _, e := range x.Edges {
			var toma []string
			for _, q := range e.Packages {
				toma = append(toma, strings.TrimSpace(q.Name+" "+cmp.Or(q.Spec, q.Version)))
			}
			como := ""
			switch {
			case e.ImportFiles > 0:
				como = p.tr("importado en ") + strconv.Itoa(e.ImportFiles) + " archivo(s)"
			case e.ImportsComplete:
				como = p.tr("sin importaciones vistas")
			}
			if e.Ambiguous {
				como = strings.TrimPrefix(como+p.tr("; nombre publicado por más de un proyecto"), "; ")
			}
			p.di("%s", partes(linea(e.Project+" usa "+e.Uses), linea(strings.Join(toma, ", ")), como))
		}
		if len(x.Order) > 0 {
			p.di("Orden de entrada (lo de un mismo paso puede ir a la vez):")
		}
		for _, o := range x.Order {
			ciclo := ""
			if o.Cycle {
				ciclo = p.tr(" (ciclo: se usan en círculo)")
			}
			p.di("  %d. %s%s", o.Level+1, linea(strings.Join(o.Projects, ", ")), ciclo)
		}
		if len(x.Versions) > 0 {
			p.di("Declarados con versiones distintas:")
		}
		for _, v := range x.Versions {
			p.di("  %s", linea(v.Ecosystem+" "+v.Name))
			for _, u := range v.Declared {
				bloqueada := ""
				if u.Version != "" && u.Version != u.Spec {
					bloqueada = " (bloqueada " + u.Version + ")"
				}
				p.di("    %s", linea(u.Project+": "+u.Spec+bloqueada))
			}
		}
		for _, q := range x.Partial {
			p.di("%s", linea(q))
		}
		p.di("Se cruza por nombre de paquete: uno público puede llamarse igual.")
	})
}

func (p *peticion) depsUso() error {
	base, err := p.orgBase()
	if err != nil {
		return err
	}
	q, err := p.depsFiltros(map[string]string{"ecosistema": "ecosystem", "version": "version"})
	if err != nil {
		return err
	}
	q.Set("name", p.args[1])
	return lista(p, base+"/dependency-usage", q, "Ningún archivo de bloqueo de los proyectos que puedes ver lo tiene.", func(x struct {
		Project   string `json:"project"`
		Ecosystem string `json:"ecosystem"`
		Name      string `json:"name"`
		Version   string `json:"version"`
		File      string `json:"file"`
		Direct    *bool  `json:"direct"`
	}) {
		como := ""
		if x.Direct != nil && *x.Direct {
			como = "directa"
		} else if x.Direct != nil {
			como = "indirecta"
		}
		p.di("%s", partes(linea(x.Project), linea(x.Ecosystem+" "+x.Name+" "+x.Version), como, linea(x.File)))
	})
}
