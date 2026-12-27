package terminal

// «proyecto ver»: lo que hace falta para situarse en un proyecto, en una respuesta, como get_project de /mcp. Junta
// rutas de /api/v1 que ya existen; la parte que se niegue o falle se omite y se nombra al final. Con --json sale lo leído.

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"jighub/internal/authz"
	"jighub/internal/terminalid"
)

// archivoDeGuia dice si un archivo de la raíz explica cómo trabajar en el proyecto.
func archivoDeGuia(nombre string) bool {
	switch strings.ToLower(nombre) {
	case "claude.md", "agents.md", "readme", "readme.md", "readme.markdown", "readme.txt", "readme.rst", "readme.adoc", "readme.org",
		"contributing", "contributing.md", "contributing.txt", "contributing.rst", "codeowners", "jig.toml":
		return true
	}
	return false
}

// abiertos cuenta lo de una primera página; con más páginas es un mínimo.
func abiertos(n int, hayMas bool, uno, varios string) string {
	palabra := varios
	if n == 1 && !hayMas {
		palabra = uno
	}
	if hayMas {
		return "al menos " + n10(uint64(n)) + " " + palabra
	}
	return n10(uint64(n)) + " " + palabra
}

type paginaDeEstados = pagina[struct {
	State string `json:"state"`
}]

func (p *peticion) proyectoVer() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	datos, err := p.api(http.MethodGet, base, nil, nil)
	if err != nil {
		return err
	}
	var x struct {
		Org         string   `json:"org"`
		Slug        string   `json:"slug"`
		Name        string   `json:"name"`
		Description string   `json:"description"`
		Visibility  string   `json:"visibility"`
		Role        string   `json:"role"`
		Can         []string `json:"can"`
		URL         string   `json:"url"`
		ReceiveOnly bool     `json:"receive_only"`
		Sections    *struct {
			Issues      bool `json:"issues"`
			Wiki        bool `json:"wiki"`
			Discussions bool `json:"discussions"`
		} `json:"sections"`
	}
	if json.Unmarshal(datos, &x) != nil {
		return fallo(salidaServidor, "El servidor contestó algo que no se entiende.")
	}
	cien := url.Values{"limit": {"100"}}
	ajustes := slices.Contains(x.Can, "project.settings") // los de revisión solo los lee quien puede cambiarlos
	conIssues := x.Sections == nil || x.Sections.Issues
	// Todo lo que se va a mirar, de una vez; el detalle del incidente, después, si el tronco dice que lo hay.
	var pedidos []lecturaAdelantada
	for _, ruta := range []string{"/trunk", "/land-status", "/rules", "/contributing", "/protected-markers", "/tree"} {
		pedidos = append(pedidos, lecturaAdelantada{base + ruta, nil})
	}
	if ajustes {
		pedidos = append(pedidos, lecturaAdelantada{base + "/proposals/settings", nil})
	}
	if conIssues {
		pedidos = append(pedidos, lecturaAdelantada{base + "/issues", cien})
	}
	pedidos = append(pedidos, lecturaAdelantada{base + "/proposals", cien}, lecturaAdelantada{base + "/questions", cien})
	lee := p.aLaVez(pedidos)
	leido := map[string]any{"project": json.RawMessage(datos)}
	sinDatos, sinNombres := []string{}, []string{}
	traer := func(clave, nombre, ruta string, q url.Values, en any) bool {
		datos, err := lee(base+ruta, q)
		if err != nil || json.Unmarshal(datos, en) != nil {
			sinDatos, sinNombres = append(sinDatos, clave), append(sinNombres, nombre)
			return false
		}
		leido[clave] = json.RawMessage(datos)
		return true
	}

	var tronco struct {
		Tip        uint64  `json:"tip"`
		Green      *uint64 `json:"green"`
		Status     string  `json:"status"`
		Incident   bool    `json:"incident"`
		Unverified int     `json:"unverified"`
		Verifying  bool    `json:"verifying"`
		Agents     int     `json:"agents_working"`
		NoGreenYet string  `json:"no_green_yet"`
	}
	var verificacion struct {
		Incident *struct {
			ID       int64    `json:"id"`
			Summary  string   `json:"summary"`
			Suspects []uint64 `json:"suspects"`
			Agent    string   `json:"responsible_agent"`
		} `json:"incident"`
	}
	hayTronco := traer("trunk", p.tr("el estado del tronco"), "/trunk", nil, &tronco)
	if hayTronco && tronco.Incident {
		traer("verification", p.tr("el detalle del incidente"), "/verification", nil, &verificacion)
	}
	var entrada struct {
		CanLand bool `json:"can_land"`
		Reasons []struct {
			Reason string `json:"reason"`
		} `json:"reasons"`
		Until      *time.Time `json:"until"`
		TrunkRules []struct {
			Reason string `json:"reason"`
		} `json:"trunk_rules"`
		Freezes []struct {
			Trunk    string    `json:"trunk"`
			StartsAt time.Time `json:"starts_at"`
			EndsAt   time.Time `json:"ends_at"`
			Reason   string    `json:"reason"`
			Active   bool      `json:"active"`
		} `json:"freezes"`
	}
	hayEntrada := traer("land_status", p.tr("si puedes entrar cambios"), "/land-status", nil, &entrada)
	var reglas struct {
		Effective struct {
			RequireReview bool `json:"require_review"`
			MaxTokenDays  *int `json:"max_token_days"`
		} `json:"effective"`
	}
	hayReglas := traer("rules", p.tr("las reglas"), "/rules", nil, &reglas)
	var revision struct {
		Required bool `json:"review_required"`
		Dismiss  bool `json:"review_dismiss_on_push"`
		Min      int  `json:"review_min"`
	}
	hayRevision := ajustes && traer("review_settings", p.tr("los ajustes de revisión"), "/proposals/settings", nil, &revision)
	var contribuir struct {
		ProposalsWho          string `json:"proposals_who"`
		RequiresAcceptedIssue bool   `json:"requires_accepted_issue"`
		Files                 []struct {
			Key string `json:"key"`
		} `json:"files"`
	}
	hayContribuir := traer("contributing", p.tr("cómo contribuir"), "/contributing", nil, &contribuir)
	var marcadores struct {
		Patterns []string `json:"patterns"`
	}
	traer("protected_markers", p.tr("los marcadores protegidos"), "/protected-markers", nil, &marcadores)
	var arbol struct {
		Entries []struct {
			Path string `json:"path"`
			Kind string `json:"kind"`
		} `json:"entries"`
	}
	hayArbol := traer("tree", p.tr("los archivos de la raíz"), "/tree", nil, &arbol)

	var cuentas []string
	contar := func(clave, nombre, ruta, estado, uno, varios string) {
		var pg paginaDeEstados
		if !traer(clave, nombre, ruta, cien, &pg) {
			return
		}
		n := 0
		for _, e := range pg.Data {
			if estado == "" || e.State == estado {
				n++
			}
		}
		cuentas = append(cuentas, abiertos(n, pg.NextCursor != nil && *pg.NextCursor != "", uno, varios))
	}
	if !conIssues {
		cuentas = append(cuentas, "issues apagados")
	} else {
		contar("issues", p.tr("los issues"), "/issues", "", "issue", "issues")
	}
	contar("proposals", p.tr("las propuestas"), "/proposals", "", p.tr("propuesta"), p.tr("propuestas"))
	contar("questions", p.tr("las preguntas"), "/questions", "waiting", p.tr("pregunta sin responder"), p.tr("preguntas sin responder"))

	if p.json() {
		leido["unread"] = sinDatos
		raw, err := json.Marshal(leido)
		if err != nil {
			return fallo(salidaServidor, "El servidor contestó algo que no se entiende.")
		}
		if err := escribeJSON(p.e.Salida, p.ocultos, raw); err != nil {
			return fallo(salidaServidor, err.Error())
		}
		return nil
	}

	nombre := linea(p.args[0])
	rol := p.tr("sin rol en el proyecto")
	if x.Role != "" {
		rol = p.tr("tu rol: ") + p.tr(rolDicho(x.Role))
	}
	p.di("%s", partes(linea(x.Org)+"/"+linea(x.Slug), p.enClaroVisibilidad(x.Visibility), rol, linea(x.Name)))
	if x.Description != "" {
		p.di("%s", linea(x.Description))
	}
	if x.URL != "" {
		p.di("%s", linea(x.URL))
	}
	if len(x.Can) > 0 {
		p.di("Puedes: %s", linea(strings.Join(x.Can, ", ")))
	}
	p.di("Lo que no puedes aquí y qué te falta: «%s que-puedo %s».", terminalid.Nombre, nombre)
	if s := x.Sections; s != nil {
		p.di("Secciones: issues %s, wiki %s, discusiones %s", p.tr(siNo(s.Issues)), p.tr(siNo(s.Wiki)), p.tr(siNo(s.Discussions)))
	}
	if hayTronco {
		p.di("\nTronco @%d, %s. Último verde: %s. Sin verificar: %d. Agentes trabajando: %d.",
			tronco.Tip, p.tr(estadoEs(tronco.Status)), p.tr(cambioO(tronco.Green)), tronco.Unverified, tronco.Agents)
		if tronco.Verifying {
			p.di("Hay una corrida en marcha.")
		}
		if tronco.NoGreenYet != "" {
			p.di("%s", linea(tronco.NoGreenYet))
		}
		if i := verificacion.Incident; tronco.Incident && i != nil {
			p.di("Incidente #%d abierto. Sospechosos: %s", i.ID, cambios10(i.Suspects))
			if i.Agent != "" {
				p.di("  Responsable: %s", arroba(i.Agent))
			}
			p.di("  %s", linea(i.Summary))
		} else if tronco.Incident {
			p.di("Hay un incidente abierto: míralo con «%s verificacion %s».", terminalid.Nombre, nombre)
		}
	}
	if hayEntrada {
		if entrada.CanLand {
			p.di("\nEntrar cambios ahora: sí.")
		} else {
			p.di("\nEntrar cambios ahora: no (leer sí).")
		}
		for _, r := range entrada.Reasons {
			p.di("  %s", linea(r.Reason))
		}
		for _, r := range entrada.TrunkRules {
			p.di("  No en cualquier tronco: %s", linea(r.Reason))
		}
		if !entrada.CanLand && entrada.Until != nil {
			p.di("Como pronto, a partir del %s.", fecha(*entrada.Until))
		}
		for _, f := range entrada.Freezes {
			que, cuando := "todo el proyecto", p.tr("desde el ")+fecha(f.StartsAt)
			if f.Trunk != "" {
				que = p.tr("el tronco ") + linea(f.Trunk)
			}
			if f.Active {
				cuando = "rige ahora"
			}
			p.di("Congelación de %s: %s, hasta el %s. Motivo: %s", que, cuando, fecha(f.EndsAt), linea(f.Reason))
		}
	}

	p.di("\nQué respetar:")
	if hayReglas {
		if reglas.Effective.RequireReview {
			p.di("  Revisión exigida por las reglas: al tronco principal solo entra una propuesta que une una persona que no puso nada en ella.")
		} else {
			p.di("  Las reglas no exigen revisión.")
		}
		if d := reglas.Effective.MaxTokenDays; d != nil {
			p.di("  Aquí no sirve un token de más de %s.", diasDeToken(d))
		}
	}
	if hayRevision {
		pide := p.tr("Unir no pide visto bueno.")
		if revision.Required {
			pide = p.tr("Vistos buenos para unir: ") + n10(uint64(max(revision.Min, 1))) + "."
		}
		if revision.Dismiss {
			pide += p.tr(" El visto bueno cae al entrar una versión nueva.")
		}
		// Con la revisión exigida por las reglas y sin vistos buenos aparte, «no pide visto bueno» sonaba a lo contrario.
		if revision.Required || revision.Dismiss || !hayReglas || !reglas.Effective.RequireReview {
			p.di("  %s", pide)
		}
	}
	if hayContribuir {
		quien := p.tr(contribQuien[contribuir.ProposalsWho])
		if quien == "" {
			quien = linea(contribuir.ProposalsWho)
		}
		p.di("  Pueden proponer %s.", quien)
		if contribuir.RequiresAcceptedIssue {
			p.di("  Una propuesta necesita un issue aceptado.")
		}
		if len(contribuir.Files) > 0 {
			var claves []string
			for _, f := range contribuir.Files {
				claves = append(claves, linea(f.Key))
			}
			p.di("  Antes de proponer, «%s contribuir %s»; trae: %s.", terminalid.Nombre, nombre, strings.Join(claves, ", "))
		}
	}
	if len(marcadores.Patterns) > 0 {
		p.di("  Marcadores protegidos: %s", linea(strings.Join(marcadores.Patterns, ", ")))
	}

	if hayArbol {
		var guias []string
		zonas := false
		for _, e := range arbol.Entries {
			if e.Kind != "dir" && archivoDeGuia(e.Path) {
				guias = append(guias, linea(e.Path))
				zonas = zonas || strings.EqualFold(e.Path, "jig.toml")
			}
		}
		if len(guias) == 0 {
			p.di("\nEn la raíz no hay CLAUDE.md, AGENTS.md, README ni CONTRIBUTING.")
		} else {
			p.di("\nGuía en la raíz: %s.", strings.Join(guias, ", "))
		}
		if zonas {
			p.di("jig.toml puede declarar zonas protegidas ([approval]): lo que las toque queda retenido hasta que lo apruebe una persona.")
		}
	}
	if len(cuentas) > 0 {
		p.di("\nAbiertos: %s.", strings.Join(cuentas, ", "))
	}
	proyecto := linea(x.Org) + "/" + linea(x.Slug)
	p.di("\nLeer: %s archivos %s y %s archivo ver %s <ruta>.", terminalid.Nombre, proyecto, terminalid.Nombre, proyecto)
	switch {
	case x.ReceiveOnly:
		p.di("Cambiar: solo recibe. %s", authz.ReceiveOnlyPhrase)
	case slices.Contains(x.Can, "project.land"):
		p.di("Cambiar: %s puedo-entrar %s y después %s escribir %s.", terminalid.Nombre, proyecto, terminalid.Nombre, proyecto)
	case slices.Contains(x.Can, "project.propose"):
		p.di("Cambiar: se propone; %s contribuir %s dice cómo.", terminalid.Nombre, proyecto)
	}
	if x.Sections == nil || x.Sections.Issues {
		p.di("Trabajo pendiente: %s issues %s.", terminalid.Nombre, proyecto)
	}
	if len(sinNombres) > 0 {
		p.di("\nSin datos (se negó o falló): %s.", strings.Join(sinNombres, ", "))
	}
	return nil
}
