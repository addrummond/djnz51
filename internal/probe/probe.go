// Package probe discovers Simplicity Link adapters and pairs each with its VCOM.
package probe

import (
	"bytes"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

type Device struct {
	Serial   string
	Port     string
	Direct   *Direct
	Pico     bool
	bulkPath string
}

func List() ([]Device, error) {
	devices, err := listDevices()
	if err != nil {
		return nil, err
	}
	sort.Slice(devices, func(i, j int) bool { return devices[i].Serial < devices[j].Serial })
	return devices, nil
}

// macOS reports decimal IDs and Linux sysfs uses hexadecimal.
func probeUSBID(vendor, product string, base int) bool {
	vid, err := strconv.ParseUint(vendor, base, 16)
	if err != nil || vid != 0x1366 {
		return false
	}
	pid, err := strconv.ParseUint(product, base, 16)
	return err == nil && (pid == 0x0105 || pid == 0x1024)
}

// Only use device-level USB properties. A hub can contain other USB devices,
// and the callout path is published by a descendant of the CDC interface.
func parseRegistry(data []byte) []Device {
	var out []Device
	var props map[string]string
	var port string
	var root bool
	var deviceDepth int
	finish := func() {
		if probeUSBID(props["idVendor"], props["idProduct"], 10) && props["USB Vendor Name"] == "Silicon Labs" {
			out = append(out, Device{Serial: props["USB Serial Number"], Port: port})
		}
	}
	for _, raw := range bytes.Split(data, []byte("\n")) {
		line := strings.TrimLeft(string(raw), " |")
		if strings.HasPrefix(line, "+-o ") {
			depth := len(raw) - len(line)
			// ioreg nests downstream USB devices under their hub.
			if depth == 0 || strings.Contains(line, "<class IOUSBHostDevice,") {
				finish()
				props = make(map[string]string)
				port = ""
				deviceDepth = depth
				root = true
				continue
			}
			if depth <= deviceDepth {
				finish()
				props = nil
			}
			root = false
			continue
		}
		key, v, ok := strings.Cut(line, " = ")
		if !ok || props == nil {
			continue
		}
		key = strings.Trim(key, "\"")
		v = strings.Trim(v, "\"")
		if root {
			props[key] = v
		} else if key == "IOCalloutDevice" && strings.HasPrefix(v, "/dev/cu.") {
			port = v
		}
	}
	finish()
	return out
}

func Select(devices []Device, serial string) (Device, error) {
	var matches []Device
	for _, d := range devices {
		if serial == "" || d.Serial == serial {
			matches = append(matches, d)
		}
	}
	if len(matches) == 0 {
		return Device{}, fmt.Errorf("no matching Simplicity Link found (try djnz51 c2 probe list)")
	}
	if len(matches) != 1 {
		return Device{}, fmt.Errorf("multiple probes match, select one with -sn")
	}
	d := matches[0]
	if strings.Trim(d.Serial, "0") == "" || strings.Trim(d.Serial, "0123456789") != "" {
		return Device{}, fmt.Errorf("invalid USB serial number %q", d.Serial)
	}
	return d, nil
}
