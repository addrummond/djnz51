package main

import (
	"flag"
	"fmt"

	"github.com/addrummond/djnz51/internal/probe"
)

type c2Options struct {
	transport string
	pico      string
	direct    probe.Direct
}

func (o *c2Options) flags(fs *flag.FlagSet) {
	fs.StringVar(&o.pico, "pico", "", "Pico USB CDC device path (requires -transport pico)")
	fs.StringVar(&o.transport, "transport", "usb", "usb (Simplicity Link), pico, uart-gpio or spi-gpio (experimental Linux)")
	fs.StringVar(&o.direct.UART, "uart", "/dev/serial0", "console UART (TX clocks C2CK on uart-gpio)")
	fs.StringVar(&o.direct.Chip, "gpiochip", "/dev/gpiochip0", "direct GPIO character device")
	fs.IntVar(&o.direct.Line, "c2d", 27, "direct C2D line offset, not physical pin number")
}

func (o c2Options) device(sn string) (probe.Device, error) {
	if o.transport != "pico" && o.pico != "" {
		return probe.Device{}, fmt.Errorf("-pico requires -transport pico")
	}
	switch o.transport {
	case "pico":
		if o.pico == "" || sn != "" || o.direct.UART != "/dev/serial0" || o.direct.Chip != "/dev/gpiochip0" || o.direct.Line != 27 {
			return probe.Device{}, fmt.Errorf("use -transport pico -pico DEVICE without -sn, -uart, -gpiochip or -c2d")
		}
		return probe.Device{Pico: true, Port: o.pico, Serial: "Pico " + o.pico}, nil
	case "usb":
		if o.direct.UART != "/dev/serial0" || o.direct.Chip != "/dev/gpiochip0" || o.direct.Line != 27 {
			return probe.Device{}, fmt.Errorf("-uart, -gpiochip and -c2d require -transport uart-gpio or spi-gpio")
		}
		return selectProbe(sn)
	case "uart-gpio", "spi-gpio":
		if sn != "" {
			return probe.Device{}, fmt.Errorf("-sn applies only to USB adapters")
		}
		if o.direct.UART == "" || o.direct.Chip == "" || o.direct.Line < 0 {
			return probe.Device{}, fmt.Errorf("specify -uart, -gpiochip and a nonnegative -c2d offset")
		}
		label := fmt.Sprintf("%s TX / %s line %d", o.direct.UART, o.direct.Chip, o.direct.Line)
		if o.transport == "spi-gpio" {
			o.direct.SPI = true
			label = fmt.Sprintf("SPI1 CE2 / %s line %d", o.direct.Chip, o.direct.Line)
		}
		return probe.Device{Direct: &o.direct, Serial: label, Port: o.direct.UART}, nil
	default:
		return probe.Device{}, fmt.Errorf("unknown C2 transport %q (choose usb, pico, uart-gpio or spi-gpio)", o.transport)
	}
}
