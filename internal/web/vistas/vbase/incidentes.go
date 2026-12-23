package vbase

import (
	"strconv"
)

func TxRef(tx uint64) string { return "@" + strconv.FormatUint(tx, 10) }
