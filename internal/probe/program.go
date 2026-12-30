package probe

import (
	"context"
	"fmt"
	"io"
	"sort"
	"time"

	"github.com/addrummond/djnz51/internal/c2wire"
	"github.com/addrummond/djnz51/internal/ihex"
	"github.com/addrummond/djnz51/internal/target"
)

const (
	flashPage   = 512
	blockWrite  = 0x07
	pageErase   = 0x08
	directRead  = c2wire.DirectRead
	directWrite = 0x0a
)

func (p c2Port) writeSFR(ctx context.Context, addr, value byte) error {
	if err := p.Direct(ctx, directWrite, addr, 1); err != nil {
		return err
	}
	return p.Send(ctx, value)
}

func (p c2Port) derivative(ctx context.Context) (byte, error) {
	// DERIVID is on SFR page 15. Restore page 0 before flash setup.
	if err := p.writeSFR(ctx, 0xa7, 15); err != nil {
		return 0, err
	}
	if err := p.Direct(ctx, directRead, 0xe3, 1); err != nil {
		return 0, err
	}
	v, err := p.Receive(ctx)
	if err != nil {
		return 0, err
	}
	return v, p.writeSFR(ctx, 0xa7, 0)
}

func capacity(id byte) int {
	// EFM8SB1 reference manual, table 5.3.1.
	switch id {
	case 1, 2, 3:
		return 8192
	case 6:
		return 4096
	case 9:
		return 2048
	}
	return 0
}

func (p c2Port) prepare(ctx context.Context) error {
	// AN127, device-specific flash timing, supply monitor, reset sources and oscillator.
	for _, reg := range [][2]byte{{0xb6, 0x40}, {0xff, 0x80}, {0xef, 0x02}, {0xa9, 0x04}} {
		if err := p.writeSFR(ctx, reg[0], reg[1]); err != nil {
			return fmt.Errorf("configure SFR %#x: %w", reg[0], err)
		}
	}
	return nil
}

// AN127 table 3.6 specifies C2 SFR writes and a supply monitor delay for BB3.
func (p c2Port) prepareBB3(ctx context.Context) error {
	for _, reg := range [][2]byte{{0xff, 0x80}, {0xef, 0x02}, {0xa9, 0}} {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := p.Address(reg[0]); err != nil {
			return err
		}
		if err := p.WriteData(reg[1]); err != nil {
			return err
		}
		if reg[0] == 0xff {
			time.Sleep(5 * time.Microsecond)
		}
	}
	return nil
}

func (p c2Port) erasePage(ctx context.Context, page byte) error {
	if err := p.Command(ctx, pageErase); err != nil {
		return err
	}
	if err := p.Send(ctx, page); err != nil {
		return err
	}
	if err := p.Ack(ctx, "page number"); err != nil {
		return err
	}
	if err := p.Send(ctx, 0); err != nil {
		return err
	}
	return p.Ack(ctx, "page erase")
}

func (p c2Port) writeBlock(ctx context.Context, addr uint32, data []byte) error {
	if err := p.block(ctx, blockWrite, addr, len(data)); err != nil {
		return err
	}
	if link, ok := p.Registers.(*picoLink); ok {
		if err := link.transfer(ctx, data, true); err != nil {
			return err
		}
	} else {
		for _, v := range data {
			if err := p.Send(ctx, v); err != nil {
				return err
			}
		}
	}
	return p.Ack(ctx, "block write")
}

type pageImage struct {
	base uint32
	data [flashPage]byte
}

// Read every affected page before the first erase. Sparse images replace
// only their specified bytes. Keep the reset vector page until last.
func planPages(image ihex.Image, usable int, rewrite bool, read func(uint32, []byte) error) ([]pageImage, error) {
	// SB1 reserves the last byte. BB3 excludes the entire security page.
	lock := usable%flashPage == flashPage-1
	if usable < flashPage-1 || (!lock && usable%flashPage != 0) || len(image) == 0 {
		return nil, fmt.Errorf("invalid flash size or empty image")
	}
	if err := image.Validate([]ihex.Range{{End: uint32(usable - 1)}}); err != nil {
		return nil, err
	}
	touched := map[uint32]bool{}
	for a := range image {
		touched[a/flashPage*flashPage] = true
	}
	var pages []pageImage
	for base := range touched {
		pg := pageImage{base: base}
		if err := read(base, pg.data[:]); err != nil {
			return nil, fmt.Errorf("read page at %#04x: %w", base, err)
		}
		if lock && base+flashPage == uint32(usable+1) && pg.data[flashPage-1] != 0xff {
			return nil, fmt.Errorf("refusing to erase page containing a programmed lock byte")
		}
		changed := false
		for i, v := range pg.data {
			if b, ok := image[base+uint32(i)]; ok && v != b {
				pg.data[i] = b
				changed = true
			}
		}
		if changed || rewrite {
			pages = append(pages, pg)
		}
	}
	sort.Slice(pages, func(i, j int) bool { return pages[i].base > pages[j].base })
	return pages, nil
}

func (p c2Port) readPage(ctx context.Context, base uint32, data []byte) error {
	for i := 0; i < len(data); i += 256 {
		if err := p.readBlock(ctx, base+uint32(i), data[i:i+256]); err != nil {
			return err
		}
	}
	return nil
}

func (p c2Port) programPage(ctx context.Context, pg pageImage) error {
	if err := p.erasePage(ctx, byte(pg.base/flashPage)); err != nil {
		return err
	}
	for i := 0; i < flashPage; i += 256 {
		data := pg.data[i : i+256]
		for len(data) > 0 && data[len(data)-1] == 0xff {
			data = data[:len(data)-1]
		}
		if len(data) > 0 {
			if err := p.writeBlock(ctx, pg.base+uint32(i), data); err != nil {
				return err
			}
		}
	}
	var got [flashPage]byte
	if err := p.readPage(ctx, pg.base, got[:]); err != nil {
		return err
	}
	for i, v := range got {
		if v != pg.data[i] {
			return fmt.Errorf("verify at %#04x: got %#02x, expected %#02x", pg.base+uint32(i), v, pg.data[i])
		}
	}
	return nil
}

type ProgramOptions struct {
	Rewrite bool
	DryRun  bool
}

func (d Device) Program(ctx context.Context, image *Image, options ProgramOptions, log io.Writer) error {
	if image == nil || len(image.data) == 0 {
		return fmt.Errorf("empty flash image")
	}
	return withFlash(ctx, d.connect(true), image.profile.Name, func(p c2Port) error {
		return p.program(ctx, image.profile, image.data, options, log)
	})
}

func (p c2Port) program(ctx context.Context, profile target.Profile, image ihex.Image, options ProgramOptions, log io.Writer) error {
	prepare := p.prepareBB3
	if profile.EFM8SB1() {
		prepare = p.prepare
		id, err := p.derivative(ctx)
		if err != nil {
			return fmt.Errorf("read derivative: %w", err)
		}
		size := capacity(id)
		if size != profile.FlashBytes+1 {
			return fmt.Errorf("SB1 derivative %#02x does not confirm %s flash size", id, profile.Name)
		}
		fmt.Fprintf(log, "SB1 derivative %#02x, ", id)
	} else if profile.Name != "efm8bb31f64g" {
		return fmt.Errorf("unsupported flash target %s", profile.Name)
	}
	pages, err := planPages(image, profile.FlashBytes, options.Rewrite, func(base uint32, data []byte) error { return p.readPage(ctx, base, data) })
	if err != nil {
		return err
	}
	fmt.Fprintf(log, "%d pages to program\n", len(pages))
	if options.DryRun {
		for _, pg := range pages {
			fmt.Fprintf(log, "Would rewrite page at %#04x\n", pg.base)
		}
		return nil
	}
	if len(pages) > 0 {
		if err = prepare(ctx); err != nil {
			return err
		}
	}
	for _, pg := range pages {
		if err = ctx.Err(); err != nil {
			return err
		}
		// Finish an erase/write/verify cycle even if interrupted mid-page.
		if err = p.programPage(context.WithoutCancel(ctx), pg); err != nil {
			return fmt.Errorf("page at %#04x: %w", pg.base, err)
		}
		fmt.Fprintf(log, "Programmed and verified page at %#04x\n", pg.base)
	}
	fmt.Fprintf(log, "Verified %d image bytes\n", len(image))
	return nil
}
