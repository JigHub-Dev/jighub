package vbase

import (
	"jighub/internal/proposals"
	"slices"
	"strconv"
	"strings"
)

// PullVM es la pantalla «Traer lo nuevo».
type PullVM struct {
	Page
	Ref        ProjectRef
	OriginName string // vacío: no hay un original del que traer, y no se dice por qué
	OriginHref string
	Pull       proposals.Pull
	Signed     map[uint64]string // de los cambios unidos desde una propuesta: quién la propuso y quién la unió
	Problem    string            // por qué no se puede calcular ese rango
	Zones      []string          // zonas protegidas que tocan los archivos que entran: al pulsar queda esperando aprobación
	ZonePaths  []string          // cuáles de los que entran están en ellas
	ZoneUnsure string            // aviso de que de alguno no se pudo saber: se trata como si tocara una zona
	Config     []PullConfigVM
	ReviewHeld bool // el proyecto exige revisión: se enseña lo que hay, sin botón de traer
}

// PullConfigVM es lo que cambia en un jig.toml, en texto: es donde están las órdenes que ejecuta el servidor.
type PullConfigVM struct {
	Path   string
	Lines  []DiffLine
	Hidden int
	Cut    bool // el diff no se ve entero (sin comparar o recortado): no se puede decidir sobre él desde aquí
}

// configChoice dice si la casilla de jig.toml se puede ofrecer: otra organización, algo que traer y todo lo que cambia a la vista.
func (vm PullVM) configChoice() bool {
	return vm.Pull.Foreign && len(vm.Config) > 0 && !slices.ContainsFunc(vm.Config, func(c PullConfigVM) bool { return c.Cut })
}

// configApart es lo excluido que se podría traer marcando la casilla; configClashing, lo que choca y no.
func (vm PullVM) configApart() []string { return vm.excludedIf(true) }

func (vm PullVM) configClashing() []string { return vm.excludedIf(false) }

func (vm PullVM) excludedIf(mergeable bool) []string {
	var out []string
	for _, p := range vm.Pull.Excluded {
		if slices.ContainsFunc(vm.Pull.Config, func(c proposals.ConfigChange) bool { return c.Path == p }) == mergeable {
			out = append(out, p)
		}
	}
	return out
}

func aheadText(n int) string {
	return "El original va " + Plural(n, "cambio", "cambios") + " por delante."
}

func pullOpLabel(op string) string {
	switch op {
	case "add":
		return "Nuevo"
	case "delete":
		return "Se borra"
	}
	return "Cambia"
}

// zoneHoldText dice, antes de pulsar, que el cambio no va a entrar directo.
func zoneHoldText(zones, paths []string) string {
	const most = 5
	list := strings.Join(paths[:min(len(paths), most)], ", ")
	if len(paths) > most {
		list += " y " + strconv.Itoa(len(paths)-most) + " más"
	}
	name := "la zona protegida "
	if len(zones) > 1 {
		name = "las zonas protegidas "
	}
	return "No entra directo. Toca " + name + strings.Join(zones, ", ") + " (" + list + "): al pulsar queda esperando en «Aprobaciones» y entra cuando lo apruebe alguien que no haya puesto nada en él."
}
