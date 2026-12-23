package openapi

import (
	"errors"
	"strings"
	"testing"
)

const sample = `openapi: 3.0.3
info: {title: Tienda, version: "1.2"}
tags: [{name: pedidos}]
paths:
  /pedidos/{id}:
    parameters:
      - {name: id, in: path, required: true, schema: {type: string, format: uuid}}
    get:
      tags: [pedidos]
      summary: Un pedido
      responses:
        200:
          description: Bien
          content: {application/json: {schema: {$ref: "#/components/schemas/Pedido"}}}
    delete:
      deprecated: true
      responses: {"204": {description: Borrado}}
components:
  schemas:
    Pedido:
      type: object
      required: [id]
      properties:
        id: {type: string}
        lineas: {type: array, items: {$ref: "#/components/schemas/Linea"}}
`

func TestParse(t *testing.T) {
	d, err := Parse([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	if d.Title != "Tienda" || d.Spec != "3.0.3" || d.Ops != 2 || len(d.Groups) != 2 || d.Groups[0].Name != "pedidos" || d.Groups[1].Name != "Sin etiqueta" {
		t.Fatalf("%+v", d)
	}
	get := d.Groups[0].Ops[0]
	if get.Method != "GET" || len(get.Params) != 1 || get.Params[0].Type != "string (uuid)" || !get.Params[0].Required {
		t.Errorf("%+v", get)
	}
	if r := get.Responses[0]; r.Code != "200" || r.Type != "application/json: Pedido" {
		t.Errorf("%+v", r)
	}
	if s := d.Schemas[0]; s.Name != "Pedido" || len(s.Fields) != 2 || s.Fields[1].Type != "[]Linea" || !s.Fields[0].Required {
		t.Errorf("%+v", s)
	}
}

func TestParseRechazos(t *testing.T) {
	bomb := "a: &a [x,x,x,x,x,x,x,x,x,x]\n"
	for i, prev := 0, "a"; i < 8; i++ {
		name := prev + "b"
		bomb += name + ": &" + name + " [" + strings.Repeat("*"+prev+",", 9) + "*" + prev + "]\n"
		prev = name
	}
	for _, s := range []string{"", "hola", `{"a":1}`, "openapi: 3.0.0\n", "{", bomb + "openapi: 3\npaths: {x: {}}\n", strings.Repeat("x", MaxBytes+1)} {
		if _, err := Parse([]byte(s)); !errors.Is(err, ErrNotAPI) {
			t.Errorf("%.40q: %v", s, err)
		}
	}
}
