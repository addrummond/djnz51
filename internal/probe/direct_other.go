//go:build !linux || (!arm64 && !amd64 && !arm)

package probe

import (
	"fmt"
	"os"
)

func (d Direct) withWire(func(*wire) error) error {
	return fmt.Errorf("direct GPIO transport requires Linux on arm64, arm or amd64")
}

func (d Direct) openConsole(int) (*os.File, error) { return nil, d.withWire(nil) }
func (d Direct) openEdges() (*os.File, error)      { return nil, d.withWire(nil) }
