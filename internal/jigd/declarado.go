package jigd

// ListedMotive es el motivo tal como sale en las listas: de uno declarado cuyo motivo el origen no publicó se dice eso en vez de
// dejar el hueco.
func (r Record) ListedMotive() string {
	if r.Motive == "" && r.Omits(OmittedMotive) {
		return "motivo no publicado"
	}
	return r.Motive
}
