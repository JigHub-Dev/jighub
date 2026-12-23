package vbase

// ProfileIntroVM es lo que el perfil muestra sobre las cifras: el README y lo fijado.
type ProfileIntroVM struct {
	HTML        string // README ya renderizado y saneado
	FromProject bool
	Pins        []CardVM
	EditHref    string // vacío si quien mira no puede editar
}

func (v ProfileIntroVM) Empty() bool { return v.HTML == "" && len(v.Pins) == 0 }

// PinOption es un proyecto que se puede fijar.
type PinOption struct {
	ID    string
	Title string
}
