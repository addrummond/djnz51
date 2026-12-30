package probe

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

type admin struct {
	r *bufio.Reader
	w io.Writer
}

func startAdmin(conn io.ReadWriter) (*admin, error) {
	a := &admin{bufio.NewReader(conn), conn}
	_, err := a.reply()
	return a, err
}

func (a *admin) reply() (string, error) {
	var b []byte
	for len(b) < 16384 {
		c, err := a.r.ReadByte()
		if err != nil {
			return "", fmt.Errorf("waiting for TB> prompt: %w", err)
		}
		b = append(b, c)
		if len(b) >= 4 && string(b[len(b)-4:]) == "TB> " {
			s := strings.TrimSpace(string(b[:len(b)-4]))
			if strings.Contains(s, "[ERROR") {
				return "", fmt.Errorf("adapter: %s", s)
			}
			return s, nil
		}
	}
	return "", fmt.Errorf("adapter response exceeds 16 KiB")
}

func (a *admin) command(cmd string) (string, error) {
	if _, err := io.WriteString(a.w, cmd+"\r\n"); err != nil {
		return "", err
	}
	return a.reply()
}

func (d Device) withAdmin(run func(*admin) (string, error)) (status string, err error) {
	b, err := openBulk(d)
	if err != nil {
		return "", err
	}
	defer b.Close()
	t := &tunnel{usb: b}
	if err = t.channel(true); err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, t.channel(false)) }()
	a, err := startAdmin(t)
	if err != nil {
		return "", err
	}
	return run(a)
}

func (d Device) VCOM(baud int) (string, error) {
	if baud != 0 && (baud < 9600 || baud > 3686400) {
		return "", fmt.Errorf("adapter baud rate must be 9600..3686400")
	}
	return d.withAdmin(func(a *admin) (string, error) { return a.vcom(baud) })
}

func (a *admin) vcom(baud int) (string, error) {
	status, err := a.command("serial vcom")
	if err != nil {
		return "", err
	}
	current := activeBaud(status)
	if current <= 0 {
		return "", fmt.Errorf("unexpected VCOM response: %s", status)
	}
	if baud == 0 || current == baud {
		return status, nil
	}
	result, err := a.command(fmt.Sprintf("serial vcom config --nostore speed %d", baud))
	if err != nil {
		return "", err
	}
	status, err = a.command("serial vcom")
	if err != nil {
		return "", err
	}
	if activeBaud(status) != baud {
		return "", fmt.Errorf("could not confirm %d baud: %s\n%s", baud, result, status)
	}
	return status, nil
}

func activeBaud(status string) int {
	for _, line := range strings.Split(status, "\n") {
		k, v, _ := strings.Cut(line, ":")
		if strings.TrimSpace(k) == "Active port speed" {
			n, _ := strconv.Atoi(strings.TrimSpace(v))
			return n
		}
	}
	return 0
}

func (d Device) Power(action string) (string, error) {
	return d.withAdmin(func(a *admin) (string, error) { return a.power(action, time.Sleep) })
}

func (a *admin) power(action string, sleep func(time.Duration)) (string, error) {
	state, err := a.command("target power")
	if err != nil {
		return "", err
	}
	if state != "Target power is on" && state != "Target power is off" {
		return "", fmt.Errorf("unexpected power status: %s", state)
	}
	set := func(want string) error {
		ack, err := a.command("target power " + want)
		if err != nil {
			return err
		}
		if ack != "Target power "+want {
			return fmt.Errorf("power %s: %s", want, ack)
		}
		state, err = a.command("target power")
		if err == nil && state != "Target power is "+want {
			return fmt.Errorf("could not confirm power %s: %s", want, state)
		}
		return err
	}
	switch action {
	case "":
	case "on", "off":
		if state != "Target power is "+action {
			err = set(action)
		}
	case "cycle":
		if state != "Target power is on" {
			return "", fmt.Errorf("target supply is off, use power on to enable it explicitly")
		}
		if err = set("off"); err == nil {
			sleep(time.Second)
			err = set("on")
		}
	default:
		return "", fmt.Errorf("unknown power action %q", action)
	}
	return state, err
}

// Reset reboots the adapter. It drops the USB connection before another
// prompt can be read, so confirm the same serial disappears and returns.
func (d Device) Reset() error {
	b, err := openBulk(d)
	if err != nil {
		return err
	}
	t := &tunnel{usb: b}
	if err = t.channel(true); err == nil {
		if _, err = startAdmin(t); err == nil {
			_, err = io.WriteString(t, "sys reset sys\r\n")
		} else {
			_ = t.channel(false)
		}
	}
	b.Close()
	if err != nil {
		return err
	}
	deadline := time.Now().Add(12 * time.Second)
	gone := false
	for time.Now().Before(deadline) {
		devices, err := List()
		if err != nil {
			return err
		}
		found := false
		for _, dev := range devices {
			if dev.Serial == d.Serial {
				found = true
				break
			}
		}
		if !found {
			gone = true
		} else if gone {
			if _, err := d.Info(); err == nil {
				return nil
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("could not confirm USB restart of %s", d.Serial)
}
