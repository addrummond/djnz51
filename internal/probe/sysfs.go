package probe

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type endpoints struct {
	path            string
	number, in, out uint32
}

func attr(dir, name string) string {
	b, _ := os.ReadFile(filepath.Join(dir, name))
	return strings.TrimSpace(string(b))
}

func isProbe(dir string) bool {
	return probeUSBID(attr(dir, "idVendor"), attr(dir, "idProduct"), 16) && attr(dir, "manufacturer") == "Silicon Labs"
}

func findEndpoints(root, serial string) (endpoints, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return endpoints{}, err
	}
	for _, entry := range entries {
		dir := filepath.Join(root, entry.Name())
		if !isProbe(dir) || attr(dir, "serial") != serial {
			continue
		}
		bus, err := strconv.ParseUint(attr(dir, "busnum"), 10, 16)
		if err != nil {
			return endpoints{}, err
		}
		dev, err := strconv.ParseUint(attr(dir, "devnum"), 10, 16)
		if err != nil {
			return endpoints{}, err
		}
		interfaces, _ := filepath.Glob(filepath.Join(dir, "*:*"))
		for _, iface := range interfaces {
			if attr(iface, "bInterfaceClass") != "ff" {
				continue
			}
			number, err := strconv.ParseUint(attr(iface, "bInterfaceNumber"), 16, 8)
			if err != nil {
				return endpoints{}, err
			}
			ep := endpoints{path: fmt.Sprintf("/dev/bus/usb/%03d/%03d", bus, dev), number: uint32(number)}
			pipes, _ := filepath.Glob(filepath.Join(iface, "ep_*"))
			for _, pipe := range pipes {
				if attr(pipe, "type") != "Bulk" {
					continue
				}
				addr, err := strconv.ParseUint(attr(pipe, "bEndpointAddress"), 16, 8)
				if err != nil {
					return endpoints{}, err
				}
				if addr&128 != 0 {
					ep.in = uint32(addr)
				} else {
					ep.out = uint32(addr)
				}
			}
			if ep.in != 0 && ep.out != 0 {
				return ep, nil
			}
		}
	}
	return endpoints{}, fmt.Errorf("no J-Link bulk endpoints for %s", serial)
}

func linuxDevices(root string) ([]Device, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	var out []Device
	for _, entry := range entries {
		dir := filepath.Join(root, entry.Name())
		if !isProbe(dir) {
			continue
		}
		d := Device{Serial: attr(dir, "serial")}
		ports, _ := filepath.Glob(filepath.Join(dir, "*:*", "tty", "ttyACM*"))
		if len(ports) == 1 {
			d.Port = filepath.Join("/dev", filepath.Base(ports[0]))
		}
		out = append(out, d)
	}
	return out, nil
}
