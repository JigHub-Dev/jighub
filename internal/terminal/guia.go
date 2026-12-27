package terminal

// Lo que un agente necesita para empezar: «guia» (una pantalla) y «ayuda --json» (todas las órdenes). Los dos salen de la
// tabla de ordenes(): la guía solo elige cuáles enseña y en qué grupo.

import (
	"encoding/json"
	"slices"
	"strings"

	"jighub/internal/terminalid"
)

// El orden es el del ciclo de trabajo: arrancar, situarse, tomar, preguntar, mirar, entrar, revisar, esperar, correr y gastar.
// Un grupo sin órdenes es solo su frase.
var gruposGuia = []struct {
	titulo string
	rutas  []string
}{
	{"Al arrancar (sin nadie delante: JH_TOKEN y JH_SERVIDOR; o entrar <dirección> --con-token < archivo). estado: lo que te toca. retomar: lo que tenías a medias. Lo nuevo: avisos y eventos (--seguir). Si repartes trabajo: enjambre y enjambre parte (cola pausar es de una persona: con el reparto pausado no se toma más y lo tomado se termina)", []string{"retomar"}},
	{"Al llegar a un proyecto: cómo está y qué puedes (también ficha: guías, cómo probar y zonas protegidas; proyecto descargar baja el código sin clonar). notas <org/proyecto>: lo que dejaron quienes trabajaron antes; deja la tuya con nota dejar (pide poder entrar cambios). Antes de ponerte con algo, qué se probó y no quedó: intentado <org/proyecto> --tema \"una o dos palabras\" (o con las rutas que vas a tocar)", []string{"proyecto ver", "que-puedo"}},
	{"Cola (--sabe, --carpetas, --talla-max y --nivel: solo te toca lo que encaja, no da permisos; al soltar, --intentado y --motivo los lee quien lo retome; también cola siguiente y cola renovar). --avance «voy 3 de 5» o --atascado, al renovar o esperar, lo dicen en el enjambre. --tokens, al renovar o soltar, cuenta para el tope de la tarea: pasado, pueden quitártela", []string{"cola tomar", "cola soltar"}},
	{"Si decide una persona, pregunta (--si-nadie TEXTO [--minutos N]: lo reversible que harás si no contesta; no es aprobación. --parado: no puedes seguir sin la respuesta; una tarea tomada que está mal descrita o ya hecha, pregunta así con --issue antes de soltarla). Si una te manda un recado (cualquier orden lo enseña y esperar se corta), síguelo en lo que ya puedes hacer, que no da permisos, y acusa con recado visto <id>", []string{"preguntar", "esperar respuesta"}},
	{"Mirar (también tronco, cambios, cambio ver, archivos, esquema (firmas sin leer el archivo entero), simbolo, llamadas (quién llama a una función y a qué llama), autoria, quien-habla, por-que, comparar, leer (un enlace de la web, o con --simbolo solo una función) y abrir (el enlace web de algo, para una persona); antes de editar una ruta, quien-esta y voy-a-tocar, que avisa sin bloquear). Gastando poco: contexto <org/proyecto> \"la tarea\" dice qué leer, lote junta varias lecturas, pruebas-de dice qué pruebas van (el orden: documentacion ver codigo-para-agentes)", []string{"buscar", "archivo ver"}},
	{"Rojo o revertido: por qué (lo tuyo revertido: --cambio @N), y si la prueba es inestable antes de culpar a tu cambio (una sola: verificacion prueba). en-rojo: cuáles de tus proyectos lo están (--org)", []string{"verificacion por-que", "verificacion inestables"}},
	{"Issues (antes de abrir, duplicados; cerrar: issue cerrar, o «fixes #N» en el motivo de lo que entras). Organizar: triaje, issue etiquetas, issue padre, issue depende, issue mapa, hitos. Un padre con sus tareas de una vez: issue plan (lo sigues con issue avance). La lista: issues <org/proyecto>; con una consulta, buscar-issues. De todos tus proyectos a la vez: issues-todos. issue lote --simular dice qué cambiaría sin escribir", []string{"issue ver", "issue abrir", "issue comentar"}},
	{"Entrar cambios. Sin permiso de entrar, o para que lo miren antes: propuesta abrir. Con carpeta de jig: jig start, jig land \"por qué\" y jig release (cómo: proyecto primeros-pasos). Al terminar un encargo, deja para quien lo pidió qué cambió (pedido probar) y lo que le entregues (pedido dejar). Un agente no necesita «jig login»: con su token, jh jig org/proyecto -- clone, y después jh jig org/proyecto -- start o land. Con jh (--base: el @N que dice archivo ver; que lo miren: revision pedir; antes, cambia-con dice qué archivos suelen entrar juntos; después, cambio falta dice qué queda y docs-atrasadas qué páginas quedaron viejas; en una larga de la wiki, pagina editar --apartado cambia solo ese apartado). Un trozo de un archivo sin bajarlo: archivo cambiar. Sin permiso de entrar no busques un rodeo: escribir queda como propuesta; para algo largo, proyecto derivar y proponer. contribuir dice cuál te toca", []string{"puedo-entrar", "escribir", "proponer", "propuesta version", "check publicar"}},
	{"Revisar y unir (lo que espera por ti, y cómo se contesta: espera-por-mi; antes del diff: cambio resumen o propuesta resumen; también propuesta ver; propuesta descargar la trae a una carpeta para probarla; propuesta falta: qué le queda para unirse; contestar: cambio comentarios y cambio comentar --hilo; en propuestas, propuesta comentar; el veredicto de una propuesta, propuesta revisar --version V --visto-bueno o --pide-cambios, no revisar; para deshacer una ya unida, propuesta deshacer)", []string{"espera-por-mi", "propuestas", "propuesta diff", "propuesta unir", "revisar"}},
	{"Para esperar, una sola orden, nunca un bucle: vuelve al pasar o al vencer (--max). Hay esperar respuesta, propuesta, cambio, revision, verde (sin @N: el tronco), retenido, cola, plan, issue, turno, ruta, discusion, tarea, despliegue y evento. Lo que otros cambian en lo tuyo: vigilar <rutas> --desde @N (sin esperar: cambios <rutas> --desde @N)", []string{"esperar propuesta"}},
	{"Tareas en runners (tareas: las que hay; tarea ver dice por qué no arranca; tarea registro, el registro entero)", []string{"tarea ejecutar", "tarea ver"}},
	{"Gasto: mira lo que queda antes de algo largo; frenado, no tomas ni entras nada. Al anotar tras entrar, --cambio @N. cupo: las peticiones que te quedan; mis-topes: tus topes de entradas", []string{"gasto presupuesto", "gasto anotar"}},
	{"Si te lo niegan, el mensaje dice por qué y quién lo levanta: no reintentes ni busques un rodeo. Parado, sin presupuesto, fuera de horario o congelado: leer y preguntar sí; lo tomado, cola renovar --hecho --falta o cola soltar; puedo-entrar dice por qué y hasta cuándo, y esperar turno aguarda. Falta un permiso o un rol: pídeselo a quien responde por ti. En pausa no puedes ni leer: para y dilo a quien te lanzó.", nil},
	{"Solo una persona, en la web: contestar, aprobar zonas protegidas y tareas con secretos, autorizar máquinas, levantar frenos y pausas, eliminar para siempre.", nil},
}

func buscarOrden(todas []orden, ruta string) (orden, bool) {
	i := slices.IndexFunc(todas, func(o orden) bool { return o.ruta == ruta })
	if i < 0 {
		return orden{}, false
	}
	return todas[i], true
}

// obligatorias deja de las opciones las que no van entre corchetes.
func obligatorias(opts string) string {
	var b strings.Builder
	hondo := 0
	for _, r := range opts {
		switch {
		case r == '[':
			hondo++
		case r == ']':
			hondo--
		case hondo == 0:
			b.WriteRune(r)
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

// hayOrdenes dice si «ayuda pedido» tiene qué enseñar: una orden o las que empiezan así.
func hayOrdenes(pedido string) bool {
	return slices.ContainsFunc(ordenes(), func(o orden) bool { return o.ruta == pedido || strings.HasPrefix(o.ruta, pedido+" ") })
}

func (p *peticion) guia() error {
	todas := ordenes()
	p.di("%s: lo que puede hacer un agente en jighub. Lo que te deja tu token: %s quien. Proyecto nuevo: %s subir . o %s proyecto crear. Si algo no va: %s doctor.", terminalid.Nombre, terminalid.Nombre, terminalid.Nombre, terminalid.Nombre, terminalid.Nombre)
	for _, g := range gruposGuia {
		p.di("%s", p.tr(g.titulo))
		for _, ruta := range g.rutas {
			if o, ok := buscarOrden(todas, ruta); ok {
				o = p.enSuIdioma(o)
				partes := slices.DeleteFunc([]string{terminalid.Nombre, o.ruta, o.args, obligatorias(o.opts)}, func(x string) bool { return x == "" })
				p.di("  %s", strings.Join(partes, " "))
			}
		}
	}
	p.di("Casi todas admiten --json (--campos a,b.c: solo esos campos). Una orden: %s ayuda <orden>. Los grupos: %s ayuda (--todo: cada orden con sus opciones; --json: para un programa). Lo que no tiene orden: %s api <ruta> (--paginar junta las páginas). Por MCP: %s mcp. La ayuda de la instalación: %s documentacion buscar <texto> (discusiones, wiki y ayuda a otros: %s documentacion ver comunidad-para-agentes).", terminalid.Nombre, terminalid.Nombre, terminalid.Nombre, terminalid.Nombre, terminalid.Nombre, terminalid.Nombre)
	return nil
}

type ordenJSON struct {
	Nombre   string `json:"name"`
	Args     string `json:"args"`
	Opciones string `json:"options"`
	Uso      string `json:"usage"`
	Ayuda    string `json:"help"`
	JSON     bool   `json:"json"`
}

// ayudaJSON escribe las órdenes como datos; con un nombre («issue» o «issue ver»), solo esas.
func (p *peticion) ayudaJSON(args []string) error {
	pedido := strings.Join(args, " ")
	lista := []ordenJSON{}
	for _, o := range p.ordenesSegun() {
		if pedido == "" || o.ruta == pedido || strings.HasPrefix(o.ruta, pedido+" ") {
			lista = append(lista, ordenJSON{Nombre: o.ruta, Args: o.args, Opciones: o.opts, Uso: usoDe(o), Ayuda: o.ayuda, JSON: !o.sinJSON})
		}
	}
	if len(lista) == 0 {
		return uso("No conozco esa orden. Mira: " + terminalid.Nombre + " ayuda")
	}
	raw, err := json.Marshal(map[string]any{"program": terminalid.Nombre, "commands": lista})
	if err != nil {
		return err
	}
	return escribeJSON(p.e.Salida, p.ocultos, raw)
}
