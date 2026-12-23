package vbase

// BadgeVM es lo que enseña Ajustes del proyecto sobre la insignia.
type BadgeVM struct {
	Public   bool   // solo un proyecto público la sirve
	Markdown string // lo que se pega en el README
	Preview  string // ruta de la imagen (la del propio sitio)
	Visib    string // «Privado», «Interno»…, para decir por qué no se ve
	More     []BadgeSnippet
	Manual   ManualBadgesVM // las que se publican a mano (insignia_publicada.go)
}

// BadgeSnippet es otra insignia para el README, con su vista previa y el texto para copiar.
type BadgeSnippet struct {
	ID       string // para el id del campo en la página
	Title    string
	Preview  string // ruta de la imagen en el propio sitio
	Markdown string
}
