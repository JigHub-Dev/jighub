package terminal

// Ajustes de un proyecto: verlo, cambiar nombre, descripción y secciones, quién tiene acceso, sus reglas, las ventanas de
// congelación y los marcadores protegidos. Quién puede cada cosa lo decide el servidor.

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"jighub/internal/terminalid"
)

const argsProyecto = "<org/proyecto>"

func ordenesProyectoAjustes() []orden {
	return []orden{
		{ruta: "proyecto ver", args: argsProyecto, n: 1, hacer: (*peticion).proyectoVer,
			ayuda: "Para situarte, en una respuesta: qué es, tu papel y lo que te deja tu acceso, cómo está el tronco, si puedes entrar cambios,\nqué hay que respetar, los archivos de guía de la raíz y cuánto hay abierto. Con --json, lo leído de cada parte."},
		{ruta: "proyecto editar", args: argsProyecto, opts: "[--titulo T] [--descripcion T] [--issues si|no] [--wiki si|no|lectura] [--discusiones si|no|lectura]", n: 1,
			valores: []string{"titulo", "descripcion", "issues", "wiki", "discusiones"}, hacer: (*peticion).proyectoEditar,
			ayuda: "Cambia el nombre que se enseña, la descripción o las secciones encendidas; lo demás se queda. «lectura» deja la wiki o las discusiones en solo lectura. Para las secciones, un agente necesita además\nproject.sections marcado y no enciende una con contenido guardado. Pide los ajustes del proyecto. La dirección se cambia con «proyecto renombrar»; los temas y la web, con «proyecto presentacion»."},
		{ruta: "proyecto acceso", args: argsProyecto, opts: optPagina, n: 1, valores: paginadas, hacer: (*peticion).proyectoAcceso,
			ayuda: "Quién tiene acceso directo al proyecto (personas, agentes y equipos) con su papel. Pide los ajustes del proyecto."},
		{ruta: "proyecto reglas", args: argsProyecto, n: 1, hacer: (*peticion).proyectoReglas,
			ayuda: "Lo que el proyecto exige (revisión, vida máxima de un token), lo que pide su organización y lo que rige."},
		{ruta: "proyecto historial-reglas", args: argsProyecto, opts: optPagina, n: 1, valores: paginadas, hacer: (*peticion).historialReglas,
			ayuda: "Quién cambió las reglas del proyecto, qué frenaron y quién se las saltó, lo más reciente primero. Pide los ajustes del proyecto."},
		{ruta: "proyecto simular-zona", args: argsProyecto + " <patrón...>", opts: "[--ultimos N]", n: 2, mas: 19, valores: []string{"ultimos"}, hacer: (*peticion).simularZona,
			ayuda: "De los últimos cambios de principal, cuáles habría retenido una zona protegida con esos patrones (entre comillas: 'migrations/**')."},
		{ruta: "congelaciones", args: argsProyecto, opts: optPagina, n: 1, valores: paginadas, hacer: (*peticion).congelaciones,
			ayuda: "Las ventanas en las que no se entran cambios, en curso o programadas."},
		{ruta: "congelacion crear", args: argsProyecto, opts: "--hasta FECHA --motivo T [--desde FECHA] [--tronco T] [--exentos A,B] [--semanal]", n: 1,
			valores: []string{"hasta", "motivo", "desde", "tronco", "exentos"}, marcas: []string{"semanal"}, hacer: (*peticion).congelacionCrear,
			ayuda: "Frena las entradas al proyecto (o a un tronco) hasta una fecha RFC 3339, como 2026-12-31T09:00:00Z. Sin --desde, desde ya;\n--exentos son quienes sí pueden entrar; --semanal la repite cada semana. Pide los ajustes del proyecto y una persona: un agente no puede."},
		{ruta: "org congelaciones", args: "<organización>", opts: optPagina, n: 1, valores: paginadas, hacer: (*peticion).orgCongelaciones,
			ayuda: "Las ventanas puestas para todos los proyectos de la organización, con su identificador."},
		{ruta: "org congelacion crear", args: "<organización>", opts: "--hasta FECHA --motivo T [--desde FECHA] [--tronco principal] [--exentos A,B] [--semanal]", n: 1,
			valores: []string{"hasta", "motivo", "desde", "tronco", "exentos"}, marcas: []string{"semanal"}, hacer: (*peticion).orgCongelacionCrear,
			ayuda: "Congela todos los proyectos de la organización hasta una fecha RFC 3339. Sin --desde, desde ya.\n" + pideOrgFreeze},
		{ruta: "org congelacion quitar", args: "<organización> <id>", n: 2, hacer: (*peticion).orgCongelacionQuitar,
			ayuda: "Quita una congelación de la organización en todos sus proyectos; el identificador lo enseña «org congelaciones».\n" + pideOrgFreeze},
		{ruta: "congelacion pedir-pase", args: argsProyecto + " <id>", opts: "--motivo T", n: 2, valores: []string{"motivo"}, hacer: (*peticion).pedirPase,
			ayuda: "Pide un pase para saltarte una congelación; el identificador lo enseña «congelaciones». Lo pide una persona (un agente no) y lo aprueba otra en la web."},
		{ruta: "congelacion peticiones", args: argsProyecto, opts: optPagina, n: 1, valores: paginadas, hacer: (*peticion).pasesPedidos,
			ayuda: "Los pases pedidos que aún no decidió nadie: los tuyos, o todos si administras el proyecto."},
		{ruta: "congelacion retirar-peticion", args: argsProyecto + " <id>", n: 2, hacer: (*peticion).retirarPase,
			ayuda: "Retira una petición de pase tuya."},
		{ruta: "congelacion quitar", args: argsProyecto + " <id>", n: 2, hacer: (*peticion).congelacionQuitar,
			ayuda: "Termina o quita una ventana de congelación; el identificador lo enseña «congelaciones». Pide los ajustes del proyecto y una persona: un agente no puede."},
		{ruta: "proyecto marcadores-protegidos", args: argsProyecto, opts: optLista + " [--visto M]", n: 1, valores: append([]string{"visto"}, enLista...), hacer: (*peticion).marcadoresProtegidos,
			ayuda: "Los patrones de marcadores protegidos (como v*). Con --poner o --quitar cambia la lista; cambiarla pide los ajustes del proyecto.\nCon --visto (la marca que enseña al leerlos) no pisa lo que otro cambió desde entonces."},
	}
}

func (p *peticion) proyectoEditar() error {
	ruta, err := p.proyecto(0)
	if err != nil {
		return err
	}
	cuerpo := map[string]any{}
	if v, ok := p.valores["titulo"]; ok {
		cuerpo["name"] = v
	}
	if v, ok := p.valores["descripcion"]; ok {
		cuerpo["description"] = v
	}
	secciones := map[string]any{}
	for opcion, campo := range map[string]string{"issues": "issues", "wiki": "wiki", "discusiones": "discussions"} {
		v, ok := p.valores[opcion]
		if !ok {
			continue
		}
		if opcion != "issues" && v == "lectura" { // encendida, pero no se escribe
			secciones[campo], secciones[campo+"_read_only"] = true, true
			continue
		}
		if v != "si" && v != "no" {
			if opcion == "issues" {
				return uso("--issues es si o no.")
			}
			return uso("--" + opcion + " es si, no o lectura.")
		}
		secciones[campo] = v == "si"
		if opcion != "issues" && v == "si" { // «si» es encendida y con escritura
			secciones[campo+"_read_only"] = false
		}
	}
	if len(secciones) > 0 {
		cuerpo["sections"] = secciones
	}
	if len(cuerpo) == 0 {
		return uso("No hay nada que cambiar: nombra al menos una opción.")
	}
	return hecho(p, http.MethodPatch, ruta, nil, cuerpo, func(x struct {
		Org  string `json:"org"`
		Slug string `json:"slug"`
		Name string `json:"name"`
	}) {
		p.di("Cambiado: %s/%s  %s", linea(x.Org), linea(x.Slug), linea(x.Name))
	})
}

func (p *peticion) proyectoAcceso() error {
	ruta, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	return lista(p, ruta+"/access", q, "Nadie tiene un acceso directo: el que hay viene de la organización.", func(x struct {
		Kind      string     `json:"kind"`
		Handle    string     `json:"handle"`
		Account   string     `json:"account_kind"`
		Role      string     `json:"role"`
		ExpiresAt *time.Time `json:"expires_at"`
	}) {
		tipo, quien, fin := linea(x.Account), "@"+linea(x.Handle), ""
		if x.Kind == "team" {
			tipo, quien = "equipo", linea(x.Handle)
		}
		if x.ExpiresAt != nil {
			fin = "hasta " + fecha(*x.ExpiresAt)
		}
		p.di("%s", partes(quien, tipo, p.enClaroRol(x.Role), fin))
	})
}

// cambiaUnaPersona dice dónde se cambia lo que ni un agente ni un token pueden cambiar: la pestaña de ajustes del proyecto.
func (p *peticion) cambiaUnaPersona(pestana string) {
	p.di("Lo cambia una persona en la web, no un agente ni un token: /%s/ajustes/%s", linea(p.args[0]), pestana)
}

func (p *peticion) proyectoReglas() error {
	ruta, err := p.proyecto(0)
	if err != nil {
		return err
	}
	type regla struct {
		RequireReview bool `json:"require_review"`
		MaxTokenDays  *int `json:"max_token_days"`
	}
	return leer(p, ruta+"/rules", nil, func(x struct {
		Organization reglasOrgJSON `json:"organization"`
		Project      regla         `json:"project"`
		Effective    regla         `json:"effective"`
	}) {
		p.di("Rige: revisión exigida %s, token de %s como mucho.", siNo(x.Effective.RequireReview), diasDeToken(x.Effective.MaxTokenDays))
		p.di("El proyecto pide: revisión %s, token %s.", siNo(x.Project.RequireReview), diasDeToken(x.Project.MaxTokenDays))
		p.di("La organización pide: revisión %s, token %s, visibilidad máxima %s.", siNo(x.Organization.RequireReview), diasDeToken(x.Organization.MaxTokenDays), linea(x.Organization.MaxVisibility))
		p.cambiaUnaPersona("reglas")
		p.di("Cuántos vistos buenos pide unir una propuesta y sus demás ajustes: «%s propuesta ajustes %s».", terminalid.Nombre, linea(p.args[0]))
	})
}

type congelacionJSON struct {
	ID       string    `json:"id"`
	Trunk    string    `json:"trunk"`
	StartsAt time.Time `json:"starts_at"`
	EndsAt   time.Time `json:"ends_at"`
	Reason   string    `json:"reason"`
	Active   bool      `json:"active"`
	Removing bool      `json:"removing"`
	Exempt   []string  `json:"exempt"`
	FromOrg  bool      `json:"from_org"`
	URL      string    `json:"url"` // solo al ponerla
}

func (c congelacionJSON) String() string {
	donde, estado := "todo el proyecto", "programada"
	if c.Trunk != "" {
		donde = "tronco " + linea(c.Trunk)
	}
	if c.Active {
		estado = "en curso"
	}
	if c.Removing {
		estado = "quitándose"
	}
	if c.FromOrg {
		estado += " (de la organización)"
	}
	exentos := ""
	if len(c.Exempt) > 0 {
		exentos = "exentos " + linea(strings.Join(c.Exempt, ", "))
	}
	return partes(linea(c.ID), estado, donde, fecha(c.StartsAt)+" a "+fecha(c.EndsAt), linea(c.Reason), exentos)
}

func (p *peticion) historialReglas() error {
	ruta, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	return lista(p, ruta+"/rules/history", q, "No hay nada apuntado sobre las reglas de este proyecto.", func(e struct {
		At      time.Time      `json:"at"`
		Action  string         `json:"action"`
		Result  string         `json:"result"`
		Actor   string         `json:"actor"`
		FromOrg bool           `json:"from_org"`
		Detail  map[string]any `json:"detail"`
	}) {
		que := e.Action
		if e.FromOrg {
			que += p.tr(" (organización)")
		}
		if e.Result == "denied" {
			que += " (negado)"
		}
		quien := e.Actor
		if quien == "" {
			quien = "jighub"
		}
		motivo, _ := e.Detail["motivo"].(string)
		if motivo == "" {
			motivo, _ = e.Detail["motivo_ventana"].(string)
		}
		p.di("%s", partes(fecha(e.At), linea(que), linea(quien), linea(motivo)))
	})
}

func (p *peticion) congelaciones() error {
	ruta, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	return lista(p, ruta+"/freezes", q, "No hay ventanas de congelación.", func(c congelacionJSON) { p.di("%s", c) })
}

func (p *peticion) orgCongelaciones() error {
	q, err := p.pagina()
	if err != nil {
		return err
	}
	return lista(p, "/api/v1/orgs/"+url.PathEscape(p.args[0])+"/freezes", q, "No hay congelaciones de toda la organización.",
		func(c congelacionJSON) { p.di("%s", c) })
}

// cuerpoCongelacion lee de las opciones lo que se congela.
func (p *peticion) cuerpoCongelacion() (map[string]any, error) {
	cuerpo := map[string]any{}
	for opcion, campo := range map[string]string{"hasta": "ends_at", "desde": "starts_at"} {
		v, ok := p.valores[opcion]
		if !ok {
			continue
		}
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			return nil, uso("--" + opcion + " es una fecha RFC 3339, como 2026-12-31T09:00:00Z.")
		}
		cuerpo[campo] = t
	}
	if _, ok := cuerpo["ends_at"]; !ok {
		return nil, uso("Falta --hasta.")
	}
	motivo := strings.TrimSpace(p.valores["motivo"])
	if motivo == "" {
		return nil, uso("Falta --motivo.")
	}
	cuerpo["reason"] = motivo
	if p.marcas["semanal"] {
		cuerpo["weekly"] = true
	}
	if v := p.valores["tronco"]; v != "" {
		cuerpo["trunk"] = v
	}
	if v := p.valores["exentos"]; v != "" {
		cuerpo["exempt"] = separados(v)
	}
	return cuerpo, nil
}

func (p *peticion) congelacionCrear() error {
	ruta, err := p.proyecto(0)
	if err != nil {
		return err
	}
	cuerpo, err := p.cuerpoCongelacion()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPost, ruta+"/freezes", nil, cuerpo, p.congelacionPuesta)
}

// pideOrgFreeze es lo que hace falta para congelar una organización entera desde la terminal.
const pideOrgFreeze = "Pide marcar «congelaciones de toda la organización» al aprobar la terminal (jh entrar) o al crear el token, y ser dueño. Un agente no puede."

func (p *peticion) orgCongelacionCrear() error {
	cuerpo, err := p.cuerpoCongelacion()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPost, "/api/v1/orgs/"+url.PathEscape(p.args[0])+"/freezes", nil, cuerpo, p.congelacionPuesta)
}

func (p *peticion) congelacionPuesta(c congelacionJSON) {
	p.di("%s", c)
	if c.URL != "" {
		p.di("%s", linea(c.URL))
	}
}

func (p *peticion) orgCongelacionQuitar() error {
	id, err := p.idArg(1)
	if err != nil {
		return err
	}
	return hecho(p, http.MethodDelete, "/api/v1/orgs/"+url.PathEscape(p.args[0])+"/freezes/"+url.PathEscape(id), nil, nil,
		func(struct{}) { p.di("Ventana quitada de toda la organización.") })
}

func (p *peticion) congelacionQuitar() error {
	ruta, err := p.proyecto(0)
	if err != nil {
		return err
	}
	id, err := p.idArg(1)
	if err != nil {
		return err
	}
	return hecho(p, http.MethodDelete, ruta+"/freezes/"+url.PathEscape(id), nil, nil, func(struct{}) { p.di("Ventana quitada.") })
}

type marcadoresJSON struct {
	Patterns []string `json:"patterns"`
}

func (p *peticion) marcadoresProtegidos() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	ruta := base + "/protected-markers"
	pintar := func(x marcadoresJSON) {
		if len(x.Patterns) == 0 {
			p.di("No hay marcadores protegidos.")
		}
		for _, v := range x.Patterns {
			p.di("%s", linea(v))
		}
	}
	poner, quitar := separados(p.valores["poner"]), separados(p.valores["quitar"])
	if len(poner) == 0 && len(quitar) == 0 {
		if _, hay := p.valores["visto"]; hay {
			return uso("--visto va con lo que cambias: --poner o --quitar.")
		}
		return leerConMarca(p, ruta, pintar)
	}
	// La API guarda la lista entera: se lee la que hay y se le aplica lo nombrado.
	var ahora marcadoresJSON
	leida, err := p.leerParaCambiar(ruta, &ahora)
	if err != nil {
		return err
	}
	lista := []string{}
	for _, v := range append(ahora.Patterns, poner...) {
		if !slices.Contains(lista, v) && !slices.Contains(quitar, v) {
			lista = append(lista, v)
		}
	}
	return escribirSiSigue(p, http.MethodPut, ruta, marcadoresJSON{Patterns: lista}, leida, "proyecto marcadores-protegidos", pintar)
}
