package terminal

// issueTableros es `jh issue tableros`: en qué tableros está un issue y con qué valores.
func (p *peticion) issueTableros() error {
	ruta, err := p.issueRuta()
	if err != nil {
		return err
	}
	return leer(p, ruta+"/boards", nil, func(d struct {
		Data []struct {
			Board    int    `json:"board"`
			Title    string `json:"title"`
			Closed   bool   `json:"closed"`
			ItemID   string `json:"item_id"`
			Archived bool   `json:"archived"`
			Fields   []struct {
				Name  string `json:"name"`
				Value string `json:"value"`
			} `json:"fields"`
		} `json:"data"`
	}) {
		if len(d.Data) == 0 {
			p.di("No está en ningún tablero que puedas leer.")
		}
		for _, b := range d.Data {
			marcas := ""
			if b.Closed {
				marcas += " (tablero cerrado)"
			}
			if b.Archived {
				marcas += " (archivado)"
			}
			p.di("Tablero %d: %s%s, ítem %s", b.Board, linea(b.Title), marcas, linea(b.ItemID))
			for _, f := range b.Fields {
				p.di("  %s: %s", linea(f.Name), linea(f.Value))
			}
		}
	})
}
