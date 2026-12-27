package terminal

// Autoría e historia desde la terminal: quién añadió o quitó un texto, a quién preguntar por una ruta, por qué cambios pasaron
// unas líneas y qué cambios dicen algo.

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"jighub/internal/declarado"
	"jighub/internal/firmado"
	"jighub/internal/terminalid"
)

func (p *peticion) quienPuso() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	texto := p.args[1]
	if texto == "-" { // varias líneas caben mejor por la entrada
		if texto, err = p.leerArchivo("-", 8<<10); err != nil {
			return err
		}
	}
	q := url.Values{"q": {texto}}
	if v := p.valores["ruta"]; v != "" {
		q.Set("path", v)
	}
	if v := p.valores["desde"]; v != "" {
		q.Set("ref", strings.TrimPrefix(v, "@"))
	}
	if p.marcas["regex"] {
		q.Set("regex", "true")
	}
	p.troncoLeido(q)
	for opcion, k := range map[string]string{"agente": "agent", "desde-fecha": "since", "hasta-fecha": "until"} {
		if v := p.valores[opcion]; v != "" {
			q.Set(k, v)
		}
	}
	efectos := map[string]string{"added": p.tr("lo añadió"), "removed": "lo quitó", "moved": p.tr("lo movió")}
	return leer(p, base+"/text-history", q, func(x struct {
		Changes []struct {
			Tx     uint64 `json:"tx"`
			Agent  string `json:"agent"`
			Motive string `json:"motive"`
			Effect string `json:"effect"`
			Files  []struct {
				Path string `json:"path"`
			} `json:"files"`
			MoreFiles int `json:"more_files"`
			firmado.Otros
		} `json:"changes"`
		Why        string   `json:"why"`
		Unread     []uint64 `json:"unread"`
		UnreadMore int      `json:"unread_more"`
		Next       *struct {
			Ref  uint64 `json:"ref"`
			Path string `json:"path"`
		} `json:"next"`
	}) {
		for _, c := range x.Changes {
			p.di("%s", partes("@"+n10(c.Tx), efectos[c.Effect], linea(c.Junto(c.Agent)), p.motivoCorto(c.Motive)))
			for _, f := range c.Files {
				p.di("  %s", linea(f.Path))
			}
			if c.MoreFiles > 0 {
				p.di("  y %d archivo(s) más: %s cambio ver %s @%s", c.MoreFiles, terminalid.Nombre, linea(p.args[0]), n10(c.Tx))
			}
		}
		if x.Why != "" {
			p.di("%s", linea(x.Why))
		}
		if len(x.Unread) > 0 {
			nombrados := make([]string, len(x.Unread))
			for i, tx := range x.Unread {
				nombrados[i] = "@" + n10(tx)
			}
			if x.UnreadMore > 0 {
				nombrados = append(nombrados, "y "+strconv.Itoa(x.UnreadMore)+p.tr(" más"))
			}
			p.di("Con archivos demasiado grandes para leerlos (pueden faltar resultados): %s", strings.Join(nombrados, ", "))
		}
		if n := x.Next; n != nil {
			sigue := "--desde @" + n10(n.Ref)
			if n.Path != "" {
				sigue += " --ruta " + linea(n.Path)
			}
			if p.marcas["regex"] {
				sigue += " --regex"
			}
			for _, opcion := range []string{"agente", "desde-fecha", "hasta-fecha"} {
				if v := p.valores[opcion]; v != "" {
					sigue += " --" + opcion + " " + linea(v)
				}
			}
			p.di("Para seguir: %s", sigue)
		}
	})
}

type avisoRuta struct {
	Agent     string    `json:"agent"`
	Account   string    `json:"account"`
	Path      string    `json:"path"`
	Note      string    `json:"note"`
	ExpiresAt time.Time `json:"expires_at"`
}

func (a avisoRuta) enLinea() string {
	quien := linea(a.Agent)
	if a.Account != "" {
		quien += " (cuenta " + linea(a.Account) + ")"
	}
	return partes(quien, linea(a.Path), "hasta "+fecha(a.ExpiresAt), linea(a.Note))
}

func (p *peticion) voyATocar() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	if p.marcas["retirar"] {
		q := url.Values{"path": {p.args[1]}}
		if v := p.valores["agente"]; v != "" {
			q.Set("agent", v)
		}
		return hecho(p, http.MethodDelete, base+"/path-intents", q, nil, func(struct{}) { p.di("Retirado.") })
	}
	cuerpo := map[string]any{"path": p.args[1], "agent": p.valores["agente"], "note": p.valores["nota"]}
	if v := p.valores["minutos"]; v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return uso("--minutos es un número de 5 a 240.")
		}
		cuerpo["minutes"] = n
	}
	return hecho(p, http.MethodPost, base+"/path-intents", nil, cuerpo, func(x struct {
		Intent    avisoRuta      `json:"intent"`
		Others    []avisoRuta    `json:"others"`
		Notes     []notaEnjambre `json:"notes"`
		MoreNotes int            `json:"more_notes"`
		// Incomplete: lo que no se pudo leer de los demás.
		Incomplete []string `json:"incomplete"`
	}) {
		p.di("Avisado hasta %s. No bloquea a nadie.", fecha(x.Intent.ExpiresAt))
		for _, o := range x.Others {
			p.di("Antes avisó: %s", o.enLinea())
		}
		p.notasDeRuta(x.Notes, x.MoreNotes)
		p.loNoLeido(x.Incomplete)
	})
}

func (p *peticion) quienEsta() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return leer(p, base+"/path-authors", url.Values{"path": {p.args[1]}}, func(x struct {
		Authors []struct {
			Agent   string `json:"agent"`
			Person  string `json:"person"`
			Changes int    `json:"changes"`
			LastTx  uint64 `json:"last_tx"`
		} `json:"authors"`
		InProgress []struct {
			Agent    string   `json:"agent"`
			Task     string   `json:"task"`
			BaseTx   uint64   `json:"base_tx"`
			Files    []string `json:"files"`
			Total    int      `json:"total"`
			NoSignal bool     `json:"no_signal"`
		} `json:"in_progress"`
		Unlisted []string    `json:"in_progress_unlisted"`
		Intents  []avisoRuta `json:"intents"`
		Recent   []struct {
			Tx     uint64 `json:"tx"`
			Agent  string `json:"agent"`
			Motive string `json:"motive"`
			firmado.Otros
		} `json:"recent"`
		Proposals []struct {
			Number int    `json:"number"`
			Title  string `json:"title"`
			Author string `json:"author"`
			Draft  bool   `json:"draft"`
		} `json:"proposals"`
		ProposalsTotal int            `json:"proposals_total"`
		Limited        bool           `json:"limited"`
		Incomplete     []string       `json:"incomplete"`
		Notes          []notaEnjambre `json:"notes"`
		MoreNotes      int            `json:"more_notes"`
	}) {
		switch {
		case x.Limited:
			p.di("No eres miembro: no ves lo que otros tienen sin entrar ni sus avisos.")
		case len(x.Intents) == 0 && len(x.InProgress) == 0 && len(x.Unlisted) == 0 && len(x.Incomplete) == 0:
			p.di("Sin avisos ni cambios sin entrar en esa ruta, que jig sepa.")
		}
		for _, a := range x.Intents {
			p.di("Avisó: %s", a.enLinea())
		}
		for _, b := range x.InProgress {
			sinLatido := ""
			if b.NoSignal {
				sinLatido = p.tr("sin latido")
			}
			p.di("Ahora, sin entrar: %s", partes(linea(b.Agent), "sobre @"+n10(b.BaseTx), strconv.Itoa(b.Total)+" archivos", sinLatido, linea(b.Task)))
			if len(b.Files) > 0 {
				mas := ""
				if b.Total > len(b.Files) {
					mas = " (y " + strconv.Itoa(b.Total-len(b.Files)) + p.tr(" más)")
				}
				p.di("    %s%s", linea(strings.Join(b.Files, ", ")), mas)
			}
		}
		if len(x.Unlisted) > 0 {
			p.di("Puede que la toquen (jig no lista entero su borrador): %s", linea(strings.Join(x.Unlisted, ", ")))
		}
		for _, pr := range x.Proposals {
			borrador := ""
			if pr.Draft {
				borrador = "borrador"
			}
			p.di("Propuesta abierta: %s", partes("#"+strconv.Itoa(pr.Number), borrador, linea(pr.Title), linea(pr.Author)))
		}
		if x.ProposalsTotal > len(x.Proposals) {
			p.di("Propuestas abiertas que la tocan: %d en total.", x.ProposalsTotal)
		}
		for _, c := range x.Recent {
			p.di("Entró: %s", partes("@"+n10(c.Tx), linea(c.Junto(c.Agent)), p.motivoCorto(c.Motive)))
		}
		p.notasDeRuta(x.Notes, x.MoreNotes)
		if len(x.Incomplete) > 0 {
			p.di("No se pudo leer %s: puede faltar algo.", linea(strings.Join(x.Incomplete, ", ")))
		}
		for _, a := range x.Authors {
			quien := linea(a.Agent)
			if a.Person != "" && a.Person != a.Agent {
				quien += " (de " + linea(a.Person) + ")"
			}
			p.di("%s  %d cambios, el último @%s", quien, a.Changes, n10(a.LastTx))
		}
		if len(x.Authors) == 0 {
			p.di("Ningún cambio de principal tocó esa ruta.")
		}
	})
}

func (p *peticion) quienRevisa() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return leer(p, base+"/path-owners", url.Values{"path": {p.args[1]}}, func(x struct {
		Codeowners bool   `json:"has_codeowners"`
		Unread     string `json:"unread_reason"`
		Owners     []struct {
			User string `json:"user"`
		} `json:"owners"`
		Pattern      string   `json:"pattern"`
		Line         int      `json:"line"`
		Zones        []string `json:"zones"`
		ZonesUnknown bool     `json:"zones_unknown"`
	}) {
		switch {
		case !x.Codeowners:
			p.di("El proyecto no tiene CODEOWNERS.")
		case x.Unread != "":
			p.di("CODEOWNERS no se pudo leer entero: no se sabe quién responde.")
		case len(x.Owners) == 0:
			p.di("CODEOWNERS no da responsable a esa ruta.")
		default:
			names := make([]string, len(x.Owners))
			for i, o := range x.Owners {
				names[i] = "@" + linea(o.User)
			}
			p.di("Revisa: %s  (CODEOWNERS, línea %d: %s)", strings.Join(names, " "), x.Line, linea(x.Pattern))
		}
		switch {
		case x.ZonesUnknown:
			p.di("No se pudo saber si está en una zona protegida.")
		case len(x.Zones) > 0:
			zonas := make([]string, len(x.Zones))
			for i, z := range x.Zones {
				zonas[i] = linea(z)
			}
			p.di("Zona protegida: %s. Un cambio espera la aprobación de una persona.", strings.Join(zonas, ", "))
		}
	})
}

func (p *peticion) codeowners() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q := url.Values{"coverage": {"true"}}
	if err := p.refCambio(q); err != nil {
		return err
	}
	return leer(p, base+"/codeowners", q, func(x struct {
		Codeowners bool     `json:"has_codeowners"`
		Unread     string   `json:"unread_reason"`
		Rules      int      `json:"rules"`
		Ignored    []string `json:"ignored"`
		Unknown    []struct {
			Owner string `json:"owner"`
			Lines []int  `json:"lines"`
		} `json:"unknown_owners"`
		NoAccess []struct {
			Owner string `json:"owner"`
			Lines []int  `json:"lines"`
		} `json:"no_access"`
		Coverage *struct {
			Files    int      `json:"files"`
			Unowned  int      `json:"unowned_files"`
			Examples []string `json:"unowned_examples"`
			Dead     []struct {
				Line    int    `json:"line"`
				Pattern string `json:"pattern"`
			} `json:"dead_rules"`
			Shadowed []struct {
				Line    int    `json:"line"`
				Pattern string `json:"pattern"`
				By      int    `json:"by_line"`
			} `json:"shadowed_rules"`
			Partial bool `json:"partial"`
		} `json:"coverage"`
		NoCoverage string `json:"coverage_unavailable"`
	}) {
		if !x.Codeowners {
			p.di("El proyecto no tiene CODEOWNERS.")
			return
		}
		p.di("%d reglas.", x.Rules)
		if x.Unread != "" {
			p.di("No se leyó entero: %s. No se usa para decir quién responde.", linea(x.Unread))
		}
		for _, w := range x.Ignored {
			p.di("%s", linea(w))
		}
		for _, u := range x.Unknown {
			p.di("@%s no es ninguna cuenta ni equipo (líneas %v): corrige el nombre o quítalo.", linea(u.Owner), u.Lines)
		}
		for _, u := range x.NoAccess {
			p.di("@%s no puede leer el proyecto (líneas %v): dale acceso o nombra a otro.", linea(u.Owner), u.Lines)
		}
		if c := x.Coverage; c != nil {
			for _, r := range c.Dead {
				p.di("línea %d: «%s» no alcanza ningún archivo: corrige la ruta o quítala.", r.Line, linea(r.Pattern))
			}
			for _, r := range c.Shadowed {
				p.di("línea %d: «%s» no decide nada: la línea %d gana en todo lo que alcanza.", r.Line, linea(r.Pattern), r.By)
			}
			if c.Unowned > 0 {
				p.di("%d de %d archivos sin responsable, por ejemplo:", c.Unowned, c.Files)
				for _, ruta := range c.Examples {
					p.di("  %s", linea(ruta))
				}
			} else if !c.Partial {
				p.di("Los %d archivos tienen responsable.", c.Files)
			}
			if c.Partial {
				p.di("Hay demasiado para mirarlo todo: el reparto es de una parte.")
			}
		}
		if x.NoCoverage != "" {
			p.di("Sin reparto de archivos: %s.", linea(x.NoCoverage))
		}
	})
}

func (p *peticion) lineas() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q := url.Values{"path": {p.args[1]}, "lines": {p.args[2]}}
	if v := p.valores["desde"]; v != "" {
		q.Set("ref", strings.TrimPrefix(v, "@"))
	}
	if v := p.valores["tronco"]; v != "" {
		q.Set("trunk", v)
	}
	return conPista(leer(p, base+"/line-history", q, func(x struct {
		Changes []struct {
			Tx     uint64 `json:"tx"`
			Agent  string `json:"agent"`
			Motive string `json:"motive"`
			Path   string `json:"path"`
			From   int    `json:"from"`
			To     int    `json:"to"`
			Moved  *struct {
				Path string `json:"path"`
				From int    `json:"from"`
				To   int    `json:"to"`
			} `json:"moved_from"`
			Rows []struct {
				Kind string `json:"kind"`
				Text string `json:"text"`
			} `json:"rows"`
			MoreRows   int  `json:"more_rows"`
			FormatOnly bool `json:"format_only"`
			firmado.Otros
		} `json:"changes"`
		Why  string `json:"why"`
		Next *struct {
			Ref   uint64 `json:"ref"`
			Path  string `json:"path"`
			Lines string `json:"lines"`
		} `json:"next"`
	}) {
		signos := map[string]string{"add": "+", "del": "-"}
		for _, c := range x.Changes {
			formato := ""
			if c.FormatOnly {
				formato = "(solo formato)"
			}
			p.di("%s", partes("@"+n10(c.Tx), linea(c.Junto(c.Agent)), p.motivoCorto(c.Motive), formato))
			p.di("  %s:%d-%d", linea(c.Path), c.From, c.To)
			if m := c.Moved; m != nil {
				p.di("  movidas tal cual desde %s:%d-%d", linea(m.Path), m.From, m.To)
			}
			for _, r := range c.Rows {
				s := signos[r.Kind]
				if s == "" {
					s = " "
				}
				p.di("  |%s%s", s, limpiar(r.Text))
			}
			if c.MoreRows > 0 {
				p.di("  (%d filas más en el diff)", c.MoreRows)
			}
		}
		if x.Why != "" {
			p.di("%s", linea(x.Why))
		}
		if n := x.Next; n != nil {
			p.di("Para seguir: lineas %s %s %s --desde @%s", linea(p.args[0]), linea(n.Path), linea(n.Lines), n10(n.Ref))
		}
	}), p.pistaRuta(p.args[0], p.args[1]))
}

func (p *peticion) buscarCambios() error {
	q := url.Values{"q": {p.args[0]}}
	if v := p.valores["despues"]; v != "" {
		q.Set("after", v)
	}
	if err := leer(p, "/api/v1/search/changes", q, func(x struct {
		Projects []struct {
			Org     string `json:"org"`
			Project string `json:"project"`
			Changes []struct {
				Tx               uint64    `json:"tx"`
				Agent            string    `json:"agent"`
				Motive           string    `json:"motive"`
				InNotes          bool      `json:"in_notes"`
				CreatedAt        time.Time `json:"created_at"`
				declarado.Campos           // solo en un cambio subido con jig
				firmado.Otros
			} `json:"changes"`
			Older uint64 `json:"older"`
		} `json:"projects"`
		Unsearched []struct {
			Org     string `json:"org"`
			Project string `json:"project"`
		} `json:"unsearched"`
		Matches int    `json:"matches"`
		Next    string `json:"next"`
		Hint    string `json:"hint"`
	}) {
		for _, pr := range x.Projects {
			donde := linea(pr.Org) + "/" + linea(pr.Project)
			p.di("%s", donde)
			for _, c := range pr.Changes {
				notas := ""
				if c.InNotes {
					notas = p.tr("(coincide en las notas)")
				}
				dia := "" // de lo declarado, la fecha del origen
				if c.Estado == "declared" {
					dia = fecha(c.CreatedAt)
				}
				p.di("  %s", partes("@"+n10(c.Tx), dia, linea(c.Junto(c.Agent)), p.motivoCorto(c.Motive), notas, strings.TrimSpace(c.Marcas())))
			}
			if pr.Older > 0 {
				p.di("  Más antiguos: añade proyecto:%s antes:@%s a la consulta", donde, n10(pr.Older))
			}
		}
		if x.Matches == 0 {
			p.di("Nada coincide en lo que se miró.")
			if x.Hint != "" {
				p.di("%s", linea(x.Hint))
			}
		}
		if len(x.Unsearched) > 0 {
			p.di("Sin mirar: %d proyectos.", len(x.Unsearched))
		}
		if x.Next != "" {
			p.di("Para seguir: --despues %s", linea(x.Next))
		}
	}); err != nil {
		return err
	}
	// Con --json solo va la respuesta de la búsqueda de cambios.
	if p.valores["despues"] == "" && !p.json() {
		p.charlaDeCambios(p.args[0])
	}
	return nil
}

// charlaDeCambios añade lo dicho al revisar los @N, que no está en los motivos. Con filtros que la conversación no tiene (o si
// no se puede buscar) no se añade nada.
func (p *peticion) charlaDeCambios(consulta string) {
	type dicho struct {
		Org     string `json:"org"`
		Project string `json:"project"`
		Tx      uint64 `json:"tx"`
		Author  struct {
			Handle string `json:"handle"`
		} `json:"author"`
		Snippet string `json:"snippet"`
	}
	_ = leer(p, "/api/v1/search/change-comments", url.Values{"q": {consulta}, "limit": {"15"}}, func(x pagina[dicho]) {
		if len(x.Data) == 0 {
			return
		}
		p.di("En la conversación de revisión («jh cambio comentarios org/proyecto @N»):")
		for _, d := range x.Data {
			p.di("  %s", partes(linea(d.Org)+"/"+linea(d.Project), "@"+n10(d.Tx), arroba(d.Author.Handle), linea(d.Snippet)))
		}
	})
}
