package peripheral

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/addrummond/djnz51/internal/debug51"
	"github.com/addrummond/djnz51/internal/listing/assets"
	"github.com/addrummond/djnz51/internal/target"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

// Validate checks the plugin without executing code during an HTML build.
func Validate(code []byte) error {
	ctx := context.Background()
	r := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfigInterpreter().WithMemoryLimitPages(1024))
	defer r.Close(ctx)
	m, err := r.CompileModule(ctx, code)
	if err != nil {
		return fmt.Errorf("peripheral: %w", err)
	}
	return validate(m)
}

func validate(m wazero.CompiledModule) error {
	const i, j = api.ValueTypeI32, api.ValueTypeI64
	exports := m.ExportedFunctions()
	for _, sig := range []struct {
		name          string
		args, results []byte
	}{
		{"reset", nil, nil},
		{"xpage", nil, []byte{i}},
		{"owns", []byte{i}, []byte{i}},
		{"read", []byte{i}, []byte{i}},
		{"peek", []byte{i}, []byte{i}},
		{"write", []byte{i, i}, []byte{i}},
		{"poke", []byte{i, i}, nil},
		{"advance", []byte{j}, []byte{j}},
		{"pending", []byte{i, i}, []byte{i}},
		{"ack", []byte{i}, nil},
		{"reti", nil, nil},
		{"channel", []byte{i, i}, []byte{i}},
		{"input", []byte{i, i}, nil},
	} {
		f := exports[sig.name]
		if f == nil || !slices.Equal(f.ParamTypes(), sig.args) || !slices.Equal(f.ResultTypes(), sig.results) {
			return fmt.Errorf("peripheral: missing or incompatible %s export", sig.name)
		}
	}
	if len(m.ImportedMemories()) != 0 {
		return errors.New("peripheral must own its memory")
	}
	for _, f := range m.ImportedFunctions() {
		module, name, _ := f.Import()
		if module != "host" || name != "output" || !slices.Equal(f.ParamTypes(), []byte{i, i}) || len(f.ResultTypes()) != 0 {
			return fmt.Errorf("unsupported peripheral import %s.%s", module, name)
		}
	}
	return nil
}

// Console selects one output stream or all streams, and queues input in order.
type Console struct {
	Source string
	Inputs []Input
}

type Input struct{ Name, Text string }

type channel struct {
	id    uint32
	input bool
}

func channels(ctx context.Context, dev api.Module) (map[string]channel, error) {
	available := map[string]channel{}
	get := dev.ExportedFunction("channel")
	for id := uint32(0); id < 256; id++ {
		if id == uint32(debug51.Semihost) {
			continue
		}
		var name []byte
		for i := range 32 {
			r, err := get.Call(ctx, uint64(id), uint64(i))
			if err != nil {
				return nil, err
			}
			v := r[0]
			if v == 0 {
				break
			}
			if !(v >= 'a' && v <= 'z' || v >= '0' && v <= '9' || v == '_' || v == '-') {
				return nil, fmt.Errorf("invalid channel %d", id)
			}
			name = append(name, byte(v))
		}
		if len(name) == 0 {
			break
		}
		key := string(name)
		if _, dup := available[key]; dup || key == "all" || key == "semihosting" {
			return nil, fmt.Errorf("invalid channel name %q", key)
		}
		r, err := get.Call(ctx, uint64(id), 32)
		if err != nil {
			return nil, err
		}
		available[key] = channel{id, r[0] != 0}
	}
	return available, nil
}

// Run links the CPU directly to the peripheral instance. The host only
// enters WebAssembly to load the image, run the budget and collect results.
func Run(m *debug51.Machine, plugin []byte, console Console, h *target.Semihosting, budget uint64) (bool, error) {
	ctx := context.Background()
	r := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfig().WithMemoryLimitPages(1024))
	defer r.Close(ctx)
	var selected uint32
	all := console.Source == "" || console.Source == "all"
	host := r.NewHostModuleBuilder("host")
	host.NewFunctionBuilder().WithFunc(func(src, v uint32) {
		if m.Output != nil && (all || src == selected) {
			m.Output(debug51.Source(src), byte(v))
		}
	}).Export("output")
	host.NewFunctionBuilder().WithFunc(func(pc uint32, hits, cycles uint64) {
		m.Profile[uint16(pc)] = &debug51.Counter{Hits: hits, Cycles: cycles, Next: make(map[uint16]uint64)}
	}).Export("counter")
	host.NewFunctionBuilder().WithFunc(func(pc, dst uint32, n uint64) {
		m.Profile[uint16(pc)].Next[uint16(dst)] = n
	}).Export("edge")
	if _, err := host.Instantiate(ctx); err != nil {
		return false, err
	}
	guest, err := r.CompileModule(ctx, plugin)
	if err != nil {
		return false, fmt.Errorf("peripheral: %w", err)
	}
	if err = validate(guest); err != nil {
		return false, err
	}
	cfg := wazero.NewModuleConfig().WithStartFunctions("_initialize")
	dev, err := r.InstantiateModule(ctx, guest, cfg.WithName("peripheral"))
	if err != nil {
		return false, err
	}
	z, err := gzip.NewReader(bytes.NewReader(assets.CPU))
	if err != nil {
		return false, err
	}
	code, err := io.ReadAll(z)
	z.Close()
	if err != nil {
		return false, err
	}
	cpu, err := r.InstantiateWithConfig(ctx, code, cfg.WithName("cpu"))
	if err != nil {
		return false, err
	}
	engine := session{ctx: ctx, core: cpu}
	name := m.CPU.Target.Name
	engine.write(0, []byte(name))
	engine.write(1, m.CPU.Code[:])
	engine.write(2, flags(&m.Loaded))
	engine.write(3, flags(&m.Break))
	if h == nil {
		h = &target.Semihosting{}
	}
	engine.check(engine.call("load", uint64(len(name)), 1, uint64(h.Breakpoint), uint64(h.Length), uint64(h.Capacity)))
	if engine.err != nil {
		return false, engine.err
	}
	engine.write(7, m.PriorityCheck[:])
	ports, err := channels(ctx, dev)
	if err != nil {
		return false, err
	}
	if !all {
		if console.Source == "semihosting" {
			selected = uint32(debug51.Semihost)
		} else if port, ok := ports[console.Source]; ok {
			selected = port.id
		} else {
			return false, fmt.Errorf("unknown console source %q", console.Source)
		}
	}
	if m.Output != nil && len(ports) == 0 && h.Capacity == 0 {
		return false, errors.New("no console source")
	}
	feed := dev.ExportedFunction("input")
	for _, input := range console.Inputs {
		port, ok := ports[input.Name]
		if !ok || !port.input {
			return false, fmt.Errorf("unknown input channel %q", input.Name)
		}
		for _, v := range []byte(input.Text) {
			if _, err = feed.Call(ctx, uint64(port.id), uint64(v)); err != nil {
				return false, err
			}
		}
	}
	result := engine.call("run", budget, 0)
	m.CPU.PC = uint16(engine.call("state", 0))
	engine.check(result)
	m.Instructions = engine.call("state", 1)
	m.CPU.Cycles = engine.call("state", 2)
	m.PeakSP = byte(engine.call("state", 3))
	m.Interrupts = engine.call("state", 4)
	m.InterruptCycles = engine.call("state", 5)
	ptr := engine.call("buffer", 7)
	if engine.err == nil {
		data, ok := cpu.Memory().Read(uint32(ptr), uint32(len(m.PriorityCheck)))
		if !ok {
			return false, errors.New("invalid simulator priority buffer")
		}
		copy(m.PriorityCheck[:], data)
	}
	engine.call("profile")
	return result == 1, engine.err
}

func flags(src *[65536]bool) []byte {
	b := make([]byte, len(src))
	for i, v := range src {
		if v {
			b[i] = 1
		}
	}
	return b
}

type session struct {
	ctx  context.Context
	core api.Module
	err  error
}

func (s *session) call(name string, args ...uint64) uint64 {
	if s.err != nil {
		return 0
	}
	result, err := s.core.ExportedFunction(name).Call(s.ctx, args...)
	s.err = err
	if len(result) == 0 {
		return 0
	}
	return result[0]
}
func (s *session) write(bank uint64, data []byte) {
	ptr := s.call("buffer", bank)
	if s.err == nil && !s.core.Memory().Write(uint32(ptr), data) {
		s.err = errors.New("invalid simulator buffer")
	}
}
func (s *session) check(result uint64) {
	if s.err != nil || result <= 1 {
		return
	}
	msg, ok := s.core.Memory().Read(uint32(result), 256)
	if !ok {
		s.err = errors.New("invalid simulator error address")
		return
	}
	s.err = errors.New(string(bytes.TrimRight(msg, "\x00")))
}
