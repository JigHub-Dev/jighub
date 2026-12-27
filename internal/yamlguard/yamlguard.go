// Package yamlguard lee un YAML de cualquiera antes de que yaml.v3 lo decodifique en datos.
package yamlguard

import (
	"fmt"

	"gopkg.in/yaml.v3"

	"jighub/internal/ajeno"
	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// maxRepeated son las claves repetidas que se cuentan antes de dejarlo.
const maxRepeated = 10

var errTooManyKeys = idioma.NuevoError(textos.ProyectoBaseBYamlClaves)

// Parse devuelve el árbol del primer documento de data, si ningún diccionario trae claves repetidas ni más de maxKeys.
// Al decodificar, yaml.v3 compara cada clave con todas las demás y apunta un error por cada pareja repetida: 64 KiB de
// «{a,a,a…}» piden cientos de gigas y tumban el proceso. Leer el árbol no hace esa comparación. Las claves repetidas salen
// como el mismo *yaml.TypeError que daría yaml.v3.
func Parse(data []byte, maxKeys int) (out *yaml.Node, err error) {
	defer ajeno.Red("yaml", func(e error) { out, err = nil, e })
	return parseHere(data, maxKeys)
}

func parseHere(data []byte, maxKeys int) (*yaml.Node, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	type key struct {
		kind  yaml.Kind
		value string
	}
	var repeated []string
	for pending := []*yaml.Node{&doc}; len(pending) > 0 && len(repeated) < maxRepeated; {
		n := pending[len(pending)-1]
		pending = append(pending[:len(pending)-1], n.Content...)
		if n.Kind != yaml.MappingNode {
			continue
		}
		if len(n.Content) > 2*maxKeys {
			return nil, errTooManyKeys
		}
		seen := make(map[key]int, len(n.Content)/2)
		for i := 0; i+1 < len(n.Content) && len(repeated) < maxRepeated; i += 2 {
			k := n.Content[i]
			id := key{k.Kind, k.Value}
			if line, ok := seen[id]; ok {
				repeated = append(repeated, fmt.Sprintf("line %d: mapping key %#v already defined at line %d", k.Line, k.Value, line))
				continue
			}
			seen[id] = k.Line
		}
	}
	if len(repeated) > 0 {
		return nil, &yaml.TypeError{Errors: repeated}
	}
	return &doc, nil
}
