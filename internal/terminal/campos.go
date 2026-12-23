package terminal

// «--campos a,b,c.d»: el JSON recortado a lo pedido, para que a quien lo lee (un agente) le cueste menos contexto. Se
// aplica en escribeJSON, por donde sale el JSON de todas las órdenes; los errores van por otro lado y salen enteros.

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
)

// maxNombresDichos es cuántos nombres de campo dice un error como mucho.
const maxNombresDichos = 60

// arbolCampos es lo pedido: cada nombre y, debajo, lo que se quiere de él (nil: entero).
type arbolCampos map[string]arbolCampos

// recortada es la salida de una orden con --campos. Lo que no es JSON pasa tal cual.
type recortada struct {
	io.Writer
	campos arbolCampos
	mal    *falla // lo pedido no está en la respuesta
}

// conCampos corre `hacer` con su JSON recortado a lo pedido.
func (p *peticion) conCampos(pedido string, hacer func() error) error {
	campos, err := leerCampos(pedido)
	if err != nil {
		return err
	}
	p.marcas["json"] = true
	r := &recortada{Writer: p.e.Salida, campos: campos}
	p.e.Salida = r
	err = hacer()
	if r.mal != nil { // gana a como la orden haya envuelto el fallo de escribir
		return r.mal
	}
	return err
}

// sacarCampos quita --campos de los argumentos de «ayuda», que no pasa por el lector de opciones de las órdenes.
func sacarCampos(args []string) (resto []string, pedido string, hay bool) {
	for i := 0; i < len(args); i++ {
		nombre, valor, pegado := strings.Cut(args[i], "=")
		if nombre != "--campos" {
			resto = append(resto, args[i])
			continue
		}
		if !pegado && i+1 < len(args) {
			i++
			valor = args[i]
		}
		pedido, hay = valor, true
	}
	return resto, pedido, hay
}

func leerCampos(pedido string) (arbolCampos, error) {
	todo := arbolCampos{}
	for _, uno := range strings.Split(pedido, ",") {
		partes := strings.Split(strings.TrimSpace(uno), ".")
		if slices.Contains(partes, "") {
			return nil, uso("--campos son nombres separados por comas, como number,title,author.name.")
		}
		nivel := todo
		for i, nombre := range partes {
			dentro, ya := nivel[nombre]
			if i == len(partes)-1 {
				nivel[nombre] = nil
				break
			}
			if ya && dentro == nil { // ya se pidió entero
				break
			}
			if !ya {
				dentro = arbolCampos{}
				nivel[nombre] = dentro
			}
			nivel = dentro
		}
	}
	return todo, nil
}

// recorta deja de la respuesta solo lo pedido. De una lista {data:[…], next_cursor} lo pedido es de cada elemento; se
// conservan next_cursor y los demás valores sueltos (truncated, total…), que dicen si la lista está entera. Un objeto o una
// lista junto a «data» solo sale si se nombra y ningún elemento tiene un campo que se llame así.
func (a arbolCampos) recorta(v any) (any, error) {
	m, _ := v.(map[string]any)
	datos, esLista := m["data"].([]any)
	if !esLista {
		if err := a.comprobar([]any{v}, ""); err != nil {
			return nil, err
		}
		return a.deja(v), nil
	}
	out := map[string]any{}
	deElemento := maps.Clone(a)
	for nombre, valor := range m {
		if nombre == "data" {
			continue
		}
		if dentro, pedido := a[nombre]; pedido && !algunoTiene(datos, nombre) {
			delete(deElemento, nombre)
			if dentro != nil {
				if err := dentro.comprobar([]any{valor}, nombre+"."); err != nil {
					return nil, err
				}
				valor = dentro.deja(valor)
			}
			out[nombre] = valor
			continue
		}
		switch valor.(type) {
		case map[string]any, []any:
		default:
			out[nombre] = valor
		}
	}
	if err := deElemento.comprobar(datos, ""); err != nil {
		return nil, err
	}
	out["data"] = deElemento.deja(datos)
	return out, nil
}

// comprobar dice si algo de lo pedido no está en ninguno de los objetos de ese sitio (con listas, en ninguno de sus
// elementos). Sin ningún objeto que mirar (lista vacía, null) no se puede saber, y vale.
func (a arbolCampos) comprobar(valores []any, antes string) error {
	if len(a) == 0 {
		return nil
	}
	var objetos []map[string]any
	suelto := false
	for _, v := range valores {
		suelto = objetosDe(v, &objetos) || suelto
	}
	if len(objetos) == 0 {
		switch {
		case !suelto:
			return nil
		case antes == "":
			return errors.New("Esta respuesta no tiene campos que elegir: quita --campos.")
		}
		return fmt.Errorf("«%s» no tiene campos dentro: quita lo que va detrás.", linea(strings.TrimSuffix(antes, ".")))
	}
	for _, nombre := range slices.Sorted(maps.Keys(a)) {
		var hijos []any
		for _, o := range objetos {
			if x, hay := o[nombre]; hay {
				hijos = append(hijos, x)
			}
		}
		if len(hijos) == 0 {
			return fmt.Errorf("No existe el campo «%s». Los que hay: %s.", linea(antes+nombre), nombresDe(objetos, antes))
		}
		if dentro := a[nombre]; dentro != nil {
			if err := dentro.comprobar(hijos, antes+nombre+"."); err != nil {
				return err
			}
		}
	}
	return nil
}

// deja devuelve v con solo lo pedido; en una lista, de cada elemento. Los números siguen siendo los que llegaron.
func (a arbolCampos) deja(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for nombre, dentro := range a {
			valor, hay := x[nombre]
			if !hay {
				continue
			}
			if dentro != nil {
				valor = dentro.deja(valor)
			}
			out[nombre] = valor
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i := range x {
			out[i] = a.deja(x[i])
		}
		return out
	}
	return v
}

// objetosDe junta los objetos que hay en v, entrando en las listas; dice si además hay algún valor que no es objeto, lista
// ni null.
func objetosDe(v any, objetos *[]map[string]any) (suelto bool) {
	switch x := v.(type) {
	case map[string]any:
		*objetos = append(*objetos, x)
	case []any:
		for _, y := range x {
			suelto = objetosDe(y, objetos) || suelto
		}
	case nil:
	default:
		return true
	}
	return suelto
}

func algunoTiene(datos []any, nombre string) bool {
	return slices.ContainsFunc(datos, func(x any) bool {
		o, _ := x.(map[string]any)
		_, hay := o[nombre]
		return hay
	})
}

// nombresDe son los nombres de los campos que hay en esos objetos, sin sus valores.
func nombresDe(objetos []map[string]any, antes string) string {
	todos := map[string]bool{}
	for _, o := range objetos {
		for nombre := range o {
			todos[nombre] = true
		}
	}
	if len(todos) == 0 {
		return "ninguno"
	}
	nombres := slices.Sorted(maps.Keys(todos))
	mas := ""
	if len(nombres) > maxNombresDichos {
		mas = fmt.Sprintf(" y %d más", len(nombres)-maxNombresDichos)
		nombres = nombres[:maxNombresDichos]
	}
	for i := range nombres {
		nombres[i] = linea(antes + nombres[i])
	}
	return strings.Join(nombres, ", ") + mas
}
