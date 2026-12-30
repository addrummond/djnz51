package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
)

func runVerify(args []string, out, log io.Writer) error {
	fs := flag.NewFlagSet("verify", flag.ContinueOnError)
	fs.SetOutput(log)
	var opts c2Options
	opts.flags(fs)
	part := fs.String("target", "", "exact EFM8SB1 or EFM8BB31F64G part name")
	sn := fs.String("sn", "", "USB serial number")
	save := fs.String("o", "", "create a new HEX file with the bytes read from the device")
	fs.Usage = func() {
		fmt.Fprintln(log, "Usage: djnz51 c2 verify -target part [options] firmware.hex\nResets and halts the target for C2 reads, then restarts it.")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 || *part == "" {
		return fmt.Errorf("expected -target part and one firmware.hex")
	}
	if *save != "" {
		if _, err := os.Lstat(*save); err == nil {
			return fmt.Errorf("readback path already exists: %s", *save)
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	d, err := opts.device(*sn)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	fmt.Fprintf(log, "C2 verification on %s resets and temporarily halts the target\n", d.Serial)
	image, err := d.Verify(ctx, *part, fs.Arg(0))
	if image != nil && *save != "" {
		data, e := image.Encode()
		if e != nil {
			return errors.Join(err, e)
		}
		f, e := os.OpenFile(*save, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			return errors.Join(err, e)
		}
		_, e = f.Write(data)
		err = errors.Join(err, e, f.Close())
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Verified %d bytes against %s\n", len(image), fs.Arg(0))
	return nil
}
