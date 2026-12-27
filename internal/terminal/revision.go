package terminal

// Lo que pasa después del land: el tronco, su conversación, las revisiones, las aprobaciones de zona y los avisos.

import (
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"jighub/internal/avisoref"
	"jighub/internal/declarado"
	"jighub/internal/firmado"
	"jighub/internal/terminalid"
)

// quien enseña la cuenta de cada jighub en el que se ha entrado. Con --servidor, con --json o con una sola sesión, solo la
// de la orden.
func (p *peticion) quien() error {
	if _, pedido := p.valores["servidor"]; pedido || p.json() || p.fija != nil {
		return p.quienEnEste()
	}
	hay, err := p.alm.guardadas()
	if err != nil {
		return err
	}
	if len(hay) < 2 {
		return p.quienEnEste()
	}
	aqui, err := p.servidorDeLaCarpeta()
	if err != nil {
		return err
	}
	defer func() { p.elegida = nil }()
	var primero error
	bien := 0
	for _, g := range hay {
		if g.err != nil {
			p.di("%s: %s", g.alm.dir, g.err.Error())
			primero = g.err
			continue
		}
		p.elegida = &g.alm
		if g.s.Servidor == aqui {
			p.di("En esta carpeta:")
		}
		if err := p.quienEnEste(); err != nil {
			p.di("%s: %s", g.s.Servidor, linea(err.Error()))
			if primero == nil {
				primero = err
			}
			continue
		}
		bien++
	}
	if bien == 0 {
		return primero
	}
	return nil
}

func (p *peticion) quienEnEste() error {
	s, err := p.sesionVigente("")
	if err != nil {
		return err
	}
	return leer(p, "/api/v1/user", nil, func(u cuenta) {
		p.di("@%s (%s) en %s", linea(u.Handle), linea(u.Kind), s.Servidor)
		if r := u.Responsible; r != nil && r.Handle != "" { // a quién pedir un permiso, un rol o un token nuevo
			quien := "@" + linea(r.Handle)
			if r.Kind == "org" {
				quien = p.tr("la organización ") + linea(r.Handle)
			}
			p.di("Responde por ti: %s. A quien responde por ti se le pide un rol, un permiso o un token nuevo.", quien)
		}
		if len(u.Orgs) > 0 { // es donde se crea un proyecto: «proyecto crear ORG/NOMBRE»
			var orgs []string
			for _, o := range u.Orgs {
				orgs = append(orgs, o.Slug+" ("+p.enClaroRol(o.Role)+")")
			}
			p.di("Organizaciones: %s", linea(strings.Join(orgs, ", ")))
		}
		p.loNoLeido(u.Incomplete)
		if u.Token == nil {
			return
		}
		p.di("Permisos: %s", linea(strings.Join(u.Token.Permissions, " ")))
		if len(u.Token.Environments) > 0 {
			p.di("Despliega solo en: %s", linea(strings.Join(u.Token.Environments, " ")))
		}
		if n := len(u.Token.ProjectIDs); n > 0 {
			p.di("Proyectos a los que llega: %d.", n)
		}
		if !u.Token.ExpiresAt.IsZero() && s.Clase == claseToken {
			p.di("El token vence el %s.", fecha(u.Token.ExpiresAt))
		}
	})
}

func (p *peticion) avisos() error {
	q, err := p.pagina()
	if err != nil {
		return err
	}
	if p.marcas["hechos"] {
		q.Set("done", "true")
	}
	if p.marcas["pospuestos"] {
		q.Set("snoozed", "true")
	}
	if p.marcas["guardados"] {
		q.Set("saved", "true")
	}
	if p.marcas["no-leidos"] {
		q.Set("unread", "true")
	}
	if v := p.valores["tipo"]; v != "" {
		q.Set("type", v)
	}
	if v := p.valores["proyecto"]; v != "" {
		if !reProyecto.MatchString(v) {
			return uso("--proyecto se escribe organización/proyecto.")
		}
		q.Set("project", v)
	}
	type aviso struct {
		ID      string `json:"id"`
		Kind    string `json:"kind"`
		Urgency string `json:"urgency"`
		State   string `json:"state"`
		Title   string `json:"title"`
		Body    string `json:"body"`
		URL     string `json:"url"`
		Project string `json:"project"`
		Count   int    `json:"count"`
		Saved   bool   `json:"saved"`
		// SnoozedUntil solo viene en los pospuestos.
		SnoozedUntil *time.Time `json:"snoozed_until"`
	}
	vacio := p.tr("No tienes avisos sin atender.")
	if p.marcas["no-leidos"] || p.marcas["guardados"] || p.valores["tipo"] != "" || p.valores["proyecto"] != "" {
		vacio = p.tr("No hay avisos con ese filtro.")
	}
	return lista(p, "/api/v1/user/notifications", q, vacio, func(a aviso) {
		veces := ""
		if a.Count > 1 {
			veces = "x" + strconv.Itoa(a.Count)
		}
		marcas := ""
		if a.Saved {
			marcas = p.tr("(guardado)")
		}
		if a.SnoozedUntil != nil {
			marcas = partes(marcas, p.tr("(pospuesto hasta ")+fecha(*a.SnoozedUntil)+")")
		}
		p.di("[%s] %s", linea(a.ID), partes(p.enClaro(a.Urgency), linea(p.claseDeAviso(a.Kind)), p.enClaro(a.State), linea(a.Project), linea(a.Title), veces, marcas))
		// El texto es lo que dice de qué va (una mención solo lo lleva aquí): su primera parte, para filtrar sin abrir.
		if t := []rune(linea(a.Body)); len(t) > 200 {
			p.di("  %s…", string(t[:200]))
		} else if len(t) > 0 {
			p.di("  %s", string(t))
		}
		if a.URL != "" {
			p.di("  %s", linea(a.URL))
		}
		p.abrelo(a.URL)
	})
}

// abrelo dice con qué orden se abre lo que cuenta un aviso, si la hay.
func (p *peticion) abrelo(enlace string) {
	if orden, _ := avisoref.Open(enlace); orden != "" {
		p.di("  Ábrelo: %s %s", terminalid.Nombre, orden)
	}
}

// avisoMarca cambia el estado de un aviso propio.
func (p *peticion) avisoMarca(estado string) error {
	if strings.Contains(p.args[0], ",") {
		return p.avisoLote(map[string]any{"state": estado})
	}
	n, err := p.idArg(0)
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPut, "/api/v1/user/notifications/"+n, nil, map[string]any{"state": estado},
		func(r struct {
			State string `json:"state"`
		}) {
			p.di("Aviso %s: %s.", n, p.enClaro(r.State))
		})
}

func (p *peticion) avisoHecho() error { return p.avisoMarca("hecha") }
func (p *peticion) avisoVisto() error { return p.avisoMarca("vista") }

// ---- tronco ----

func (p *peticion) cambioRuta() (string, error) {
	base, err := p.proyecto(0)
	if err != nil {
		return "", err
	}
	n, err := p.cambioArg(1)
	return base + "/changes/" + n, err
}

type cambio struct {
	Tx        uint64    `json:"tx"`
	Kind      string    `json:"kind"`
	Agent     string    `json:"agent"`
	Motive    string    `json:"motive"`
	Task      string    `json:"task"`
	Files     int       `json:"files"`
	CreatedAt time.Time `json:"created_at"`
	Review    string    `json:"review"`
	Comments  int       `json:"comments"`
	// Area va solo con «cambios --sin-llevar».
	Area string `json:"area"`
	// Paths va solo con «cambios --archivos».
	Paths []struct {
		Path string `json:"path"`
		Op   string `json:"op"`
	} `json:"paths"`
	PathsTotal       int `json:"paths_total"`
	declarado.Campos     // solo en un cambio subido con jig
	firmado.Otros        // en lo unido desde una propuesta
}

func (p *peticion) cambios() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	if len(p.args) > 1 || p.valores["simbolo"] != "" { // cambios_debajo.go
		return p.cambiosDebajo(base)
	}
	if p.marcas["todo"] || p.valores["sin-agente"] != "" {
		return uso("--todo y --sin-agente van con rutas o --simbolo.")
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	for marca, param := range map[string]string{"agente": "agent", "persona": "human", "ruta": "path", "desde": "since", "hasta": "until", "etiqueta": "label", "sin-llevar": "missing_in", "area": "area", "tarea": "task", "tronco": "trunk", "tipo": "kind", "revision": "review"} {
		if v := p.valores[marca]; v != "" {
			q.Set(param, v)
		}
	}
	if p.marcas["archivos"] {
		q.Set("paths", "true")
	}
	vacio := p.tr("No hay cambios.")
	if ruta := p.valores["ruta"]; ruta != "" { // una ruta mal escrita no da error: solo no tiene historia
		vacio += "\n" + p.pistaRuta(p.args[0], ruta)
	}
	err = lista(p, base+"/changes", q, vacio, func(c cambio) {
		p.di("%s", partes("@"+n10(c.Tx), fecha(c.CreatedAt), linea(c.Junto(c.Agent)), p.motivoCorto(c.Motive), p.enClaraF(c.Review), p.deQueEs(c.Area), strings.TrimSpace(c.Marcas())))
		for _, f := range c.Paths {
			p.di("  %s", partes(linea(f.Op), linea(f.Path)))
		}
		if more := c.PathsTotal - len(c.Paths); more > 0 {
			p.di("  y %d archivo(s) más", more)
		}
	})
	if err == nil && p.valores["tronco"] == "" && !p.json() {
		p.nombreDeAntes(base, p.valores["ruta"])
	}
	return err
}

// deQueEs dice en palabras el `area` de un cambio que le falta a un tronco.
func (p *peticion) deQueEs(area string) string {
	switch area {
	case "program":
		return p.tr("toca el programa")
	case "tests":
		return p.tr("solo pruebas")
	case "docs":
		return p.tr("solo documentación")
	}
	return ""
}

type diffAPI struct {
	Files []struct {
		Path   string `json:"path"`
		Op     string `json:"op"`
		Note   string `json:"note"`
		Diff   string `json:"diff"`
		Hidden int    `json:"hidden_lines"`
		Only   bool   `json:"space_only"`
	} `json:"files"`
}

func (p *peticion) cambioVer() error {
	ruta, err := p.cambioRuta()
	if err != nil {
		return err
	}
	archivo, delArchivo := p.valores["archivo"]
	q := url.Values{}
	p.troncoLeido(q)
	recortado, err := p.recorte(q)
	if err != nil {
		return err
	}
	if p.marcas["diff"] || delArchivo || recortado {
		if delArchivo {
			q.Set("path", archivo)
		}
		return leer(p, ruta+"/diff", q, func(d diffAPI) {
			if delArchivo && len(d.Files) == 0 {
				p.di("%s no está entre los archivos que cambió.", linea(archivo))
			}
			for _, f := range d.Files {
				p.di("%s", partes(linea(f.Op), linea(f.Path), linea(f.Note), p.notaEspacios(f.Hidden, f.Only)))
				p.diff(f.Diff)
			}
		})
	}
	if p.json() {
		return leer(p, ruta, q, p.cambioFicha)
	}
	return p.cambioEntero(ruta, q) // cambio_ficha.go
}

func (p *peticion) cambioComentarios() error {
	ruta, err := p.cambioRuta()
	if err != nil {
		return err
	}
	return p.conversacion(ruta)
}

func (p *peticion) cambioComentar() error {
	ruta, err := p.cambioRuta()
	if err != nil {
		return err
	}
	return p.comentar(ruta)
}

// ---- revisiones ----

func (p *peticion) revisiones() error {
	ruta, err := p.cambioRuta()
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	type revision struct {
		ID          string    `json:"id"`
		State       string    `json:"state"`
		Reviewer    string    `json:"reviewer"`
		Kind        string    `json:"kind"`
		Responsible string    `json:"responsible"`
		Body        string    `json:"body"`
		CreatedAt   time.Time `json:"created_at"`
		Open        bool      `json:"open"`
		Resolution  string    `json:"resolution"`
		WithdrawnAt string    `json:"withdrawn_at"`
	}
	return lista(p, ruta+"/reviews", q, p.tr("Ese cambio no tiene revisiones."), func(r revision) {
		abierta := ""
		if r.Open {
			abierta = p.tr("abierto")
		}
		if r.WithdrawnAt != "" {
			abierta = p.tr("retirado, no cuenta")
		}
		p.di("%s", partes(p.enClaro(r.State), arroba(r.Reviewer), p.deAgente(r.Kind, r.Responsible), fecha(r.CreatedAt), abierta, linea(r.ID)))
		p.cuerpo(r.Body)
		if r.Resolution != "" {
			p.di("  Resuelto: %s", linea(r.Resolution))
		}
	})
}

func (p *peticion) revisar() error {
	ruta, err := p.cambioRuta()
	if err != nil {
		return err
	}
	ok, reparo := p.marcas["ok"], p.marcas["reparo"]
	if p.marcas["retirar"] {
		_, texto := p.valores["texto"]
		_, deArchivo := p.valores["texto-de"]
		if ok || reparo || texto || deArchivo {
			return uso("--retirar va solo.")
		}
		return hecho(p, http.MethodDelete, ruta+"/reviews", nil, nil, func(struct{}) { p.di("Visto bueno retirado: queda en la historia como retirado.") })
	}
	if ok == reparo {
		return uso("Di qué viste: --ok, --reparo o --retirar (uno de los tres).")
	}
	texto, err := p.texto("texto", reparo)
	if err != nil {
		return err
	}
	in := map[string]string{"state": "ok", "body": texto}
	if reparo {
		in["state"] = "concern"
	}
	type hecha struct {
		ID    string `json:"id"`
		State string `json:"state"`
	}
	return hecho(p, http.MethodPost, ruta+"/reviews", nil, in, func(h hecha) { p.di("Revisión guardada (%s): %s", p.enClaraF(h.State), linea(h.ID)) })
}

func (p *peticion) revisionResolver() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	id, err := p.idArg(1)
	if err != nil {
		return err
	}
	texto, err := p.texto("texto", true)
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPost, base+"/reviews/"+url.PathEscape(id)+"/resolve", nil, map[string]string{"resolution": texto},
		func(struct{}) { p.di("Reparo resuelto.") })
}

// ---- aprobaciones de zona ----

func (p *peticion) aprobaciones() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	type aprobacion struct {
		ID         string   `json:"id"`
		State      string   `json:"state"`
		Agent      string   `json:"agent"`
		Motive     string   `json:"motive"`
		Zones      []string `json:"zones"`
		BaseTx     uint64   `json:"base_tx"`
		FilesTotal int      `json:"files_total"`
		Paths      []struct {
			Path   string `json:"path"`
			Op     string `json:"op"`
			Secret bool   `json:"secret_like"`
		} `json:"paths"`
		Decision *struct {
			By     string `json:"by"`
			Human  string `json:"human"`
			Reason string `json:"reason"`
		} `json:"decision"`
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	if v := p.valores["tronco"]; v != "" {
		q.Set("trunk", v)
	}
	vacio := p.tr("No hay nada esperando aprobación.")
	switch estado := p.valores["estado"]; estado {
	case "":
		q.Set("state", "pending") // las decididas no esperan nada
	case "pending", "approved", "landed", "rejected", "blocked":
		q.Set("state", estado)
		vacio = p.tr("No hay cambios retenidos con ese estado.")
	case "todas":
		vacio = p.tr("Ningún cambio ha quedado retenido.")
	default:
		return uso("--estado es pending, approved, landed, rejected, blocked o todas.")
	}
	return lista(p, base+"/approvals", q, vacio, func(a aprobacion) {
		p.di("%s", partes(linea(a.ID), p.enClaro(a.State), linea(a.Agent), p.motivoCorto(a.Motive), p.tr("sobre @")+n10(a.BaseTx), p.tr("zonas: ")+linea(strings.Join(a.Zones, " "))))
		for _, f := range a.Paths {
			secreto := ""
			if f.Secret {
				secreto = p.tr("(parece un secreto)")
			}
			p.di("  %s", partes(linea(f.Op), linea(f.Path), secreto))
		}
		if resto := a.FilesTotal - len(a.Paths); resto > 0 {
			p.di("  y %d archivos más", resto)
		}
		if d := a.Decision; d != nil {
			quien := d.Human
			if quien == "" {
				quien = d.By
			}
			p.di("  Decidió %s. %s", linea(quien), linea(d.Reason))
		}
	})
}

func (p *peticion) aprobacionRuta() (string, error) {
	base, err := p.proyecto(0)
	if err != nil {
		return "", err
	}
	id, err := p.idArg(1)
	return base + "/approvals/" + url.PathEscape(id), err
}

// delTronco es la consulta de --tronco; nil, el principal.
func (p *peticion) delTronco() url.Values {
	if v := p.valores["tronco"]; v != "" {
		return url.Values{"trunk": {v}}
	}
	return nil
}

func (p *peticion) aprobar() error {
	ruta, err := p.aprobacionRuta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPost, ruta+"/approve", p.delTronco(), nil, func(struct{}) { p.di("Aprobado.") })
}

func (p *peticion) rechazar() error {
	ruta, err := p.aprobacionRuta()
	if err != nil {
		return err
	}
	motivo := p.valores["motivo"]
	if strings.TrimSpace(motivo) == "" {
		return uso("Falta --motivo.")
	}
	return hecho(p, http.MethodPost, ruta+"/reject", p.delTronco(), map[string]string{"reason": motivo}, func(struct{}) { p.di("Rechazado.") })
}

// ---- versiones ----

type version struct {
	Discussion *struct {
		Number int    `json:"number"`
		URL    string `json:"url"`
	} `json:"discussion"`
	Reactions []struct {
		Emoji string `json:"emoji"`
		Count int    `json:"count"`
	} `json:"reactions"`
	Tag        string    `json:"tag"`
	Title      string    `json:"title"`
	State      string    `json:"state"`
	Prerelease bool      `json:"prerelease"`
	Tx         uint64    `json:"tx"`
	Trunk      string    `json:"trunk"`
	Marked     bool      `json:"marked_latest"`
	Published  time.Time `json:"published_at"`
	URL        string    `json:"url"`
	Notes      string    `json:"notes"`
	Visto      string    `json:"text_version"`
	PublishAt  time.Time `json:"publish_at"`
	ClosesAtIt bool      `json:"publish_closes_milestone"`
	PublishErr string    `json:"publish_error"`
	Withdrawn  string    `json:"withdrawn_reason"`
	// Al publicar con --cerrar-hito.
	MilestoneClosed string `json:"milestone_closed"`
	MilestoneError  string `json:"milestone_error"`
	Assets          []struct {
		Name        string    `json:"name"`
		State       string    `json:"state"`
		Size        int64     `json:"size"`
		DownloadURL string    `json:"download_url"`
		SHA256      string    `json:"sha256"`
		Downloads   int64     `json:"downloads"`
		BuiltAt     time.Time `json:"built_at"`
		UploadedBy  string    `json:"uploaded_by"`
	} `json:"assets"`
	SHA256SumsURL string `json:"sha256sums_url"`
}

func (p *peticion) versionLinea(v version) {
	previa := ""
	if v.Prerelease {
		previa = p.tr("previa")
	}
	fijada := ""
	if v.Marked {
		fijada = p.tr("fijada como última")
	}
	retirada := ""
	if v.Withdrawn != "" {
		retirada = p.tr("retirada")
	}
	p.di("%s", partes(linea(v.Tag), p.enClaraF(v.State), previa, fijada, retirada, v.en(), fecha(v.Published), linea(v.Title)))
}

// en escribe el @N de la versión: `@12` en principal y `v1@3` en el tronco de una versión.
func (v version) en() string {
	if v.Trunk == "" || v.Trunk == "principal" {
		return "@" + n10(v.Tx)
	}
	return linea(v.Trunk) + "@" + n10(v.Tx)
}

func (p *peticion) versiones() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	return lista(p, base+"/releases", q, p.tr("No hay versiones."), p.versionLinea)
}

// etiquetaRuta es /releases/<etiqueta>; la etiqueta puede ser cualquier cosa que jighub acepte, así que va escapada.
func (p *peticion) etiquetaRuta() (string, error) {
	base, err := p.proyecto(0)
	if err != nil {
		return "", err
	}
	tag := p.args[1]
	if slices.Contains([]string{"", ".", ".."}, tag) {
		return "", uso("Esa etiqueta no vale.")
	}
	return base + "/releases/" + url.PathEscape(tag), nil
}

func (p *peticion) versionVer() error {
	ruta, err := p.etiquetaRuta()
	if err != nil {
		return err
	}
	if p.args[1] == "ultima" {
		ruta = strings.TrimSuffix(ruta, "ultima") + "latest"
	}
	destino := p.valores["a"]
	if desde := p.valores["desde"]; desde != "" || p.marcas["cambios"] {
		if destino != "" {
			return uso("--a guarda las notas: va sin --cambios ni --desde.")
		}
		return p.versionTrae(ruta, desde) // version_trae.go
	}
	var guardar error
	err = leer(p, ruta, nil, func(v version) {
		p.versionLinea(v)
		p.di("%s", linea(v.URL))
		if v.Withdrawn != "" {
			p.di("Retirada: %s", linea(v.Withdrawn))
		}
		if !v.PublishAt.IsZero() {
			p.di("Se publicará sola: %s", v.PublishAt.UTC().Format(time.RFC3339))
			if v.ClosesAtIt {
				p.di("Al publicarse cerrará su hito.")
			}
		}
		if v.PublishErr != "" {
			p.di("No se publicó a la hora programada: %s", linea(v.PublishErr))
		}
		if destino == "" {
			p.cuerpo(v.Notes)
		} else {
			guardar = p.guardarNotas(destino, v.Notes)
		}
		p.marcaDeTexto(v.Visto)
		for _, r := range v.Reactions {
			p.di("Reacción %s: %d", linea(r.Emoji), r.Count)
		}
		if d := v.Discussion; d != nil {
			p.di("Discusión %d: %s", d.Number, linea(d.URL))
		}
		for _, a := range v.Assets {
			p.di("%s", partes(linea(a.Name), p.enClaro(a.State), strconv.FormatInt(a.Size, 10)+p.tr(" bytes"), strconv.FormatInt(a.Downloads, 10)+p.tr(" descargas"), linea(a.SHA256)))
			p.di("  %s", linea(a.DownloadURL))
			de := p.tr("generado de ") + v.en()
			if a.UploadedBy != "" {
				de = p.tr("subido por ") + linea(a.UploadedBy) + p.tr(" para ") + v.en()
			}
			p.di("  %s", partes(de, fecha(a.BuiltAt)))
		}
		if v.SHA256SumsURL != "" {
			p.di("Sumas de todos (SHA256SUMS): %s", linea(v.SHA256SumsURL))
		}
	})
	if err != nil {
		return err
	}
	return guardar
}

func (p *peticion) versionCrear() error {
	ruta, err := p.etiquetaRuta()
	if err != nil {
		return err
	}
	notas, hay := p.valores["notas"]
	if de, ok := p.valores["notas-de"]; ok {
		if hay {
			return uso("Usa --notas o --notas-de, no los dos.")
		}
		if notas, err = p.leerArchivo(de, maxTexto); err != nil {
			return err
		}
	}
	if p.marcas["ultima"] && (!p.marcas["publicar"] || p.marcas["previa"]) {
		return uso("--ultima va con --publicar y sin --previa.")
	}
	in := map[string]any{"tag": p.args[1], "title": p.valores["titulo"], "notes": notas, "prerelease": p.marcas["previa"], "publish": p.marcas["publicar"]}
	if t := p.valores["tronco"]; t != "" {
		in["trunk"] = t
	}
	if p.marcas["ultima"] {
		in["latest"] = true
	}
	if c := p.valores["cambio"]; c != "" {
		n, err := numero(strings.TrimPrefix(c, "@"), "--cambio")
		if err != nil {
			return err
		}
		in["tx"] = n
	}
	if p.marcas["generar-notas"] {
		if err := p.generarNotas(ruta[:strings.LastIndex(ruta, "/")], in); err != nil { // version_notas_auto.go
			return err
		}
	} else if _, ok := p.valores["desde"]; ok {
		return uso("--desde va con --generar-notas.")
	}
	return hecho(p, http.MethodPost, ruta[:strings.LastIndex(ruta, "/")], nil, in, func(v version) {
		p.di("Creada la versión %s (%s) en %s: %s", linea(v.Tag), p.enClaraF(v.State), v.en(), linea(v.URL))
		if v.State == "draft" {
			p.paraDeshacer("version borrar", p.args[0], v.Tag)
		} else {
			p.paraDeshacer("version retirar", p.args[0], v.Tag, "--motivo", "T")
		}
	})
}

func (p *peticion) versionNotas() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	in := map[string]any{"tag": p.valores["version"], "previous_tag": p.valores["desde"]}
	if t := p.valores["tronco"]; t != "" {
		if p.valores["version"] != "" {
			return uso("Usa --version o --tronco, no los dos.")
		}
		in["trunk"] = t
	}
	if c := p.valores["cambio"]; c != "" {
		if p.valores["version"] != "" {
			return uso("Usa --version o --cambio, no los dos.")
		}
		n, err := numero(strings.TrimPrefix(c, "@"), "--cambio")
		if err != nil {
			return err
		}
		in["tx"] = n
	}
	destino := p.valores["a"]
	var guardar error
	err = hecho(p, http.MethodPost, base+"/releases/generate-notes", nil, in, func(v struct {
		Notes     string `json:"notes"`
		Truncated bool   `json:"truncated"`
		Excluded  int    `json:"excluded"`
	}) {
		if v.Notes == "" && v.Excluded > 0 {
			p.di("Las notas quedan vacías: las etiquetas dejan fuera lo que entró (%d cambios).", v.Excluded)
			return
		}
		if v.Notes == "" {
			p.di("No entró ningún cambio: no hay notas que escribir.")
			return
		}
		if destino == "" {
			p.cuerpo(v.Notes)
		} else {
			guardar = p.guardarNotas(destino, v.Notes)
		}
		if v.Truncated {
			p.di("No cupo todo: las notas están cortadas.")
		}
	})
	if err != nil {
		return err
	}
	return guardar
}

func (p *peticion) versionPublicar() error {
	ruta, err := p.etiquetaRuta()
	if err != nil {
		return err
	}
	if p.marcas["ensayo"] {
		return p.versionAntes(ruta) // versiones_antes.go
	}
	var q url.Values
	if p.marcas["cerrar-hito"] {
		q = url.Values{"close_milestone": {"true"}}
	}
	return hecho(p, http.MethodPost, ruta+"/publish", q, nil, func(v version) {
		p.di("Publicada %s: %s", linea(v.Tag), linea(v.URL))
		if v.MilestoneClosed != "" {
			p.di("Hito cerrado: %s", linea(v.MilestoneClosed))
		}
		if v.MilestoneError != "" {
			p.di("%s", linea(v.MilestoneError))
		}
	})
}

// versionProgramar pone (--hora, con --cerrar-hito si se quiere) o quita (--quitar) la hora a la que un borrador se publica solo.
func (p *peticion) versionProgramar() error {
	ruta, err := p.etiquetaRuta()
	if err != nil {
		return err
	}
	hora, quitar := strings.TrimSpace(p.valores["hora"]), p.marcas["quitar"]
	cerrar := p.marcas["cerrar-hito"]
	if (hora == "") == !quitar || quitar && cerrar {
		return uso("Di --hora 2027-01-02T15:00:00Z (y --cerrar-hito si quieres) o --quitar.")
	}
	if quitar {
		return hecho(p, http.MethodDelete, ruta+"/schedule", nil, nil, func(v version) { p.di("Sin hora: %s ya no se publica sola.", linea(v.Tag)) })
	}
	at, err := time.Parse(time.RFC3339, hora)
	if err != nil {
		return uso("La hora va como 2027-01-02T15:00:00Z (o con su desfase, +02:00).")
	}
	return hecho(p, http.MethodPut, ruta+"/schedule", nil, map[string]any{"publish_at": at, "close_milestone": cerrar}, func(v version) {
		p.di("%s se publicará sola el %s.", linea(v.Tag), v.PublishAt.UTC().Format(time.RFC3339))
		if v.ClosesAtIt {
			p.di("Al publicarse cerrará su hito.")
		}
	})
}

// versionRetirar es `version retirar`: la versión publicada deja de ofrecerse como buena, con su motivo.
func (p *peticion) versionRetirar() error {
	ruta, err := p.etiquetaRuta()
	if err != nil {
		return err
	}
	motivo := strings.TrimSpace(p.valores["motivo"])
	if motivo == "" {
		return uso("Di por qué con --motivo: lo ve quien la vaya a usar.")
	}
	return hecho(p, http.MethodPut, ruta+"/withdrawn", nil, map[string]any{"reason": motivo}, func(v version) {
		p.di("Retirada %s: se sigue pudiendo bajar, con su aviso.", linea(v.Tag))
	})
}

func (p *peticion) versionRestaurar() error {
	ruta, err := p.etiquetaRuta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodDelete, ruta+"/withdrawn", nil, nil, func(v version) { p.di("%s vuelve a ofrecerse.", linea(v.Tag)) })
}

// deAgente marca lo que hizo un agente y quién responde por él; de una persona, nada.
func (p *peticion) deAgente(kind, responsible string) string {
	switch {
	case kind != "agent":
		return ""
	case responsible == "":
		return p.tr("agente")
	}
	return p.tr("agente de ") + arroba(responsible)
}
