//go:build !windows && !darwin && (!linux || (!amd64 && !arm64))

package probe

import (
	"fmt"
	"runtime"
)

func openBulk(Device) (bulk, error) {
	return nil, fmt.Errorf("native USB unavailable on %s", runtime.GOOS)
}
