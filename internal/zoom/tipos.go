// Package zoom agrupa la historia del tronco principal en tres niveles (capítulos, pedidos o encargos y cambios) y señala las
// zonas calientes. Todo sale del índice del tronco: sin modelos y sin que nadie escriba nada. Devuelve piezas (etiquetas,
// palabras, carpetas, números), no frases: la pantalla las compone en el idioma de quien mira.
//
// Uso, desde la página de historia (quien llama ya comprobó que quien mira ve el proyecto y puso el índice al día, como hace
// codeHistory con ensurePaths):
//
//	var memoria zoom.Memoria // una por servidor (un campo de web.Server); el valor cero vale
//	h, err := memoria.Historia(ctx, s.q, ref.Org.Slug, ref.Project, upTo)
//	cap, ok := h.Capitulo(id)                // nivel 2: cap.Grupos y cap.Sueltos
//	g, ok := cap.Grupo(gid)                  // nivel 3: g.Cambios son los @N; las filas se pintan como siempre
//
// Lo que devuelve se comparte entre visitas: no se modifica. No depende de quién mira: las tareas y los títulos van siempre
// con las claves tapadas y sin correos, también para los miembros.
package zoom

import "time"

// Historia es el nivel 1 de un proyecto hasta un @N.
type Historia struct {
	Hasta     uint64     // el último @N agrupado; menor que el pedido si el índice de rutas va por detrás
	Cambios   int        // cuántos cambios hay
	Capitulos []Capitulo // del más nuevo al más viejo
	Calientes Calientes  // las zonas calientes de toda la historia
}

// Cierre dice por qué termina un capítulo.
type Cierre string

const (
	CierreAbierto Cierre = ""        // el de ahora: sigue creciendo
	CierreVersion Cierre = "version" // se publicó una versión (Capitulo.Version)
	CierrePausa   Cierre = "pausa"   // nadie entró nada en un rato largo
	CierreTema    Cierre = "tema"    // el trabajo se fue a otra parte del código
	CierreTiempo  Cierre = "tiempo"  // llevaba una semana
)

// Capitulo es un tramo seguido de la historia.
type Capitulo struct {
	// ID es «c<primer @N>»: no cambia al entrar cambios. Va en la dirección; Historia.Capitulo lo resuelve aunque un corte
	// posterior (una versión publicada con retraso) haya movido los límites.
	ID            string
	Desde, Hasta  uint64 // primer y último @N, los dos incluidos
	Inicio, Fin   time.Time
	Cierre        Cierre
	Version       string // la etiqueta de la versión que lo cierra, si la hay; "" si no
	VersionTitulo string // el título que le pusieron a la versión

	// El nombre por defecto, en piezas: la frase del pedido o de la tarea que destaca (puede venir vacía) y, sin ella, la fecha y
	// las partes.
	Frase  string
	Partes []Parte // las partes del código que más se movieron, de más a menos (como mucho 4)

	// El título escrito (titulos.go): Titulo es el que se enseña, nil si va el nombre por defecto. Guardado es la versión de la fila
	// guardada (0: no hay), aunque no se enseñe. Pendiente: está cerrado y le falta título o el que tiene es de cuando no lo
	// estaba. Temas son sus tareas con cuántos cambios reunió cada una, de más a menos.
	Titulo    *Titulo
	Guardado  int32
	Pendiente bool
	Temas     []Tema

	Cambios   int
	Deshechos int // cambios del capítulo que después se deshicieron

	Personas []Quien // quién, de más a menos cambios
	Agentes  []Quien // las conversaciones (raíz del nombre del agente), de más a menos (como mucho 6)
	NAgentes int     // cuántas conversaciones en total

	Grupos    []Grupo  // nivel 2: pedidos y encargos, el que se movió último primero
	NPedidos  int      // cuántos de Grupos son pedidos (un issue con sus sub-issues)
	Sueltos   []uint64 // cambios que no son de ningún grupo, del más nuevo al más viejo
	SinPedido int      // cambios que no son de ningún pedido (los de los encargos y los sueltos)
}

// Parte es una parte del código y cuántos cambios la tocaron.
type Parte struct {
	Ruta    string // carpeta, sin «/» final: «internal/codesearch»
	Nombre  string // su nombre corto: «codesearch»
	Cambios int
}

// Quien es una persona o una conversación y cuántos cambios entró.
type Quien struct {
	Nombre  string
	Cambios int
}

// Clase dice qué es un grupo del nivel 2.
type Clase string

const (
	ClasePedido  Clase = "pedido"  // un issue con sus sub-issues
	ClaseEncargo Clase = "encargo" // sin pedido: los cambios de una conversación
	ClaseTarea   Clase = "tarea"   // sin pedido: la misma tarea entrada desde varias conversaciones
)

// Grupo es un pedido o lo que hace sus veces.
type Grupo struct {
	ID    string // «p<número del issue>» o «g<primer @N>»; estable dentro de su capítulo
	Clase Clase
	Issue int // ClasePedido: el número del issue de arriba
	// Titulo es el del issue o la tarea que más cambios tiene, tal como se escribió; "" si ninguna dice nada.
	Titulo  string
	Tareas  int // cuántas tareas distintas junta
	Persona string
	Agente  string // ClaseEncargo: la conversación
	Agentes int    // cuántas conversaciones

	Desde, Hasta uint64
	Inicio, Fin  time.Time
	Cambios      []uint64 // del más nuevo al más viejo
	Deshechos    int
	Partes       []Parte // como mucho 3
}

// Calientes dice dónde chocan más los agentes y dónde se deshace más.
type Calientes struct {
	// Cruces: partes donde distintas conversaciones tocaron el mismo archivo con menos de VentanaCruce entre sus cambios.
	// Es una aproximación: el índice no guarda los choques que jig resolvió al unir.
	Cruces []Caliente
	// Deshechos: partes con más cambios deshechos.
	Deshechos []Caliente
}

// VentanaCruce es el rato en que dos conversaciones sobre el mismo archivo cuentan como cruce.
const VentanaCruce = 30 * time.Minute

// Caliente es una parte del código de Calientes.
type Caliente struct {
	Ruta     string
	Nombre   string
	Veces    int // cruces o cambios deshechos
	Cambios  int // cuántos cambios tocaron la parte
	Archivos []ArchivoCaliente
}

// ArchivoCaliente es uno de los archivos que más pesan en una zona.
type ArchivoCaliente struct {
	Ruta  string
	Veces int
}
