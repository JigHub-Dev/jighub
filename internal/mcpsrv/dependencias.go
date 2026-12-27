package mcpsrv

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Herramientas de dependencias (docs/diseno/DEPENDENCIAS.md), sobre las rutas …/dependencies de la API.

// maxSBOM es el documento más grande que se devuelve como texto; uno mayor se baja por la API.
const maxSBOM = 200_000

type depsInput struct {
	Project string `json:"project" jsonschema:"org/proyecto; solo la organización: los avisos abiertos de todos sus proyectos en los que puedes entrar cambios"`
	List    bool   `json:"list,omitempty" jsonschema:"true: la lista de paquetes en vez de los avisos"`
	Q       string `json:"q,omitempty" jsonschema:"con list: parte del nombre del paquete"`
	State   string `json:"state,omitempty" jsonschema:"avisos: open (por defecto), dismissed, resolved o all"`
	SBOM    string `json:"sbom,omitempty" jsonschema:"spdx o cyclonedx: devuelve el SBOM en vez de lo demás; con change o release, el de ese @N o versión"`
	Release string `json:"release,omitempty" jsonschema:"con sbom: etiqueta de una versión (latest: la última)"`
	// Dónde se usa un paquete en una organización.
	Package   string `json:"package,omitempty" jsonschema:"con solo la organización en project: en qué proyectos está ese paquete y en qué versión"`
	Ecosystem string `json:"ecosystem,omitempty" jsonschema:"con package: npm, Go, crates.io, PyPI, RubyGems, Maven, Packagist o NuGet"`
	Version   string `json:"version,omitempty" jsonschema:"con package: solo esa versión"`
	Alert     string `json:"alert,omitempty" jsonschema:"id de un aviso: solo ese"`
	// Mapa entre proyectos de una organización.
	Map  bool     `json:"map,omitempty" jsonschema:"con solo la organización en project: quién usa a quién, orden de entrada y versiones distintas"`
	From []string `json:"from,omitempty" jsonschema:"con map: proyectos donde empieza un cambio; el orden trae esos y los que los usan"`
	// Filtros de los avisos.
	Severity string `json:"severity,omitempty" jsonschema:"avisos: critical, high, medium, low o unknown"`
	Path     string `json:"path,omitempty" jsonschema:"solo ese archivo de bloqueo"`
	License  string `json:"license,omitempty" jsonschema:"con list: solo los paquetes cuya licencia contiene ese texto; unknown, los que no la dicen"`
	Cursor   string `json:"cursor,omitempty" jsonschema:"cursor de la respuesta anterior"`
	// Revisar lo que cambia en las dependencias una propuesta o un @N.
	Proposal int    `json:"proposal,omitempty" jsonschema:"número de una propuesta: qué paquetes añade, quita o cambia y qué fallos trae o arregla"`
	Change   uint64 `json:"change,omitempty" jsonschema:"un @N: lo mismo para ese cambio"`
	Since    uint64 `json:"since,omitempty" jsonschema:"con change: todo lo cambiado desde ese @N anterior, por ejemplo desde la última versión"`
	// Quién depende del proyecto.
	Dependents bool `json:"dependents,omitempty" jsonschema:"qué otros proyectos que puedes ver tienen en sus archivos de bloqueo lo que este publica, y en qué versión"`
	textInput
	restInput // corte.go
}

type depStatus struct {
	Computed bool   `json:"computed"`
	Tx       uint64 `json:"tx"`
	Archived bool   `json:"archived"`
	Files    []struct {
		Path      string `json:"path"`
		Error     string `json:"error"`
		Truncated bool   `json:"truncated"`
	} `json:"files"`
	Database     map[string]time.Time `json:"database"`
	Missing      []string             `json:"missing"`
	Omitted      int                  `json:"omitted_alerts"`
	OmittedFiles int                  `json:"omitted_files"`
}

type depPackage struct {
	Ecosystem string `json:"ecosystem"`
	Name      string `json:"name"`
	Version   string `json:"version"`
	File      string `json:"file"`
	Direct    *bool  `json:"direct"`
	Dev       *bool  `json:"dev"`
	License   string `json:"license"`
	Declared  []struct {
		Manifest string `json:"manifest"`
		Spec     string `json:"spec"`
	} `json:"declared"`
}

type depAlert struct {
	ID        string   `json:"id"`
	State     string   `json:"state"`
	Ecosystem string   `json:"ecosystem"`
	Name      string   `json:"name"`
	Version   string   `json:"version"`
	VulnID    string   `json:"vuln_id"`
	Aliases   []string `json:"aliases"`
	Summary   string   `json:"summary"`
	URL       string   `json:"url"`
	Severity  string   `json:"severity"`
	FixedIn   string   `json:"fixed_in"`
	UpgradeTo string   `json:"upgrade_to"`
	ClosesAll bool     `json:"upgrade_closes_all"`
	SinceTx   uint64   `json:"since_tx"`
	Files     []string `json:"files"`
	Via       []string `json:"via"`
	Dismissed *struct {
		By     string `json:"by"`
		Reason string `json:"reason"`
	} `json:"dismissed"`
	ResolvedAt *time.Time `json:"resolved_at"`
}

var depSeverityNames = map[string]string{"critical": "crítica", "high": "alta", "medium": "media", "low": "baja"}

// depTags dice solo lo que el formato aclara.
func depTags(direct, dev *bool) string {
	var tags []string
	if direct != nil {
		if *direct {
			tags = append(tags, "directa")
		} else {
			tags = append(tags, "indirecta")
		}
	}
	if dev != nil && *dev {
		tags = append(tags, "desarrollo")
	}
	if len(tags) == 0 {
		return ""
	}
	return " (" + strings.Join(tags, ", ") + ")"
}

// dependencyReview es qué cambia una propuesta o un @N en las dependencias: GET …/dependencies/review.
func (s *session) dependencyReview(ctx context.Context, base string, in depsInput) (string, error) {
	if (in.Proposal > 0) == (in.Change > 0) || in.List || in.SBOM != "" || in.Alert != "" {
		return "", errors.New("para revisar un cambio di «proposal» o «change», uno solo, y sin list, sbom ni alert")
	}
	q := url.Values{}
	if in.Proposal > 0 {
		q.Set("proposal", strconv.Itoa(in.Proposal))
	} else {
		q.Set("change", strconv.FormatUint(in.Change, 10))
	}
	if in.Since > 0 {
		q.Set("since", strconv.FormatUint(in.Since, 10))
	}
	type fault struct {
		ID       string `json:"id"`
		Severity string `json:"severity"`
		Summary  string `json:"summary"`
		FixedIn  string `json:"fixed_in"`
		Version  string `json:"version"`
	}
	var d struct {
		Files   []string `json:"files"`
		Changes []struct {
			Path      string   `json:"path"`
			Ecosystem string   `json:"ecosystem"`
			Name      string   `json:"name"`
			From      []string `json:"from"`
			To        []string `json:"to"`
			Added     []fault  `json:"added"`
			Fixed     []fault  `json:"fixed"`
		} `json:"changes"`
		Faults  bool     `json:"faults"`
		Unread  []string `json:"unread"`
		NoBase  []string `json:"no_base"`
		Omitted int      `json:"omitted"`
	}
	if err := s.get(ctx, base+"/review?"+q.Encode(), &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(d.Files) == 0 && len(d.Unread) == 0 && d.Omitted == 0 {
		t.line("No toca ningún archivo de bloqueo que se lea.")
		return t.finish(), nil
	}
	t.line("%d paquete(s) cambian en %d archivo(s) de bloqueo.", len(d.Changes), len(d.Files))
	if !d.Faults {
		t.line("Los fallos conocidos solo los ve quien puede entrar cambios: aquí no se miraron.")
	}
	t.open()
	for _, c := range d.Changes {
		if t.b.Len() >= searchOutput {
			t.line("Por el tamaño de la respuesta faltan cambios: míralos en la web.")
			break
		}
		what := "cambia " + t.inline(strings.Join(c.From, ", "), 200) + " → " + t.inline(strings.Join(c.To, ", "), 200)
		switch {
		case len(c.From) == 0:
			what = "nuevo " + t.inline(strings.Join(c.To, ", "), 200)
		case len(c.To) == 0:
			what = "quitado " + t.inline(strings.Join(c.From, ", "), 200)
		}
		t.line("- %s %s: %s · %s", t.inline(c.Ecosystem, 40), t.inline(c.Name, 300), what, t.path(c.Path))
		for _, f := range c.Added {
			severity := depSeverityNames[f.Severity]
			if severity == "" {
				severity = "sin clasificar"
			}
			fix := "sin arreglo publicado"
			if f.FixedIn != "" {
				fix = "arreglado en " + t.inline(f.FixedIn, 128)
			}
			t.line("  TRAE [%s] %s en %s, %s: %s", severity, t.inline(f.ID, 80), t.inline(f.Version, 128), fix, t.inline(f.Summary, 300))
		}
		for _, f := range c.Fixed {
			t.line("  arregla %s (de %s): %s", t.inline(f.ID, 80), t.inline(f.Version, 128), t.inline(f.Summary, 300))
		}
	}
	for _, p := range d.Unread {
		t.line("No se leyó entero: %s", t.path(p))
	}
	t.close()
	if len(d.NoBase) > 0 {
		t.line("%s no cuenta como revisado: su base de fallos falta o tiene más de 48 horas.", t.inline(strings.Join(d.NoBase, ", "), 200))
	}
	if d.Omitted > 0 {
		t.line("Fuera de los topes: %d.", d.Omitted)
	}
	return t.finish(), nil
}

// dependents es quién tiene lo que el proyecto publica: GET …/dependencies/dependents.
func (s *session) dependents(ctx context.Context, base string, in depsInput) (string, error) {
	if in.List || in.SBOM != "" || in.Alert != "" || in.Proposal > 0 || in.Change > 0 {
		return "", errors.New("dependents va solo: sin list, sbom, alert, proposal ni change")
	}
	var d struct {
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
	}
	if err := s.get(ctx, base+"/dependents", &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(d.Packages) == 0 {
		t.line("Este proyecto no declara ningún paquete en sus manifiestos: no se puede saber quién depende de él por nombre.")
		return t.finish(), nil
	}
	t.open()
	for _, p := range d.Packages {
		t.line("Publica %s %s", t.inline(p.Ecosystem, 40), t.inline(p.Name, 300))
	}
	for _, x := range d.Dependents {
		if t.b.Len() >= searchOutput {
			t.line("Por el tamaño de la respuesta faltan dependientes: míralos en la web.")
			break
		}
		how := ""
		if x.Direct != nil && *x.Direct {
			how = " (directa)"
		} else if x.Direct != nil {
			how = " (indirecta)"
		}
		t.line("- %s: %s %s%s · %s", t.inline(x.Project, 200), t.inline(x.Name, 300), t.inline(x.Version, 128), how, t.path(x.File))
	}
	t.close()
	if len(d.Dependents) == 0 {
		t.line("Ningún otro proyecto de los que puedes ver lo tiene en sus archivos de bloqueo.")
	}
	if d.More || d.Partial {
		t.line("La lista puede estar incompleta por los topes.")
	}
	t.line("Es por nombre: un paquete público puede llamarse igual.")
	return t.finish(), nil
}

// orgPackageUse es dónde se usa un paquete: GET /api/v1/orgs/{org}/dependency-usage.
func (s *session) orgPackageUse(ctx context.Context, org string, in depsInput) (string, error) {
	if in.List || in.SBOM != "" || in.Release != "" || in.Alert != "" || in.State != "" || in.Severity != "" || in.Q != "" || in.Path != "" || in.Proposal > 0 || in.Change > 0 || in.Dependents {
		return "", errors.New("«package» va solo, con ecosystem, version y cursor")
	}
	q := url.Values{"limit": {"50"}, "name": {in.Package}}
	for k, v := range map[string]string{"ecosystem": in.Ecosystem, "version": in.Version, "cursor": in.Cursor} {
		if v != "" {
			q.Set(k, v)
		}
	}
	var uses page[struct {
		Project   string `json:"project"`
		Ecosystem string `json:"ecosystem"`
		Name      string `json:"name"`
		Version   string `json:"version"`
		File      string `json:"file"`
		Direct    *bool  `json:"direct"`
		Dev       *bool  `json:"dev"`
	}]
	if err := s.get(ctx, "/api/v1/orgs/"+url.PathEscape(org)+"/dependency-usage?"+q.Encode(), &uses); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(uses.Data) == 0 {
		t.line("Ningún archivo de bloqueo de los proyectos que puedes ver lo tiene.")
		return t.finish(), nil
	}
	t.open()
	for _, u := range uses.Data {
		t.line("- %s: %s %s %s%s · %s", t.inline(u.Project, 200), t.inline(u.Ecosystem, 40), t.inline(u.Name, 300), t.inline(u.Version, 128),
			depTags(u.Direct, u.Dev), t.path(u.File))
	}
	t.close()
	depMore(t, uses.Next)
	return t.finish(), nil
}

// orgDependencyMap es quién usa a quién en una organización: GET /api/v1/orgs/{org}/dependency-map.
func (s *session) orgDependencyMap(ctx context.Context, org string, in depsInput) (string, error) {
	if in.List || in.SBOM != "" || in.Release != "" || in.Alert != "" || in.State != "" || in.Severity != "" || in.Q != "" || in.Path != "" ||
		in.Proposal > 0 || in.Change > 0 || in.Dependents || in.Package != "" || in.Ecosystem != "" || in.Version != "" || in.Cursor != "" {
		return "", errors.New("«map» va solo, con from")
	}
	q := url.Values{}
	for _, v := range in.From {
		q.Add("from", v)
	}
	var d struct {
		Edges []struct {
			Project  string `json:"project"`
			Uses     string `json:"uses"`
			Packages []struct {
				Ecosystem string `json:"ecosystem"`
				Name      string `json:"name"`
				Spec      string `json:"spec"`
				Version   string `json:"version"`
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
	}
	if err := s.get(ctx, "/api/v1/orgs/"+url.PathEscape(org)+"/dependency-map?"+q.Encode(), &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	t.open()
	if len(d.Edges) == 0 {
		t.line("No consta que ningún proyecto que puedes leer use un paquete de otro.")
	}
	for _, e := range d.Edges {
		if t.b.Len() >= searchOutput {
			t.line("Por el tamaño de la respuesta faltan relaciones: míralas en la web.")
			break
		}
		var uses []string
		for _, p := range e.Packages {
			v := p.Spec
			if v == "" {
				v = p.Version
			}
			uses = append(uses, strings.TrimSpace(t.inline(p.Name, 200)+" "+t.inline(v, 80)))
		}
		how := ""
		switch {
		case e.ImportFiles > 0:
			how = fmt.Sprintf(" · importado en %d archivo(s)", e.ImportFiles)
		case e.ImportsComplete:
			how = " · declarado, sin importaciones vistas"
		}
		if e.Ambiguous {
			how += " · el nombre lo publica más de un proyecto"
		}
		t.line("- %s usa %s: %s%s", t.inline(e.Project, 200), t.inline(e.Uses, 200), clip(strings.Join(uses, ", "), 600), how)
	}
	if len(d.Order) > 0 {
		t.line("Orden de entrada (lo de un mismo paso puede ir a la vez):")
	}
	for _, o := range d.Order {
		if t.b.Len() >= searchOutput {
			break
		}
		cycle := ""
		if o.Cycle {
			cycle = " (CICLO: se usan en círculo)"
		}
		t.line("%d. %s%s", o.Level+1, t.inline(strings.Join(o.Projects, ", "), 600), cycle)
	}
	if len(d.Versions) > 0 {
		t.line("Declarados con versiones distintas:")
	}
	for _, v := range d.Versions {
		if t.b.Len() >= searchOutput {
			t.line("Por el tamaño de la respuesta faltan paquetes: míralos en la web.")
			break
		}
		var list []string
		for _, u := range v.Declared {
			item := t.inline(u.Project, 200) + " " + t.inline(u.Spec, 80)
			if u.Version != "" && u.Version != u.Spec {
				item += " (bloqueada " + t.inline(u.Version, 80) + ")"
			}
			list = append(list, item)
		}
		t.line("- %s %s: %s", t.inline(v.Ecosystem, 40), t.inline(v.Name, 300), clip(strings.Join(list, "; "), 800))
	}
	t.close()
	for _, p := range d.Partial {
		t.line("%s", t.inline(p, 300))
	}
	t.line("Se cruza por nombre de paquete: uno público puede llamarse igual.")
	return t.finish(), nil
}

// orgDependencies son los avisos abiertos de toda una organización: GET /api/v1/orgs/{org}/dependency-alerts.
func (s *session) orgDependencies(ctx context.Context, org string, in depsInput) (string, error) {
	if in.License != "" || in.List || in.SBOM != "" || in.Release != "" || in.Alert != "" || in.State != "" || in.Q != "" || in.Path != "" || in.Proposal > 0 || in.Change > 0 || in.Dependents {
		return "", errors.New("de una organización solo salen los avisos abiertos: para list, q, state, sbom o alert di organización/proyecto")
	}
	q := url.Values{"limit": {"30"}}
	if in.Cursor != "" {
		q.Set("cursor", in.Cursor)
	}
	if in.Severity != "" {
		q.Set("severity", in.Severity)
	}
	var as page[struct {
		Project  string `json:"project"`
		ID       string `json:"id"`
		Severity string `json:"severity"`
		Name     string `json:"name"`
		Version  string `json:"version"`
		VulnID   string `json:"vuln_id"`
		Summary  string `json:"summary"`
		FixedIn  string `json:"fixed_in"`
		SinceTx  uint64 `json:"since_tx"`
	}]
	if err := s.get(ctx, "/api/v1/orgs/"+url.PathEscape(org)+"/dependency-alerts?"+q.Encode(), &as); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(as.Data) == 0 {
		t.line("Ningún aviso abierto en lo ya revisado de los proyectos en los que puedes entrar cambios.")
		return t.finish(), nil
	}
	t.open()
	for _, a := range as.Data {
		severity := depSeverityNames[a.Severity]
		if severity == "" {
			severity = "sin clasificar"
		}
		fix := "sin arreglo publicado"
		if a.FixedIn != "" {
			fix = "arreglado en " + t.inline(a.FixedIn, 128)
		}
		t.line("- [%s] %s: %s %s · %s · %s · desde @%d · aviso %s", severity, t.inline(a.Project, 200), t.inline(a.Name, 300), t.inline(a.Version, 128),
			fix, t.inline(a.VulnID, 80), a.SinceTx, t.inline(a.ID, 40))
		if a.Summary != "" {
			t.line("  %s", t.inline(a.Summary, 300))
		}
	}
	t.close()
	t.line("Para arreglar uno, pide ese proyecto con alert=<id>: dice en qué archivo, por dónde llega y a qué versión subir.")
	depMore(t, as.Next)
	return t.finish(), nil
}

func (s *session) dependencies(ctx context.Context, in depsInput) (string, error) {
	if org := strings.TrimSpace(in.Project); isOrgName(org) && !strings.Contains(org, ".") {
		if in.Map || len(in.From) > 0 {
			return s.orgDependencyMap(ctx, org, in)
		}
		if in.Package != "" {
			return s.orgPackageUse(ctx, org, in)
		}
		return s.orgDependencies(ctx, org, in)
	}
	if in.Package != "" || in.Ecosystem != "" || in.Version != "" || in.Map || len(in.From) > 0 {
		return "", errors.New("package, ecosystem, version, map y from piden solo la organización en «project»")
	}
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	base += "/dependencies"
	if in.License != "" && !in.List {
		return "", errors.New("«license» va con list")
	}
	if in.Release != "" && in.SBOM == "" {
		return "", errors.New("«release» va con sbom")
	}
	if in.SBOM != "" && (in.Proposal > 0 || in.Since > 0 || in.Dependents) {
		return "", errors.New("sbom va solo, o con change o release")
	}
	if in.SBOM == "" && (in.Proposal > 0 || in.Change > 0) {
		return s.dependencyReview(ctx, base, in)
	}
	if in.Dependents {
		return s.dependents(ctx, base, in)
	}
	t := newText(ctx, in.textInput)
	q := url.Values{"limit": {"30"}}
	if in.Cursor != "" {
		q.Set("cursor", in.Cursor)
	}
	if in.SBOM != "" {
		params := url.Values{"format": {in.SBOM}}
		if in.Change > 0 {
			params.Set("change", strconv.FormatUint(in.Change, 10))
		}
		if in.Release != "" {
			params.Set("release", in.Release)
		}
		where := base + "/sbom?" + params.Encode()
		var doc json.RawMessage
		if err := s.get(ctx, where, &doc); err != nil {
			return "", err
		}
		if len(doc) > maxSBOM {
			return "", errors.New("el SBOM ocupa " + strconv.Itoa(len(doc)) + " bytes: bájalo de " + where + " con tu token")
		}
		t.open() // los nombres de los paquetes los escribió quien entró el archivo de bloqueo
		t.code(string(doc), maxSBOM)
		t.close()
		return t.finish(), nil
	}

	if in.Alert != "" {
		id, err := depAlertID(in.Alert)
		if err != nil {
			return "", err
		}
		var a depAlert
		if err := s.get(ctx, base+"/alerts/"+id, &a); err != nil {
			return "", err
		}
		t.open()
		depAlertText(t, a)
		if a.URL != "" {
			t.line("  %s", t.inline(a.URL, 300))
		}
		t.close()
		if a.State == "open" {
			s.depOpenNext(ctx, t, base, in.Project, a.FixedIn != "")
		}
		return t.finish(), nil
	}

	var st depStatus
	if err := s.get(ctx, base+"/status", &st); err != nil {
		return "", err
	}
	if !st.Computed && len(st.Files) == 0 {
		if st.Archived {
			t.line("%s: el proyecto está archivado y no tiene las dependencias calculadas.", in.Project)
			return t.finish(), nil
		}
		t.line("%s: las dependencias todavía no se calcularon. Vuelve en unos minutos.", in.Project)
		return t.finish(), nil
	}
	t.line("%s: calculado en @%d, %d archivos de bloqueo.", in.Project, st.Tx, len(st.Files))
	if st.Archived {
		var compared time.Time // la más vieja de las bases con las que se comparó
		for _, at := range st.Database {
			if compared.IsZero() || at.Before(compared) {
				compared = at
			}
		}
		t.line("Proyecto archivado: ya no se recalcula y los fallos publicados después no se revisan.")
		if !compared.IsZero() {
			t.line("Se comparó con la base de fallos descargada el %s UTC.", day(compared))
		}
	}
	switch {
	case len(st.Missing) > 0 && st.Archived:
		t.line("No se revisó %s con ninguna base de fallos: que no salgan avisos de esos paquetes no dice nada.", t.inline(strings.Join(st.Missing, ", "), 200))
	case len(st.Missing) > 0:
		t.line("Aún no se ha revisado %s: que no salgan avisos de esos paquetes no dice nada.", t.inline(strings.Join(st.Missing, ", "), 200))
	case len(st.Database) == 0:
		t.line("No hay base de fallos: que no salgan avisos no dice nada.")
	}
	if st.OmittedFiles > 0 {
		t.line("Hay más archivos de bloqueo: %d fuera del tope, sin revisar.", st.OmittedFiles)
	}
	for _, f := range st.Files {
		if f.Truncated {
			t.open()
			t.line("%s: hay más paquetes de los que se leen; el resto no se revisa.", t.path(f.Path))
			t.close()
		}
	}

	if in.List {
		if in.Q != "" {
			q.Set("q", in.Q)
		}
		if in.Path != "" {
			q.Set("file", in.Path)
		}
		if in.License != "" {
			q.Set("license", in.License)
		}
		q.Set("declared", "true")
		var ps page[depPackage]
		if err := s.get(ctx, base+"?"+q.Encode(), &ps); err != nil {
			return "", err
		}
		t.open()
		for _, f := range st.Files {
			if f.Error != "" {
				t.line("No se leyó %s: %s", t.path(f.Path), t.inline(f.Error, 200))
			}
		}
		for _, p := range ps.Data {
			version := t.inline(p.Version, 128)
			if p.Version == "" {
				version = "(sin bloqueo)"
			}
			license := ""
			if p.License != "" {
				license = " · licencia " + t.inline(p.License, 200)
			}
			t.line("- %s %s %s%s · %s%s", t.inline(p.Ecosystem, 40), t.inline(p.Name, 300), version, depTags(p.Direct, p.Dev), t.path(p.File), license)
			for _, d := range p.Declared[:min(len(p.Declared), 5)] {
				t.line("  declarada %s en %s", orDash(t.inline(d.Spec, 120)), t.path(d.Manifest))
			}
		}
		t.close()
		if len(ps.Data) == 0 {
			t.line("Ningún paquete.")
		}
		depMore(t, ps.Next)
		return t.finish(), nil
	}

	if in.State != "" {
		q.Set("state", in.State)
	}
	if in.Severity != "" {
		q.Set("severity", in.Severity)
	}
	if in.Path != "" {
		q.Set("file", in.Path)
	}
	if st.Omitted > 0 {
		t.line("Se guardan los avisos más graves hasta el tope; %d fallos menos graves quedan fuera.", st.Omitted)
	}
	var as page[depAlert]
	if err := s.get(ctx, base+"/alerts?"+q.Encode(), &as); err != nil {
		return "", fmt.Errorf("%s: calculado en @%d, pero no se pudieron leer los avisos: %w", in.Project, st.Tx, err)
	}
	if len(as.Data) == 0 {
		t.line("Ningún aviso.")
		return t.finish(), nil
	}
	t.open()
	for _, a := range as.Data {
		depAlertText(t, a)
	}
	t.close()
	if in.State == "" || in.State == "open" {
		t.line("Cómo arreglar uno y comprobar que quedó cerrado: alert=<id>. Los avisos en la web: %s/dependencias", s.projectPage(in.Project))
	}
	depMore(t, as.Next)
	return t.finish(), nil
}

func depAlertText(t *text, a depAlert) {
	severity := depSeverityNames[a.Severity]
	if severity == "" {
		severity = "sin clasificar"
	}
	fix := "sin arreglo publicado"
	if a.FixedIn != "" {
		to := a.FixedIn
		if a.UpgradeTo != "" {
			to = a.UpgradeTo
		}
		fix = "subir a " + t.inline(to, 128)
		if a.State == "open" && !a.ClosesAll {
			fix += " (no cierra todos: queda un fallo del paquete sin arreglo publicado)"
		}
	}
	ids := t.inline(a.VulnID, 80)
	if len(a.Aliases) > 0 {
		ids += " (" + t.inline(strings.Join(a.Aliases, ", "), 160) + ")"
	}
	t.line("- [%s] %s %s %s: %s · %s · desde @%d · aviso %s (%s)", severity, t.inline(a.Ecosystem, 40), t.inline(a.Name, 300),
		t.inline(a.Version, 128), fix, ids, a.SinceTx, t.inline(a.ID, 40), t.inline(enClaro(a.State), 20))
	if a.Summary != "" {
		t.line("  %s", t.inline(a.Summary, 300))
	}
	var files []string
	for _, f := range a.Files {
		files = append(files, t.path(f))
	}
	if len(files) > 0 {
		t.line("  en %s", clip(strings.Join(files, ", "), 600))
	}
	if len(a.Via) > 1 {
		t.line("  llega por %s", t.inline(strings.Join(a.Via, " → "), 600))
	}
	if a.ResolvedAt != nil {
		t.line("  arreglado: dejó de estar en el tronco el %s", a.ResolvedAt.UTC().Format("2006-01-02 15:04 UTC"))
	}
	if d := a.Dismissed; d != nil {
		t.line("  descartado por %s: %s", orDash(t.inline(d.By, 80)), t.inline(d.Reason, 500))
	}
}

// depOpenNext dice, bajo un aviso abierto, hasta dónde está calculado, cómo arreglarlo y comprobarlo y quién lo descarta.
func (s *session) depOpenNext(ctx context.Context, t *text, base, project string, fixable bool) {
	var st depStatus
	s.drop()
	err := s.get(ctx, base+"/status", &st)
	if err == nil && st.Archived {
		t.line("Proyecto archivado: se calculó en @%d y ya no se recalcula. Para arreglarlo hay que reabrirlo.", st.Tx)
		return
	}
	if err == nil && st.Computed {
		t.line("Calculado en @%d: un arreglo que entró después todavía no cuenta (vuelve en unos minutos).", st.Tx)
	}
	if fixable {
		t.line("Para arreglarlo: sube la versión en el manifiesto (con list=true y q=<paquete> sale cuál lo pide y quién depende de él) y rehaz el archivo de bloqueo con la herramienta del lenguaje, no a mano. Antes de entrar, proposal=N dice qué arregla y qué trae; ya en el tronco, repite este alert hasta que salga resuelto.")
	}
	t.line("Si no hay que arreglarlo, lo decide quien mantiene el proyecto (triage_dependency_alert, solo si te lo pidieron): %s/dependencias", s.projectPage(project))
}

// projectPage es la dirección del proyecto en la web, para dársela a una persona.
func (s *session) projectPage(project string) string {
	return strings.TrimRight(s.d.Origin, "/") + "/" + strings.Trim(strings.TrimSpace(project), "/")
}

// personDecides añade a un «no puedes» de la API la página donde lo decide una persona.
func (s *session) personDecides(err error, project, page string) error {
	var refused *apiError
	if errors.As(err, &refused) && refused.Status == http.StatusForbidden {
		return fmt.Errorf("%w Quien mantiene el proyecto lo decide en %s/%s", err, s.projectPage(project), page)
	}
	return err
}

// depAlertID es el id de un aviso listo para ir en la ruta.
func depAlertID(s string) (string, error) {
	id := strings.TrimSpace(s)
	if id == "" || id == "." || id == ".." || strings.ContainsAny(id, "/?#%") {
		return "", errors.New("«alert» es el id que sale en dependencies")
	}
	return url.PathEscape(id), nil
}

func depMore(t *text, cursor string) {
	if cursor != "" {
		t.line("(hay más: repite con cursor=%s)", cursor)
	}
}

type depTriageInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Alert   string `json:"alert" jsonschema:"id del aviso, tal como sale en dependencies"`
	Action  string `json:"action" jsonschema:"dismiss (descartar) o reopen (reabrir)"`
	Reason  string `json:"reason,omitempty" jsonschema:"con dismiss: por qué no hay que arreglarlo, hasta 500 caracteres"`
}

func (s *session) triageDependencyAlert(ctx context.Context, in depTriageInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	id, err := depAlertID(in.Alert)
	if err != nil {
		return "", err
	}
	path := base + "/dependencies/alerts/" + id
	switch in.Action {
	case "dismiss":
		if strings.TrimSpace(in.Reason) == "" {
			return "", errors.New("descartar pide «reason»")
		}
		if err := s.post(ctx, path+"/dismiss", map[string]string{"reason": in.Reason}, nil); err != nil {
			return "", s.personDecides(err, in.Project, "dependencias")
		}
		return s.dice("Aviso descartado. Queda con tu motivo y en la auditoría."), nil
	case "reopen":
		if err := s.post(ctx, path+"/reopen", nil, nil); err != nil {
			return "", s.personDecides(err, in.Project, "dependencias")
		}
		return s.dice("Aviso reabierto."), nil
	}
	return "", errors.New("«action» es dismiss o reopen")
}
