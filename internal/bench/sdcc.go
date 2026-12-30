package bench

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/addrummond/djnz51/internal/sim"
)

func checkSDCC(dir string, w workload) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, args := range [][]string{{"-c", "mix.c"}, {"test.c", "mix.rel"}} {
		cmd := exec.CommandContext(ctx, "sdcc", append([]string{"-mmcs51", "--std-c11", "--debug"}, args...)...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("%w: %s", err, out)
		}
	}
	data, err := os.ReadFile(filepath.Join(dir, "test.map"))
	if err != nil {
		return err
	}
	box, err := sdccMailbox(driver, data)
	if err != nil {
		return err
	}
	return check(filepath.Join(dir, "test.ihx"), box, w)
}

func sdccMailbox(src string, data []byte) (sim.Mailbox, error) {
	var box sim.Mailbox
	for _, field := range []struct {
		name string
		addr *uint16
	}{
		{"_command", &box.Command}, {"_sample", &box.Sample}, {"_response", &box.Response},
		{"request = command;", &box.Ready}, {"while (1) {}", &box.Done},
	} {
		prefix, symbol := "", field.name+`\s`
		if !strings.HasPrefix(field.name, "_") {
			before, _, ok := strings.Cut(src, field.name)
			if !ok {
				return box, fmt.Errorf("missing marker %s", field.name)
			}
			prefix = "C:"
			symbol = regexp.QuoteMeta(fmt.Sprintf("C$test.c$%d$", strings.Count(before, "\n")+1))
		}
		re := regexp.MustCompile("(?m)^" + prefix + `[ \t]+([[:xdigit:]]+)[ \t]+` + symbol)
		match := re.FindSubmatch(data)
		if match == nil {
			return box, fmt.Errorf("missing SDCC symbol for %s", field.name)
		}
		n, err := strconv.ParseUint(string(match[1]), 16, 16)
		if err != nil {
			return box, err
		}
		*field.addr = uint16(n)
	}
	return box, nil
}
