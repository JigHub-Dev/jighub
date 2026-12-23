package notify

// followVerbs dice, para el correo y el teléfono, qué pasó en algo que la persona sigue (avisos de internal/conv/seguidores.go).
var followVerbs = map[string]string{
	"follow_comment":  "comentó en",
	"follow_version":  "subió una versión de",
	"follow_merged":   "unió",
	"follow_closed":   "cerró",
	"follow_approved": "dio el visto bueno a",
	"follow_changes":  "pidió cambios en",
}

// FollowVerb es el verbo de un aviso a quien sigue; false si kind no es de esos.
func FollowVerb(kind string) (string, bool) {
	v, ok := followVerbs[kind]
	return v, ok
}
