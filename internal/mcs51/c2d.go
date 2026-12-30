package mcs51

import _ "embed"

type C2DMode uint8

const (
	C2DOff C2DMode = iota
	C2DGPIO
	C2DPico
)

//go:embed runtime/c2d.c
var c2dRuntime []byte
