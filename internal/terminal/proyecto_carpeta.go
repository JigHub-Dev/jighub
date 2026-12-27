package terminal

// En una carpeta de jig, las órdenes de la lista pueden ir sin <org/proyecto>: es el proyecto de jighub vinculado al de jig de
// la carpeta, buscado entre los que ves en el servidor que ya tocaba (ranuras.go): deducir el proyecto nunca elige servidor.
// La lista es de las que leen, abren, comentan, editan, etiquetan o toman trabajo de la cola. Ninguna que borre, entre al tronco, apruebe, despliegue o
// ejecute: esas lo piden escrito (o en JH_PROYECTO, que lo pone la persona). Una orden nueva no deduce hasta apuntarla aquí,
// en su sitio por orden alfabético y una por línea. La que admite argumentos de más solo deduce cuando no se escribe ninguno.

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

var ordenesConProyectoDeCarpeta = []string{
	// leen
	"accesos proyecto",
	"actividad",
	"afectados",
	"analisis cobertura",
	"analisis cubierto",
	"analisis inestables",
	"analisis informes",
	"analisis lentas",
	"analisis pruebas",
	"analisis resultados",
	"analisis umbrales",
	"aprobacion ver",
	"aprobaciones",
	"archivo bajar",
	"archivo nombres",
	"archivo ver",
	"archivos",
	"autoria",
	"borrados",
	"buscar-archivos",
	"cambia-con",
	"cambio celda ver",
	"cambio citas",
	"cambio comentarios",
	"cambio donde",
	"cambio enlaces",
	"cambio falta",
	"cambio mios",
	"cambio parche",
	"cambio pruebas",
	"cambio sugerencias",
	"cambio ver",
	"cambios",
	"check historial",
	"checks",
	"citar",
	"codeowners",
	"cola agotadas",
	"cola intentos",
	"cola limites",
	"cola ver",
	"cola-de-land",
	"comparar",
	"definicion",
	"dependencia ver",
	"dependencias dependientes",
	"dependencias estado",
	"dependencias paquetes",
	"dependencias revisar",
	"dependencias sbom",
	"despliegue ver",
	"despliegues",
	"discusion categorias",
	"discusion siguiendo",
	"discusion ver",
	"discusiones",
	"docs-atrasadas",
	"duplicados",
	"enjambre",
	"enjambre ajustes",
	"enjambre alertas",
	"enjambre listo",
	"entorno comprobar",
	"entorno metricas",
	"entorno pendiente",
	"entornos",
	"espacio ver",
	"esperar cambio",
	"esperar cola",
	"esperar despliegue",
	"esperar discusion",
	"esperar evento",
	"esperar issue",
	"esperar llevada",
	"esperar marcador",
	"esperar plan",
	"esperar propuesta",
	"esperar respuesta",
	"esperar retenido",
	"esperar revision",
	"esperar ruta",
	"esperar tarea",
	"esperar turno",
	"esperar version",
	"esquema",
	"estadisticas coste",
	"estadisticas csv",
	"estadisticas issues",
	"estadisticas revision",
	"estadisticas verde",
	"etiquetas",
	"ficha",
	"fuera ver",
	"gasto csv",
	"gasto ver",
	"hito ver",
	"hitos",
	"incidente informe",
	"incidente metricas",
	"incidente ver",
	"incidentes",
	"intentado",
	"issue arbol",
	"issue avance",
	"issue citas",
	"issue coste",
	"issue criterios",
	"issue enlaces",
	"issue estimaciones",
	"issue filtros",
	"issue historial",
	"issue mapa",
	"issue plantillas",
	"issue tipos",
	"issue ver",
	"issues",
	"lenguajes",
	"lineas",
	"llamadas",
	"maquinas",
	"marcador historia",
	"marcadores",
	"mas-cambiados",
	"moderar limite ver",
	"moderar situacion",
	"notas",
	"novedades lista",
	"pagina borradas",
	"pagina cambios",
	"pagina comparar",
	"pagina enlazan",
	"pagina historia",
	"pagina imagen bajar",
	"pagina imagenes",
	"pagina rotos",
	"pagina ver",
	"paginas",
	"papelera",
	"parecidos",
	"participantes",
	"peso",
	"por-hacer",
	"pregunta limites",
	"pregunta ver",
	"preguntas",
	"primeras",
	"propuesta celda ver",
	"propuesta citas",
	"propuesta comentarios",
	"propuesta descargar",
	"propuesta diff",
	"propuesta enlaces",
	"propuesta falta",
	"propuesta mios",
	"propuesta sugerencias",
	"propuesta sugeridos",
	"propuesta ver",
	"propuestas",
	"proyecto contribuyentes",
	"proyecto derivados",
	"proyecto exportaciones",
	"proyecto insignias",
	"proyecto mantienen",
	"proyecto por-traer",
	"proyecto primeros-pasos",
	"proyecto responsables",
	"proyecto resumen",
	"proyecto salud",
	"por-que",
	"pruebas-de",
	"quien-esta",
	"quien-habla",
	"quien-puso",
	"quien-revisa",
	"referencias lista",
	"regla registro",
	"reglas",
	"repeticiones",
	"revisar-config",
	"revisar-enlaces",
	"revision pedidas",
	"revisiones",
	"simbolo",
	"simbolos",
	"sitio ver",
	"tarea bajar",
	"tarea ejecuciones",
	"tarea registro",
	"tarea ver",
	"tareas",
	"triaje",
	"tronco novedades",
	"tronco ver",
	"troncos",
	"tropiezos",
	"usos",
	"verificacion",
	"verificacion corridas",
	"verificacion inestables",
	"verificacion por-que",
	"verificacion roturas",
	"version bajar",
	"version notas",
	"version siguiente",
	"version ver",
	"versiones",

	// abren, comentan, editan, etiquetan o toman trabajo
	"cambio comentar",
	"cambio comentario editar",
	"cambio describir",
	"cambio enlazar",
	"cambio etiquetas",
	"cambio reaccionar",
	"cola renovar",
	"cola tomar",
	"discusion abrir",
	"discusion categorias dejar",
	"discusion categorias seguir",
	"discusion comentario editar",
	"discusion dejar",
	"discusion editar",
	"discusion etiquetas dejar",
	"discusion etiquetas seguir",
	"discusion reaccionar",
	"discusion responder",
	"discusion seguir",
	"discusion silenciar",
	"issue abrir",
	"issue casilla",
	"issue cerrar",
	"issue clasificar",
	"issue comentar",
	"issue comentario editar",
	"issue dejar",
	"issue depende",
	"issue editar",
	"issue enlazar",
	"issue etiquetas",
	"issue lote",
	"issue marcar",
	"issue padre",
	"issue plan",
	"issue reabrir",
	"issue reaccionar",
	"issue relacion",
	"issue repartir",
	"issue responsables",
	"issue seguir",
	"issue silenciar",
	"nota dejar",
	"pagina crear",
	"pagina editar",
	"preguntar",
	"propuesta abrir",
	"propuesta comentar",
	"propuesta comentario editar",
	"propuesta dejar",
	"propuesta editar",
	"propuesta enlazar",
	"propuesta etiquetas",
	"propuesta reaccionar",
	"propuesta seguir",
	"propuesta silenciar",
	"voy-a-tocar",
}

// maxVueltasDeProyectos: a 100 por página. Con más proyectos a la vista no se sabe si el vínculo es único.
const maxVueltasDeProyectos = 20

// empiezaPorProyecto dice si el primer argumento es el proyecto (en algunas vale también la organización sola).
func empiezaPorProyecto(o orden) bool {
	return strings.HasPrefix(o.args, "<org/proyecto>") || strings.HasPrefix(o.args, "<org/proyecto|org>")
}

func deduceDeCarpeta(o orden) bool {
	return empiezaPorProyecto(o) && slices.Contains(ordenesConProyectoDeCarpeta, o.ruta)
}

// carpetaSinProyecto es la carpeta de jig de la que sacar el proyecto que no se escribió; «» si la orden no lo admite, si no
// falta justo eso o si no se está en una carpeta de jig.
func (p *peticion) carpetaSinProyecto(o orden, sueltos []string) string {
	if !deduceDeCarpeta(o) || len(sueltos) != o.n-1 {
		return ""
	}
	// Algo con forma de proyecto en su sitio: quizá se escribió y lo que falta es otra cosa.
	if len(sueltos) > 0 && reProyecto.MatchString(sueltos[0]) {
		return ""
	}
	pedida := ""
	if o.ruta == "propuesta abrir" { // su --carpeta es la de jig que se propone
		pedida = p.valores["carpeta"]
	}
	dir, err := p.enDisco(pedida)
	if err != nil {
		return ""
	}
	for a := dir; ; a = filepath.Dir(a) {
		if _, err := os.Stat(filepath.Join(a, ".jig", "folder.json")); err == nil {
			return dir
		}
		if filepath.Dir(a) == a {
			return ""
		}
	}
}

// proyectoDeLaCarpeta es el único proyecto a la vista vinculado al de jig de la carpeta.
func (p *peticion) proyectoDeLaCarpeta(dir string) (string, error) {
	var estado struct {
		Project string `json:"project"`
	}
	if err := p.preguntarJig(dir, &estado, "status"); err != nil {
		return "", err
	}
	if estado.Project == "" {
		return "", uso("jig no dijo de qué proyecto es la carpeta.")
	}
	return p.proyectoDelDeJig(estado.Project)
}

// proyectoDelDeJig es el único proyecto a la vista vinculado a ese proyecto de jig.
func (p *peticion) proyectoDelDeJig(deJig string) (string, error) {
	de := "«" + linea(deJig) + "»"
	q := url.Values{"limit": {"100"}}
	var hay []string
	for vuelta := 0; ; vuelta++ {
		if vuelta == maxVueltasDeProyectos {
			return "", uso("Ves demasiados proyectos para saber cuál es el único vinculado al de jig " + de + ".")
		}
		datos, err := p.api(http.MethodGet, "/api/v1/projects", q, nil)
		if err != nil {
			return "", err
		}
		var pg pagina[proyectoSubido]
		if json.Unmarshal(datos, &pg) != nil {
			return "", fallo(salidaServidor, ilegibleRespuesta)
		}
		for _, x := range pg.Data {
			if x.JigProject == deJig && reProyecto.MatchString(x.Org+"/"+x.Slug) {
				hay = append(hay, x.Org+"/"+x.Slug)
			}
		}
		if pg.NextCursor == nil || *pg.NextCursor == "" {
			break
		}
		q.Set("cursor", *pg.NextCursor)
	}
	switch len(hay) {
	case 0:
		return "", uso("Ningún proyecto que veas está vinculado al de jig " + de + ".")
	case 1:
		return hay[0], nil
	}
	return "", uso("Varios proyectos están vinculados al de jig " + de + ": " + strings.Join(hay, ", ") + ".")
}

// conProyectoDeCarpeta antepone a lo escrito el proyecto de la carpeta dir.
func (p *peticion) conProyectoDeCarpeta(o orden, dir string, sueltos []string) ([]string, error) {
	proyecto, err := p.proyectoDeLaCarpeta(dir)
	if err != nil {
		var f *falla
		if errors.As(err, &f) && (f.salida == salidaSesion || f.salida == salidaPermiso || f.salida == salidaServidor) {
			return nil, err
		}
		return nil, uso("No se sacó el proyecto de la carpeta de jig: " + err.Error() + "\nDilo en la orden. Uso: " + usoDe(o))
	}
	p.proyectoPuesto = proyecto + p.tr(" (el de esta carpeta de jig)")
	// «./docs/api» es como se escribe una ruta que parece un proyecto.
	if len(sueltos) > 0 && strings.HasPrefix(o.args, "<org/proyecto> <ruta") {
		sueltos = slices.Clone(sueltos)
		sueltos[0] = strings.TrimPrefix(sueltos[0], "./")
	}
	return append([]string{proyecto}, sueltos...), nil
}

// decirProyecto: si la orden cambió algo sin que el proyecto se escribiera, dice cuál fue. Con --json y un fallo, por la
// salida de errores va el JSON del servidor y nada más.
func (p *peticion) decirProyecto(err error) {
	if p.proyectoPuesto == "" || !p.porVencer.huboCambios() || (err != nil && p.json()) {
		return
	}
	fmt.Fprintf(p.err, "Proyecto usado: %s.\n", linea(p.proyectoPuesto))
}
