package probe

import (
	"fmt"
	"io"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// DEVPKEY_Device_Parent identifies the composite device even when Windows
// gives its serial and bulk interfaces unrelated instance IDs.
var deviceParent = windows.DEVPROPKEY{
	FmtID: windows.DEVPROPGUID{Data1: 0x4340a6c5, Data2: 0x93fa, Data3: 0x4706, Data4: [8]byte{0x97, 0x2c, 0x7b, 0x64, 0x80, 8, 0xa5, 0xa7}},
	PID:   8,
}

func probeSerial(parent string) (string, bool) {
	device, usb := strings.CutPrefix(parent, `USB\VID_`)
	id, serial, ok := strings.Cut(device, `\`)
	vid, pid, found := strings.Cut(id, "&PID_")
	if !usb || !ok || !found || !probeUSBID(vid, pid, 16) {
		return "", false
	}
	return serial, serial != "" && strings.Trim(serial, "0123456789") == ""
}

func listDevices() ([]Device, error) {
	set, err := windows.SetupDiGetClassDevsEx(nil, "USB", 0, windows.DIGCF_PRESENT|windows.DIGCF_ALLCLASSES, 0, "")
	if err != nil {
		return nil, err
	}
	defer set.Close()
	winUSBClass, err := windows.GUIDFromString("{dee824ef-729b-4a0e-9c14-b7117d33a817}")
	if err != nil {
		return nil, err
	}
	byParent := make(map[string]Device)
	for i := 0; ; i++ {
		node, err := set.EnumDeviceInfo(i)
		if err == windows.ERROR_NO_MORE_ITEMS {
			break
		}
		if err != nil {
			return nil, err
		}
		id, err := set.DeviceInstanceID(node)
		if err != nil || !strings.HasPrefix(strings.ToUpper(id), `USB\VID_1366&PID_`) {
			continue
		}
		value, err := windows.SetupDiGetDeviceProperty(set, node, &deviceParent)
		parent, ok := value.(string)
		if err != nil || !ok {
			continue
		}
		parent = strings.ToUpper(parent)
		serial, ok := probeSerial(parent)
		if !ok {
			continue
		}
		d := byParent[parent]
		d.Serial = serial
		service, _ := set.DeviceRegistryProperty(node, windows.SPDRP_SERVICE)
		driver, _ := service.(string)
		switch strings.ToLower(driver) {
		case "usbser":
			if key, err := set.OpenDevRegKey(node, windows.DICS_FLAG_GLOBAL, 0, windows.DIREG_DEV, windows.KEY_READ); err == nil {
				d.Port, _, _ = registry.Key(key).GetStringValue("PortName")
				registry.Key(key).Close()
			}
		case "winusb":
			paths, err := windows.CM_Get_Device_Interface_List(id, &winUSBClass, windows.CM_GET_DEVICE_INTERFACE_LIST_PRESENT)
			if err != nil {
				return nil, fmt.Errorf("find WinUSB interface for %s: %w", id, err)
			}
			if len(paths) != 1 || d.bulkPath != "" {
				return nil, fmt.Errorf("expected one WinUSB interface for %s", parent)
			}
			d.bulkPath = paths[0]
		}
		byParent[parent] = d
	}
	var devices []Device
	for _, d := range byParent {
		if d.bulkPath != "" {
			devices = append(devices, d)
		}
	}
	return devices, nil
}

var (
	winUSB        = windows.NewLazySystemDLL("winusb.dll")
	initializeUSB = winUSB.NewProc("WinUsb_Initialize")
	freeUSB       = winUSB.NewProc("WinUsb_Free")
	queryPipe     = winUSB.NewProc("WinUsb_QueryPipe")
	setPipePolicy = winUSB.NewProc("WinUsb_SetPipePolicy")
	readPipe      = winUSB.NewProc("WinUsb_ReadPipe")
	writePipe     = winUSB.NewProc("WinUsb_WritePipe")
	getDescriptor = winUSB.NewProc("WinUsb_GetDescriptor")
)

type windowsBulk struct {
	file    windows.Handle
	handle  uintptr
	in, out byte
}

func (b *windowsBulk) Close() {
	freeUSB.Call(b.handle)
	windows.CloseHandle(b.file)
}

func openBulk(d Device) (bulk, error) {
	path, err := windows.UTF16PtrFromString(d.bulkPath)
	if err != nil {
		return nil, err
	}
	file, err := windows.CreateFile(path, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OVERLAPPED, 0)
	if err != nil {
		return nil, fmt.Errorf("open WinUSB: %w", err)
	}
	b := &windowsBulk{file: file}
	if ok, _, err := initializeUSB.Call(uintptr(file), uintptr(unsafe.Pointer(&b.handle))); ok == 0 {
		windows.CloseHandle(file)
		return nil, fmt.Errorf("initialize WinUSB: %w", err)
	}
	if err := b.configure(); err != nil {
		b.Close()
		return nil, err
	}
	return b, nil
}

func (b *windowsBulk) configure() error {
	// Check the device's USB manufacturer, since other J-Link products
	// can share the VID and PID.
	var desc [18]byte
	var n uint32
	if ok, _, err := getDescriptor.Call(b.handle, 1, 0, 0, uintptr(unsafe.Pointer(&desc[0])), uintptr(len(desc)), uintptr(unsafe.Pointer(&n))); ok == 0 {
		return fmt.Errorf("read USB device descriptor: %w", err)
	}
	if n != 18 || desc[14] == 0 {
		return fmt.Errorf("missing USB manufacturer")
	}
	var name [128]uint16
	if ok, _, err := getDescriptor.Call(b.handle, 3, uintptr(desc[14]), 0x409, uintptr(unsafe.Pointer(&name[0])), unsafe.Sizeof(name), uintptr(unsafe.Pointer(&n))); ok == 0 {
		return fmt.Errorf("read USB manufacturer: %w", err)
	}
	if n < 4 || windows.UTF16ToString(name[1:]) != "Silicon Labs" {
		return fmt.Errorf("expected Silicon Labs, found %q", windows.UTF16ToString(name[1:]))
	}
	// WINUSB_PIPE_INFORMATION, default alternate setting.
	for i := uintptr(0); i < 2; i++ {
		var pipe struct {
			Type       uint32
			ID         byte
			PacketSize uint16
			Interval   byte
		}
		if ok, _, err := queryPipe.Call(b.handle, 0, i, uintptr(unsafe.Pointer(&pipe))); ok == 0 {
			return fmt.Errorf("query WinUSB pipe: %w", err)
		}
		if pipe.Type != 2 {
			return fmt.Errorf("expected bulk endpoint, got type %d", pipe.Type)
		}
		const transferTimeout = 3
		ms := uint32(2000)
		if ok, _, err := setPipePolicy.Call(b.handle, uintptr(pipe.ID), transferTimeout, 4, uintptr(unsafe.Pointer(&ms))); ok == 0 {
			return fmt.Errorf("set WinUSB timeout: %w", err)
		}
		if pipe.ID&0x80 != 0 {
			b.in = pipe.ID
		} else {
			b.out = pipe.ID
		}
	}
	if b.in == 0 || b.out == 0 {
		return fmt.Errorf("missing WinUSB bulk endpoints")
	}
	return nil
}

func (b *windowsBulk) transfer(proc *windows.LazyProc, pipe byte, data []byte) (int, error) {
	if len(data) == 0 {
		return 0, nil
	}
	var n uint32
	if ok, _, err := proc.Call(b.handle, uintptr(pipe), uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)), uintptr(unsafe.Pointer(&n)), 0); ok == 0 {
		return 0, fmt.Errorf("WinUSB endpoint %#x: %w", pipe, err)
	}
	if n == 0 {
		return 0, io.ErrNoProgress
	}
	return int(n), nil
}

func (b *windowsBulk) Read(p []byte) (int, error)  { return b.transfer(readPipe, b.in, p) }
func (b *windowsBulk) Write(p []byte) (int, error) { return b.transfer(writePipe, b.out, p) }
