//go:build !amd64 && !arm64 && !arm

package probe

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
)

func configure(f *os.File, baud int) error {
	cmd := exec.Command("stty", "raw", "-echo", "clocal", "-crtscts", "cs8", "-parenb", "-cstopb", strconv.Itoa(baud))
	cmd.Stdin = f
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%w: %s", err, output)
	}
	return nil
}
