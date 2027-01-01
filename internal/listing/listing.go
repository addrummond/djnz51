// Package listing renders a standalone source browser for a linked image.
package listing

import (
	"bufio"
	"bytes"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/addrummond/djnz51/internal/device"
	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/listing/assets"
	"github.com/addrummond/djnz51/internal/mcs51"
	"github.com/addrummond/djnz51/internal/peripheral"
	"github.com/addrummond/djnz51/internal/target"
)

//go:generate go run ./websim/generate.go

//go:embed assets/wasm_exec.js
var goRuntime string

//go:embed debugger.js
var debuggerJS string

//go:embed hardware.js
var hardwareJS string

//go:embed listing.html
var page string

type function struct {
	EntryValues map[string]int `json:",omitempty"`
	Summary     []string       `json:",omitempty"`
	mcs51.Convention
	Recursion  *ir.RecursionLimit `json:",omitempty"`
	Name       string
	PC, Size   int
	File, Line int
	End        int `json:",omitempty"`
}
type location struct {
	File, Line int
	Origin     string
}
type instruction struct {
	Registers []registerUse `json:",omitempty"`
	Expansion []instruction `json:",omitempty"`
	Meaning   string        `json:",omitempty"`

	Optimization             string `json:",omitempty"`
	Substitution             string `json:",omitempty"`
	Timing                   string
	Others                   []location `json:",omitempty"`
	PC, Target, File, Line   int
	Bytes, Op, Owner, Origin string
	Handwritten              bool   `json:",omitempty"`
	Note                     string `json:",omitempty"`
	Idiom                    string `json:",omitempty"`
	SourceHint               string `json:",omitempty"`
}
type unusedFunction struct {
	File, Line, End int
	Name            string
}
type listedFact struct {
	ir.MetadataFact
	Links []location
}
type report struct {
	Plugin      []byte              `json:",omitempty"`
	Metadata    []listedFact        `json:",omitempty"`
	Halts       []uint16            `json:",omitempty"`
	Semihosting *target.Semihosting `json:",omitempty"`
	Remarks     []remark
	Counters    []counter
	Target      target.Profile
	Registers   []device.Register
	Memory      memoryMap
	Unused      []unusedFunction
	Reference   map[string]explanation
	Name        string
	Bytes       int
	Functions   []function
	Paths       []string
	Files       [][]string
	Rows        []instruction
}

// Write publishes only complete reports. Never open a source location
// from a #line marker. Source text must come from the preprocessor.
func Write(path string, out mcs51.Output, src *mcs51.SourceListing, plugin []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".listing-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	r, err := build(filepath.Base(strings.TrimSuffix(path, ".html")), out, src)
	if err == nil {
		r.Plugin = plugin
		err = renderReport(tmp, r, false)
	}
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp.Name(), path)
}

func render(w io.Writer, name string, out mcs51.Output, src *mcs51.SourceListing) error {
	r, err := build(name, out, src)
	if err != nil {
		return err
	}
	return renderReport(w, r, false)
}

// HardwarePage reads only the JSON data in a generated listing. Never serve
// scripts from the input file with access to a live probe.
func HardwarePage(w io.Writer, data []byte) error {
	_, after, ok := bytes.Cut(data, []byte("\nconst model="))
	var r report
	if !ok || json.NewDecoder(bytes.NewReader(after)).Decode(&r) != nil || len(r.Rows) == 0 {
		return fmt.Errorf("expected an HTML listing generated with djnz51 -html")
	}
	dev, err := target.Parse(r.Target.Name)
	if err != nil || !dev.SupportsC2Debug() {
		return fmt.Errorf("hardware debugging requires an EFM8SB1 or EFM8BB31F64G listing")
	}
	r.Target = dev
	r.Plugin = nil
	return renderReport(w, r, true)
}

func renderReport(w io.Writer, r report, hardware bool) error {
	scripts := debuggerJS
	// The reactor needs only the bundled license notices.
	runtime, _, _ := strings.Cut(goRuntime, "*/")
	runtime += "*/"
	var binary string
	if hardware {
		scripts += "\n" + hardwareJS
		runtime = ""
	} else {
		binary = base64.StdEncoding.EncodeToString(assets.CPU)
		if r.Plugin == nil {
			r.Plugin = peripheral.Default(r.Target)
		}
	}
	// Only embedded scripts are trusted. Write the JSON object directly
	// at the model action, in template execution order. No source text
	// or symbol name is ever converted to template.JS.
	t := template.New("listing").Funcs(template.FuncMap{
		"model":      func() (template.JS, error) { return "", writeModel(w, r) },
		"hasPlugin":  func() bool { return len(r.Plugin) != 0 },
		"hardware":   func() bool { return hardware },
		"goRuntime":  func() template.JS { return template.JS(runtime) },
		"debuggerJS": func() template.JS { return template.JS(scripts) },
		"wasm":       func() string { return binary },
	})
	return template.Must(t.Parse(page)).Execute(w, r)
}

// An outlined call can expand to many rows, each with many source
// locations. Encoding the whole model at once keeps several copies of
// that expanded JSON alive. Stream batches of rows in the same order.
// json.Marshal escapes HTML metacharacters and JS line separators in
// every string, including the contents of embedded source files.
func writeModel(w io.Writer, r report) error {
	const batch = 32
	rows := r.Rows
	if len(rows) <= batch {
		data, err := json.Marshal(r)
		if err != nil {
			return err
		}
		_, err = w.Write(data)
		return err
	}
	r.Rows = nil
	header, err := json.Marshal(r)
	if err != nil {
		return err
	}
	// Rows is the last field. Check before replacing its null value.
	if !bytes.HasSuffix(header, []byte(`"Rows":null}`)) {
		return fmt.Errorf("expected Rows at end of listing report")
	}
	if _, err = w.Write(header[:len(header)-len("null}")]); err != nil {
		return err
	}
	cache := make(locationCache)
	var buffered *bufio.Writer
	if cache.index(rows) {
		buffered = bufio.NewWriterSize(w, 64<<10)
		w = buffered
	} else {
		cache = nil
	}
	for start := 0; start < len(rows); start += batch {
		end := min(start+batch, len(rows))
		if err = cache.writeRows(w, rows[start:end], start == 0, end == len(rows)); err != nil {
			return err
		}
	}
	if _, err = io.WriteString(w, "}"); err != nil {
		return err
	}
	if buffered != nil {
		return buffered.Flush()
	}
	return nil
}

// Expansions have call-specific register annotations, but shallow copies
// of a helper instruction share its immutable list of source locations.
// Reuse the escaped JSON only for identical slices within this report.
type locationList struct {
	first *location
	count int
}

type locationCache map[locationList]*locationEncoding

type locationEncoding struct {
	remaining int
	data      []byte
}

// Skip short lists and keep the ordinary batch writer for reports without
// shared arrays. The hardware debugger decodes a separate slice per row.
func (c locationCache) index(rows []instruction) bool {
	shared := false
	for i := range rows {
		row := &rows[i]
		if len(row.Others) >= 32 {
			key := locationList{&row.Others[0], len(row.Others)}
			if e := c[key]; e != nil {
				e.remaining++
				shared = true
			} else {
				c[key] = &locationEncoding{remaining: 1}
			}
		}
		if c.index(row.Expansion) {
			shared = true
		}
	}
	return shared
}

// Collect every nonempty list in JSON field order (Expansion precedes
// Others). Substitute a single zero location in private copies of the rows.
func detachLocations(rows []instruction, lists *[][]location) []instruction {
	rows = slices.Clone(rows)
	for i := range rows {
		row := &rows[i]
		row.Expansion = detachLocations(row.Expansion, lists)
		if len(row.Others) != 0 {
			*lists = append(*lists, row.Others)
			row.Others = []location{{}}
		}
	}
	return rows
}

func (c locationCache) writeRows(w io.Writer, rows []instruction, first, last bool) error {
	var lists [][]location
	if c != nil {
		rows = detachLocations(rows, &lists)
	}
	data, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	// Keep the outer brackets and replace each ][ boundary by a comma.
	if !first {
		data[0] = ','
	}
	if !last {
		data = data[:len(data)-1]
	}
	// An escaped string cannot contain the unescaped JSON field name.
	// Only json.Marshal output goes into the stream, including every
	// source path and origin in the substituted arrays.
	const field = `"Others":`
	const slot = field + `[{"File":0,"Line":0,"Origin":""}]`
	for _, list := range lists {
		at := bytes.Index(data, []byte(slot))
		if at < 0 {
			return fmt.Errorf("expected Others field in listing batch")
		}
		if _, err := w.Write(data[:at+len(field)]); err != nil {
			return err
		}
		data = data[at+len(slot):]
		key := locationList{&list[0], len(list)}
		entry := c[key]
		var payload []byte
		if entry != nil {
			payload = entry.data
			entry.remaining--
		}
		if payload == nil {
			payload, err = json.Marshal(list)
			if err != nil {
				return err
			}
		}
		if entry != nil {
			if entry.remaining == 0 {
				delete(c, key)
			} else {
				entry.data = payload
			}
		}
		if _, err := w.Write(payload); err != nil {
			return err
		}
	}
	_, err = w.Write(data)
	return err
}

func build(name string, out mcs51.Output, src *mcs51.SourceListing) (report, error) {
	r := report{Target: out.Map.Device(), Reference: reference, Name: name, Bytes: len(out.Image)}
	if r.Target.CIP51() {
		for _, reg := range r.Target.Registers() {
			if reg.Page != "rtc" {
				r.Registers = append(r.Registers, reg)
			}
		}
	}
	owners := make(map[int]string, len(out.Image))
	for _, fn := range mcs51.SortedSymbols(out.Map.Code) {
		n, ok := out.Map.FunctionBytes[fn]
		if !ok || n == 0 {
			continue
		}
		pc := out.Map.Code[fn]
		entry := function{Convention: out.Conventions[fn], Name: fn, PC: pc, Size: n, File: -1}
		if limit, ok := out.Map.Recursion[fn]; ok {
			entry.Recursion = &limit
		}
		r.Functions = append(r.Functions, entry)
		for i := range n {
			owners[pc+i] = fn
		}
	}
	files := map[string]int{}
	fileID := func(path string) int {
		if path == "" {
			return -1
		}
		// Embedded headers have virtual names like <djnz51/stdio.h>.
		// Only resolve relative inputs that lack an exact snapshot.
		if _, ok := src.Sources.Files[path]; !ok {
			if abs, err := filepath.Abs(path); err == nil {
				path = abs
			}
		}
		if id, ok := files[path]; ok {
			return id
		}
		id := len(files)
		files[path] = id
		r.Paths = append(r.Paths, path)
		r.Files = append(r.Files, src.Sources.Files[path])
		return id
	}
	for _, path := range src.Inputs {
		fileID(path)
	}
	for _, fact := range out.Map.Metadata {
		item := listedFact{MetadataFact: fact}
		for _, ref := range fact.Sources {
			path, line := src.Sources.Physical(ref.File, ref.Line)
			item.Links = append(item.Links, location{File: fileID(path), Line: line})
		}
		r.Metadata = append(r.Metadata, item)
	}
	// A definition anchors the start of a linked function even if its
	// first instruction comes from a different line or an inlined callee.
	entries := make(map[int]function)
	originals := map[string]string{}
	for i := range r.Functions {
		fn := &r.Functions[i]
		// Constant clones share the source references of their original body.
		name := fn.Name
		if j := strings.LastIndex(name, ".const"); j > 0 {
			if _, ok := src.Definitions[name]; !ok {
				name = name[:j]
				originals[fn.Name] = name
			}
		}
		fn.describeLiterals(src, name)
		if def, ok := src.Definitions[name]; ok {
			path, line := src.Sources.Physical(def.File, def.Line)
			fn.File, fn.Line = fileID(path), line
			if end := src.DefinitionEnds[name]; fn.Specialized && end > def.Line && fn.File >= 0 && line > 0 {
				last, n := src.Sources.Physical(def.File, end)
				if last == path && n > line && n <= len(r.Files[fn.File]) {
					fn.End = n
				}
			}
			entries[fn.PC] = *fn
		}
	}
	// A header can supply both live and unused copies of a static
	// function in different units. A live definition takes precedence,
	// even if every call was inlined and no entry point remains.
	type position struct {
		path string
		line int
	}
	seen := map[position]bool{}
	// Conditional signatures can share a body and closing brace when
	// an embedded header is instantiated for multiple output sinks.
	liveEnds := map[position]bool{}
	for name, def := range src.Definitions {
		if end := src.DefinitionEnds[name]; end > def.Line {
			path, line := src.Sources.Physical(def.File, end)
			liveEnds[position{path, line}] = true
		}
		path, line := src.Sources.Physical(def.File, def.Line)
		seen[position{path, line}] = true
	}
	for _, def := range src.Unused {
		path, line := src.Sources.Physical(def.File, def.Line)
		last, end := src.Sources.Physical(def.File, def.End)
		id := fileID(path)
		if id < 0 || last != path || line < 1 || end < line || end > len(r.Files[id]) || seen[position{path, line}] || liveEnds[position{last, end}] {
			continue
		}
		seen[position{path, line}] = true
		r.Unused = append(r.Unused, unusedFunction{id, line, end, def.Name})
	}
	symbols := newSymbols(out.Map, src)
	count := 0
	marks := map[int]*ir.Optimization{}
	origins := map[int][]mcs51.Origin{}
	rows := strings.Split(strings.TrimSuffix(out.Listing, "\n"), "\n")
	r.Rows = make([]instruction, 0, len(rows))
	for i, row := range rows {
		prefix, tail, ok := strings.Cut(row, "  L")
		number, op, hasOp := strings.Cut(tail, "  ")
		address, bytes, hasBytes := strings.Cut(prefix, "  ")
		line, e1 := strconv.Atoi(number)
		pc, e2 := strconv.ParseUint(address, 16, 16)
		b, e3 := hex.DecodeString(strings.ReplaceAll(bytes, " ", ""))
		if !ok || !hasOp || !hasBytes || e1 != nil || e2 != nil || e3 != nil || len(b) == 0 {
			return r, fmt.Errorf("invalid listing row %d", i+1)
		}
		var ref mcs51.Origin
		if i < len(src.Rows) {
			ref = src.Rows[i]
		}
		if ref.Line != line {
			return r, fmt.Errorf("missing source reference for listing row %d", i+1)
		}
		hint := ""
		if ref.Line > 0 && i < len(src.RowHints) {
			hint = src.RowHints[i]
		}
		for len(b) > 0 {
			addr := int(pc)
			text, n, target := decode(addr, b, strings.HasPrefix(op, "DB "))
			if n == 0 {
				return r, fmt.Errorf("unknown 8051 encoding at %04X: % X", pc, b)
			}
			ins := instruction{Handwritten: strings.HasPrefix(op, "INLINE"), PC: addr, Bytes: fmt.Sprintf("% X", b[:n]), Op: text, Target: target, File: -1, Owner: owners[addr]}
			if !strings.HasPrefix(op, "DB ") {
				cost, extra := r.Target.Timing(b[0])
				ins.Timing = fmt.Sprintf("%d %s", cost, r.Target.Unit)
				if extra > 0 {
					ins.Timing += fmt.Sprintf(" (%d if taken)", cost+extra)
				}
			}
			if ref.Line > 0 {
				path, physical := src.Sources.Physical(ref.File, ref.Line)
				ins.File = fileID(path)
				ins.Line = physical
				ins.Origin = ref.Function
			} else if entry, ok := entries[addr]; ok && entry.Name == ins.Owner {
				// Entry setup has no expression-level source location.
				ins.File, ins.Line, ins.Origin = entry.File, entry.Line, entry.Name
			}
			if !strings.HasPrefix(text, "DB ") {
				ins.Note = symbols.note(b[:n], ref)
				// A lowered operation can start with setup such as CLR C.
				// Its variable describes the source, not an instruction operand.
				if ins.Note == "" && len(src.Shared[i]) == 0 && target < 0 && text != "RET" && text != "RETI" {
					ins.SourceHint = hint
				}
				hint = ""
			}
			for _, other := range src.Shared[i] {
				path, physical := src.Sources.Physical(other.File, other.Line)
				id := fileID(path)
				if id < 0 || physical <= 0 || id == ins.File && physical == ins.Line {
					continue
				}
				if ins.File < 0 {
					ins.File, ins.Line, ins.Origin = id, physical, other.Function
					continue
				}
				duplicate := slices.ContainsFunc(ins.Others, func(l location) bool { return l.File == id && l.Line == physical })
				if !duplicate {
					ins.Others = append(ins.Others, location{id, physical, other.Function})
				}
			}
			// An overlaid location may name a different object at each site.
			if len(ins.Others) > 0 {
				for _, other := range src.Shared[i] {
					if other.Function != ref.Function || symbols.note(b[:n], other) != ins.Note {
						ins.Note = symbols.note(b[:n], mcs51.Origin{})
						break
					}
				}
			}
			if _, reason, ok := strings.Cut(op, "  ; Trap: "); ok {
				ins.Note = "Trap: " + reason
			} else if strings.HasSuffix(op, "  ; "+ir.HaltTrap) {
				ins.Note = ir.HaltTrap
			} else if strings.HasSuffix(op, "  ; "+mcs51.CarryLoadNote) {
				ins.Idiom = mcs51.CarryLoadNote
			} else if strings.HasSuffix(op, "  ; "+mcs51.BorrowTestNote) {
				ins.Idiom = mcs51.BorrowTestNote
			} else if strings.HasSuffix(op, "  ; "+mcs51.CarryMaskNote) {
				ins.Idiom = mcs51.CarryMaskNote
			} else if strings.HasSuffix(op, "  ; "+mcs51.DoubleANote) {
				ins.Idiom = mcs51.DoubleANote
			} else if _, note, ok := strings.Cut(op, "  ; Shift "); ok {
				ins.Idiom = "Shift " + note
			} else if strings.HasSuffix(op, "  ; "+mcs51.CaseFirstNote) {
				ins.Note = mcs51.CaseFirstNote
			}
			if original, ok := originals[ins.Owner]; ok {
				if ins.Origin == original {
					ins.Origin = ins.Owner
				}
				for j := range ins.Others {
					if ins.Others[j].Origin == original {
						ins.Others[j].Origin = ins.Owner
					}
				}
			}
			if o := src.Optimizations[i]; o != nil && len(src.Shared[i]) == 0 {
				marks[addr] = o
			}
			origins[addr] = append([]mcs51.Origin{ref}, src.Shared[i]...)
			r.Rows = append(r.Rows, ins)
			pc += uint64(n)
			b = b[n:]
			count += n
		}
	}
	if count != r.Bytes {
		return r, fmt.Errorf("listing covers %d of %d bytes", count, r.Bytes)
	}
	slices.SortFunc(r.Rows, func(a, b instruction) int { return a.PC - b.PC })
	explainIdioms(r.Rows, out.Image)
	r.annotate(src, marks, out.Image, fileID)
	r.describeValues(src, out.Map, origins)
	r.Halts = mcs51.HaltPCs(out.Map.Code)
	r.Semihosting = out.Map.Semihosting
	r.Memory = buildMemory(out.Map, r.Rows)
	return r, nil
}

// A known base alone does not prove a pointer refers to the first byte.
// Keep the runtime offset visible when it can vary across calls.
func (fn *function) describeLiterals(src *mcs51.SourceListing, name string) {
	if len(fn.Pointers) == 0 {
		return
	}
	fn.Arguments = slices.Clone(fn.Arguments)
	for _, arg := range fn.Pointers {
		data := src.Literals[arg.Base]
		if len(data) == 0 || data[len(data)-1] != 0 {
			continue
		}
		text := strconv.Quote(string(data[:len(data)-1]))
		if offset, known := src.Offsets[name][arg.Index]; known {
			if offset != 0 {
				text += fmt.Sprintf(" + %d", offset)
			}
			if arg.OffsetLocation != "" {
				text += " (offset in " + arg.OffsetLocation + ")"
			}
			fn.Arguments[arg.Index] = arg.Name + " = " + text
		} else if arg.OffsetLocation != "" {
			fn.Arguments[arg.Index] = arg.Name + " → " + text + " + " + arg.OffsetLocation
		} else {
			fn.Arguments[arg.Index] = arg.Name + " base = " + text
		}
	}
	fn.Pointers = nil
}
