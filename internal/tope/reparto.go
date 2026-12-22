package tope

// El reparto del límite de memoria del servicio (MemoryMax en systemd, mem_limit en compose). Lo que tiene tope propio en el
// proceso y en sus hijos no pasa de tres cuartas partes de él: las memorias (Caches), los cuerpos en recepción, los procesos que
// pintan (internal/pintor) y los trabajos pesados (memoria.go), que se quedan con lo que sobra. El resto es del propio servidor.
// Una memoria nueva se añade aquí como campo de Caches, y pintor.TestDeclaredMemoryFits la suma sola.

// MinLimit es el menor límite admitido para `jighub serve` (docs/DESPLIEGUE.md).
const MinLimit = 768 << 20

// BodyMemory es lo más que ocupan en memoria los cuerpos en recepción (cuerpo.go).
const BodyMemory = memoryBodies

// PainterMemory es lo que ocupa un proceso pintor pintando; hay como mucho MaxPainters.
const (
	PainterMemory = 176 << 20
	MaxPainters   = 3
)

// cacheFloor es lo menos que se deja a las memorias antes de sumar un pintor: ceden ellas antes que el segundo.
const cacheFloor = 96 << 20

// Painters es cuántos pintores caben con ese límite (0: sin límite conocido); siempre hay uno. Con el mínimo, uno; con
// 896 MiB, dos.
func Painters(limit int64) int {
	if limit <= 0 {
		return MaxPainters
	}
	return int(min(max((Declarable(limit)-BodyMemory-MinTotal-cacheFloor)/PainterMemory, 1), MaxPainters))
}

// Caches es lo más que retiene, en bytes, cada memoria del servidor.
type Caches struct {
	Web     int64 // lecturas y páginas de la web
	Live    int64 // permisos de los flujos en vivo
	ETag    int64 // lecturas de jigd por red
	Images  int64 // imágenes de fuera
	Painted int64 // textos ya pintados
	Math    int64 // fórmulas ya convertidas
	Designs int64 // diseños de perfil publicados
	Lists   int64 // listas de archivos de la búsqueda de texto
}

// OwnCaches son las de este proceso.
var OwnCaches = CachesFor(Limit())

// CachesFor las calcula para un límite del servicio; sin límite conocido (0), como con el mínimo. Cada una es una parte del
// límite; si juntas no caben al lado de los pintores, todas ceden en la misma proporción.
func CachesFor(limit int64) Caches {
	if limit <= 0 {
		limit = MinLimit
	}
	share := func(parts, most int64) int64 { return min(limit/parts, most) }
	c := Caches{
		Web:     share(12, 128<<20),
		Live:    share(192, 8<<20),
		ETag:    share(24, 64<<20),
		Images:  share(24, 48<<20),
		Painted: share(24, 32<<20),
		Math:    share(192, 4<<20),
		Designs: share(96, 16<<20),
		Lists:   share(24, 256<<20),
	}
	room := max(Declarable(limit)-BodyMemory-MinTotal-int64(Painters(limit))*PainterMemory, cacheFloor/3)
	if sum := c.Web + c.Live + c.ETag + c.Images + c.Painted + c.Math + c.Designs + c.Lists; sum > room {
		for _, v := range []*int64{&c.Web, &c.Live, &c.ETag, &c.Images, &c.Painted, &c.Math, &c.Designs, &c.Lists} {
			*v = *v * room / sum
		}
	}
	return c
}

// Declarable es lo que se puede repartir de un límite.
func Declarable(limit int64) int64 { return limit / 4 * 3 }

// unclaimed es lo que queda de un límite para los trabajos pesados y los procesos hijos.
func unclaimed(limit int64) int64 {
	c := CachesFor(limit)
	return Declarable(limit) - c.Web - c.Live - c.ETag - c.Images - c.Painted - c.Math - c.Designs - c.Lists - BodyMemory
}
