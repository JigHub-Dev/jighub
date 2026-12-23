package vcodigo

// TalkRow es una mención lista para pintar.
type TalkRow struct {
	Href, Label string
	Where       string // «líneas 3 a 9», o por qué no se sabe
	Anchor      string // #L3-L9 en la versión que se mira; "" si no está
	From, To    int    // para marcar las que tocan la selección
	Author      string
	Cited       string // «@12»: la versión que miraba quien lo escribió
}

// TalksVM es el dato del trozo que va bajo la barra del archivo.
type TalksVM struct {
	Rows []TalkRow
	More bool
}
