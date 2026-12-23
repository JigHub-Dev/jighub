package vbase

// ActAsNotice es el aviso de permiso que falta.
type ActAsNotice struct {
	Admin  bool   // quien mira administra la instalación
	File   string // jigd.toml de la instalación (solo con Admin)
	Lines  string // lo que hay que poner (solo con Admin)
	Allow  string // la línea `allow`, para decirlo en una frase (solo con Admin)
	Admins string // a quién pedírselo («@ana, @luis»; sin Admin)
}
