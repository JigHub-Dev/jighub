package vbase

// HomeVM es el dato de Inicio.
type HomeVM struct {
	Page
	Social     *SocialVM
	Health     CodeHealth
	Acerca     *AcercaVM
	Home       *HomeExtra
	Readme     string        // HTML seguro; vacío si no hay README
	Index      []HomeHeading // solo si el README es largo
	EditHref   string        // «Editar», para quien puede
	Write      string        // «Añade un README», para quien puede y el proyecto no tiene
	ReadmeHref string        // el archivo, por si el README no se puede pintar
	Image      string        // la imagen propia del proyecto, para la cabecera; vacía si no subieron ninguna
	Talk       []HomeTalk    // discusiones fijadas y anuncios recientes (inicio_discusiones.go)
	Clone      string        // orden para clonar sin cuenta; vacía: no se ofrece (clonar.go)
}

// HomeHeading es una entrada del índice del README.
type HomeHeading struct {
	ID, Text string
	Level    int // sangría en el índice de un archivo (code_indice.go)
}
