package probe

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"

	"github.com/ebitengine/purego"
)

// Select only the vendor-specific bulk interface. Opening the parent
// device exclusively would interfere with macOS's CDC serial driver.
func interfaceID(data string, serial string) (uint64, error) {
	for _, section := range strings.Split("\n"+data, "\n+-o ")[1:] {
		header, body, _ := strings.Cut(section, "\n")
		properties := map[string]string{}
		for _, line := range strings.Split(body, "\n") {
			line = strings.TrimLeft(line, " |")
			if strings.HasPrefix(line, "+-o ") {
				break
			}
			if k, v, ok := strings.Cut(line, " = "); ok {
				properties[strings.Trim(k, "\"")] = strings.Trim(v, "\"")
			}
		}
		if !probeUSBID(properties["idVendor"], properties["idProduct"], 10) || properties["bInterfaceClass"] != "255" || properties["USB Serial Number"] != serial {
			continue
		}
		_, tail, _ := strings.Cut(header, ", id ")
		id, _, _ := strings.Cut(tail, ",")
		return strconv.ParseUint(id, 0, 64)
	}
	return 0, fmt.Errorf("no J-Link bulk interface for %s", serial)
}

// CFUUIDBytes is a 16-byte value passed by value to QueryInterface.
type uuidBytes struct{ Lo, Hi uint64 }

func uuid(b [16]byte) uuidBytes {
	return uuidBytes{binary.NativeEndian.Uint64(b[:8]), binary.NativeEndian.Uint64(b[8:])}
}

// COM method positions in IOUSBInterfaceInterface190 (IOKit/usb/IOUSBLib.h).
type usbTable struct {
	reserved, query, addRef, release uintptr
	async                            [4]uintptr
	open, close                      uintptr
	descriptors                      [9]uintptr
	endpointCount                    uintptr
	controls                         [6]uintptr
	pipeProperties                   uintptr
	pipeOps                          [12]uintptr
	readTO, writeTO                  uintptr
}

type usbHandle **usbTable
type macBulk struct {
	sigmask        func(int32, *uint32, *uint32) int32
	kit            uintptr
	handle         usbHandle
	in, out        uint8
	read           func(usbHandle, uint8, *byte, *uint32, uint32, uint32) uint32
	write          func(usbHandle, uint8, *byte, uint32, uint32, uint32) uint32
	close, release func(usbHandle) uint32
}

func openBulk(d Device) (result bulk, err error) {
	data, err := exec.Command("/usr/sbin/ioreg", "-r", "-c", "IOUSBHostInterface", "-l", "-w0").Output()
	if err != nil {
		return nil, err
	}
	id, err := interfaceID(string(data), d.Serial)
	if err != nil {
		return nil, err
	}
	kit, err := purego.Dlopen("/System/Library/Frameworks/IOKit.framework/IOKit", purego.RTLD_NOW)
	if err != nil {
		return nil, err
	}
	defer func() {
		if result == nil {
			purego.Dlclose(kit)
		}
	}()
	var match func(uint64) uintptr
	var service func(uint32, uintptr) uint32
	var drop func(uint32) uint32
	var createUUID func(uintptr, uuidBytes) uintptr
	var releaseCF func(uintptr)
	var plugin func(uint32, uintptr, uintptr, *usbHandle, *int32) uint32
	purego.RegisterLibFunc(&match, kit, "IORegistryEntryIDMatching")
	purego.RegisterLibFunc(&service, kit, "IOServiceGetMatchingService")
	purego.RegisterLibFunc(&drop, kit, "IOObjectRelease")
	purego.RegisterLibFunc(&createUUID, kit, "CFUUIDCreateFromUUIDBytes")
	purego.RegisterLibFunc(&releaseCF, kit, "CFRelease")
	purego.RegisterLibFunc(&plugin, kit, "IOCreatePlugInInterfaceForService")
	entry := service(0, match(id))
	if entry == 0 {
		return nil, fmt.Errorf("USB interface disappeared")
	}
	defer drop(entry)
	// kIOUSBInterfaceUserClientTypeID, kIOCFPlugInInterfaceID and
	// kIOUSBInterfaceInterfaceID190 from the SDK.
	client := createUUID(0, uuid([16]byte{0x2d, 0x97, 0x86, 0xc6, 0x9e, 0xf3, 0x11, 0xd4, 0xad, 0x51, 0, 0x0a, 0x27, 5, 0x28, 0x61}))
	defer releaseCF(client)
	factory := createUUID(0, uuid([16]byte{0xc2, 0x44, 0xe8, 0x58, 0x10, 0x9c, 0x11, 0xd4, 0x91, 0xd4, 0, 0x50, 0xe4, 0xc6, 0x42, 0x6f}))
	defer releaseCF(factory)
	var p usbHandle
	var score int32
	if code := plugin(entry, client, factory, &p, &score); code != 0 {
		return nil, fmt.Errorf("create USB plugin: %#x", code)
	}
	var query func(usbHandle, uuidBytes, *usbHandle) uint32
	var release func(usbHandle) uint32
	purego.RegisterFunc(&query, (*p).query)
	purego.RegisterFunc(&release, (*p).release)
	defer release(p)
	b := &macBulk{}
	purego.RegisterLibFunc(&b.sigmask, purego.RTLD_DEFAULT, "pthread_sigmask")
	iid := uuid([16]byte{0x8f, 0xdb, 0x84, 0x55, 0x74, 0xa6, 0x11, 0xd6, 0x97, 0xb1, 0, 0x30, 0x65, 0xd3, 0x60, 0x8e})
	if code := query(p, iid, &b.handle); code != 0 {
		return nil, fmt.Errorf("query USB interface: %#x", code)
	}
	h := b.handle
	var open func(usbHandle) uint32
	var count func(usbHandle, *uint8) uint32
	var props func(usbHandle, uint8, *uint8, *uint8, *uint8, *uint16, *uint8) uint32
	purego.RegisterFunc(&open, (*h).open)
	purego.RegisterFunc(&b.close, (*h).close)
	purego.RegisterFunc(&b.release, (*h).release)
	purego.RegisterFunc(&count, (*h).endpointCount)
	purego.RegisterFunc(&props, (*h).pipeProperties)
	purego.RegisterFunc(&b.read, (*h).readTO)
	purego.RegisterFunc(&b.write, (*h).writeTO)
	if code := open(h); code != 0 {
		b.release(h)
		return nil, fmt.Errorf("open J-Link interface: %#x", code)
	}
	var n uint8
	if code := count(h, &n); code != 0 {
		b.Close()
		return nil, fmt.Errorf("get endpoint count: %#x", code)
	}
	for i := 1; i <= int(n); i++ {
		var dir, num, kind, interval uint8
		var maxPacket uint16
		if code := props(h, uint8(i), &dir, &num, &kind, &maxPacket, &interval); code != 0 {
			b.Close()
			return nil, fmt.Errorf("get pipe properties: %#x", code)
		}
		if kind == 2 {
			if dir == 1 {
				b.in = uint8(i)
			} else if dir == 0 {
				b.out = uint8(i)
			}
		}
	}
	if b.in == 0 || b.out == 0 {
		b.Close()
		return nil, fmt.Errorf("missing USB bulk endpoint")
	}
	b.kit = kit
	return b, nil
}

func (b *macBulk) Close() {
	b.close(b.handle)
	b.release(b.handle)
	if b.kit != 0 {
		purego.Dlclose(b.kit)
	}
}

// A Go asynchronous preemption signal can interrupt a synchronous IOKit
// transfer with kIOReturnAborted. A flash command may have taken effect
// already. Defer SIGURG on the calling thread for this one bounded call
// instead of replaying a transfer with an ambiguous outcome.
func (b *macBulk) transfer(op string, call func() uint32) (err error) {
	const (
		sigBlock   = 1
		sigSetMask = 3
	)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	mask := uint32(1) << (syscall.SIGURG - 1)
	var old uint32
	if rc := b.sigmask(sigBlock, &mask, &old); rc != 0 {
		return fmt.Errorf("block USB preemption: %w", syscall.Errno(rc))
	}
	defer func() {
		if rc := b.sigmask(sigSetMask, &old, nil); rc != 0 {
			err = errors.Join(err, fmt.Errorf("restore USB signal mask: %w", syscall.Errno(rc)))
		}
	}()
	if code := call(); code != 0 {
		return fmt.Errorf("USB %s: %#x", op, code)
	}
	return nil
}

func (b *macBulk) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	n := uint32(len(p))
	if err := b.transfer("read", func() uint32 { return b.read(b.handle, b.in, &p[0], &n, 1000, 2000) }); err != nil {
		return 0, err
	}
	return int(n), nil
}

func (b *macBulk) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if err := b.transfer("write", func() uint32 { return b.write(b.handle, b.out, &p[0], uint32(len(p)), 1000, 2000) }); err != nil {
		return 0, err
	}
	return len(p), nil
}
