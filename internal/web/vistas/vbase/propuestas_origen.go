package vbase

// PropOrigin es lo que quien mira puede saber del origen de una propuesta entre proyectos. Sin Name no lleva nada del proyecto
// (ni nombre, ni dirección, ni rango): es uno que no puede ver o, con Gone, uno que ya no existe.
type PropOrigin struct {
	Gone     bool
	Name     string // «org/proyecto»
	Base     string // su dirección
	Trunk    string // "" es `principal`
	From, To uint64
	Rev      int // la versión que trajo el rango, si no es la que se mira (0: es esa)
}

// PropMoved es el aviso de que el original avanzó y choca, con adónde ir para traerlo.
type PropMoved struct {
	Behind  int
	Derived string // organización/proyecto
	Href    string // su página de traer
}
