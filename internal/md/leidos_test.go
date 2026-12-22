package md

import "context"

// Lo que se lee de un texto, para las pruebas que no miran el error (aquí se lee en el mismo proceso).
func tokensOf(src []byte) []Token   { v, _ := Tokens(context.Background(), src); return v }
func tasksOf(src []byte) TaskCount  { v, _ := Tasks(context.Background(), src); return v }
func neutralized(src string) string { v, _ := Neutralize(context.Background(), src); return v }
func qualified(src, project string) string {
	v, _ := Qualify(context.Background(), src, project)
	return v
}
