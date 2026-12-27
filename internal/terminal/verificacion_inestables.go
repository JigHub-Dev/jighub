package terminal

// jh verificacion inestables: las pruebas inestables del proyecto o, con --todas, también las que fallan seguidas
// (internal/api/verificacion_inestables.go, donde está el tope).

import "time"

var ordenVerificacionInestables = orden{ruta: "verificacion inestables", args: "<org/proyecto>", opts: "[--todas] " + optPagina, n: 1, valores: []string{"limite", "cursor"}, marcas: []string{"todas"},
	hacer: (*peticion).verificacionInestables,
	ayuda: "Las pruebas inestables: cuántas veces fallaron, cuántas pasaron al reintentar y cuándo fue la última. Con --todas, también las que fallan seguidas sin haber pasado al reintentar. El verificador entrega 20 como mucho, las primeras en orden alfabético: puede haber más, y que una no salga no quiere decir que no haya fallado."}

func (p *peticion) verificacionInestables() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	vacio := p.tr("El verificador no da ninguna prueba inestable (entrega 20 como mucho, en orden alfabético).")
	if p.marcas["todas"] {
		q.Set("all", "true")
		vacio = p.tr("El verificador no da ninguna prueba: solo guarda las que fallan seguidas o han pasado al reintentar.")
	}
	return lista(p, base+"/verification/flaky-tests", q, vacio, func(x struct {
		Test        string     `json:"test"`
		Fails       int        `json:"fails"`
		FlakyPasses int        `json:"flaky_passes"`
		Unstable    bool       `json:"unstable"`
		Last        *time.Time `json:"last_failed_at"`
	}) {
		marca, ultima := "", ""
		if x.Unstable {
			marca = "(inestable)"
		}
		if x.Last != nil {
			ultima = p.tr("última ") + fecha(*x.Last)
		}
		p.di("%s", partes(linea(x.Test), marca, "fallos "+n10(uint64(x.Fails)), p.tr("pasó al reintentar ")+n10(uint64(x.FlakyPasses)), ultima))
	})
}
