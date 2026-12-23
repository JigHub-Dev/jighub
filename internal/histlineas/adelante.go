package histlineas

// Forward es el camino de ida de Walk: lleva el tramo from..to del lado viejo de un diff unificado a la numeración del nuevo.
// touched dice si el cambio tocó algo de dentro (entonces el tramo abarca lo que lo reemplazó, y nto < nfrom si no quedó nada).
// ok es false si el diff no se entiende.
func Forward(diff string, from, to int) (nfrom, nto int, touched, ok bool) {
	_, blocks, ok := parse(diff)
	if !ok {
		return 0, 0, false, false
	}
	nfrom, nto = from, to
	var shiftFrom, shiftTo int
	var headIn, tailIn bool
	for _, k := range blocks {
		switch {
		case k.old+k.nDel <= from: // queda antes (una inserción justo delante también)
			shiftFrom += k.nAdd - k.nDel
			shiftTo += k.nAdd - k.nDel
		case k.old > to:
		default:
			touched = true
			if k.old <= from { // cubre el principio
				nfrom, headIn = k.new, true
			}
			if to < k.old+k.nDel { // cubre el final
				nto, tailIn = k.new+k.nAdd-1, true
			} else {
				shiftTo += k.nAdd - k.nDel
			}
		}
	}
	if !headIn {
		nfrom = from + shiftFrom
	}
	if !tailIn {
		nto = to + shiftTo
	}
	return nfrom, nto, touched, true
}
