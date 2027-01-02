package ir

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/addrummond/djnz51/internal/parse"
)

// Only function signatures need parameter metadata. Keep ordinary object
// declarations small even when the target allows large argument lists.
type parameterInfo struct {
	formals          [MaxParams]*formalType
	entryLocals      int
	declarationOrder []int // nonempty for identifier lists
}

// A parameter's projected slot is shared by callers and the function body.
// params holds its ABI width, which may be narrower than a C pointer.
type formalType struct {
	lvalue
	declared *lvalue // parameter object before default argument promotions
	vaList   bool
	register bool
}

func (param *formalType) bodySlot() lvalue {
	if param.declared != nil {
		return *param.declared
	}
	return param.lvalue
}

// Hidden ABI arguments (such as a result address) have no C declaration.
func (d declaration) formalType(k int) *formalType {
	if d.parameterInfo != nil && d.formals[k] != nil {
		return d.formals[k]
	}
	return &formalType{}
}

type declaration struct {
	private     bool
	constexpr   bool
	constant    *constantObject
	threadLocal bool
	ctype       *sourceType
	*parameterInfo
	fixedCode  bool
	row        *declaration
	restricted bool

	register                          bool
	funcAlias                         bool
	atomic, atomicTarget              atomicKind
	arrays                            map[int]arrayParameter
	extents                           []extent
	effects                           []typeEffect
	source                            sourceKind
	incomplete                        bool          // External array with an unknown outer bound.
	unspecified                       bool          // C11 non-prototype declaration, distinct from f(void).
	layers                            pointerLayers // Additional pointer layers above the qualified target.
	variadic, vaList                  bool
	callback, callbackResult          *declaration
	record                            structParam // Pointee layout for a stored record address.
	pointee                           Type        // Stored pointer target, or return target for a pointer-valued function.
	stored                            pointerKind
	alias, enumerator, enumeration    bool
	value                             uint64
	name                              string // linked name, including the unit prefix for internal linkage
	typ                               Type
	function, static, volatile, table bool
	defined, tentative, readOnly      bool
	inlineOnly                        bool   // This unit does not supply a C external definition.
	libraryHeader                     string // Bundled inline body, retained across compatible prototypes.
	params                            []Type
	pos                               token
	tag, target                       string
	fields                            []field
	boolean                           bool
	length                            int
	dims                              []int
}

// Only target facts, the resolved signature, name allocation and diagnostic
// reporting are common to checking and emission.
type phaseContext struct {
	model     MemoryModel
	signature declaration
	nextLocal int
	errors    *diagnostics
	failed    bool
}

// frontend checks a translation unit and records its definitions in the module.
type frontend struct {
	// During linkage replay, report constraints even for an inline
	// definition checked in a scratch module and discarded at link time.
	inlineDiagnostics *checkedModule
	inlineWarningName string
	functionUses      map[string]bool // External function references during inline linkage replay.
	unitName          string
	recordTags        []map[string]string
	phaseContext
	module        *checkedModule
	stringsByExpr map[*parse.Expr]decodedString
	literalPlans  map[*parse.Expr]*checkedLocal
	selections    map[*parse.Expr]*genericSelection
	definitions   map[*parse.Specifiers]declaration
	initOperands  map[*parse.Expr]*checkedExpr
	nextRegion    int
	actionPlan    *checkedAction
	reservations  map[string]reservation
	prototype     bool
	outerParams   *frontend
	paramDepth    int
	linked        map[string]declaration // Linkage constraints, independent of lexical visibility.
	fullParams    map[string]bool
	enumTags      []map[string]*enumTag
	decls         map[string]declaration
	private       map[string]privateScope
	params        map[string]int
	scopes        []map[string]declaration
	tags          map[string][]field
	anonymous     anonymousRecords
	prefix        string
	depth         int
}

// Parse compiles a single preprocessed source without qualifying static names.
func Parse(src []byte) (*Program, error) { return ParseUnits([]Unit{{Source: src}}) }

// ParseUnits type-checks each unit in its own C namespace. Only explicit
// declarations are visible within a unit. A second pass resolves references
// using linkage and removes functions unreachable from main.
func ParseUnits(units []Unit) (*Program, error) {
	return ParseUnitsWithInterrupts(units, nil)
}

// ParseUnitsWithInterrupts retains each configured handler as a separate
// entry point. The program owns its copy of the vector assignments.
func ParseUnitsWithInterrupts(units []Unit, interrupts map[int]string) (*Program, error) {
	return ParseUnitsWithModel(units, interrupts, MemoryModel{})
}

// MemoryModel holds the target facts needed before placement. The zero
// value keeps the classic two-byte pointer ABI and one-page VLA bound.
type MemoryModel struct {
	Threads        int
	RecursionStack int
	FarPointers    bool
	XDATABytes     int
	Skipped        map[string][]int  // Inactive source lines by presumed filename.
	KeepRAM        map[string]string // Explicit benchmark placement overrides.
	ReaderCosts    func(*Program, map[string]bool) map[string]ReaderCost
}

func ParseUnitsWithModel(units []Unit, interrupts map[int]string, model MemoryModel) (*Program, error) {
	return parseUnits(units, interrupts, false, model)
}

// CheckUnit checks declarations and bodies without requiring a main or
// resolving external symbols. Only a whole-program build can emit code.
func CheckUnit(u Unit) error {
	return CheckUnitWithPointers(u, false)
}

// CheckUnitWithPointers selects the pointer representation for type checking.
func CheckUnitWithPointers(u Unit, far bool) error {
	_, err := parseUnits([]Unit{u}, nil, true, MemoryModel{FarPointers: far})
	return err
}

func parseUnits(units []Unit, interrupts map[int]string, checkOnly bool, model MemoryModel) (*Program, error) {
	return compileTrees(readTrees(units), interrupts, checkOnly, model)
}

func readTrees(units []Unit) []syntaxUnit {
	trees := make([]syntaxUnit, len(units))
	for i, u := range units {
		trees[i] = readUnit(u, false)
	}
	return trees
}

func compileTrees(trees []syntaxUnit, interrupts map[int]string, checkOnly bool, model MemoryModel) (*Program, error) {
	if checkOnly {
		return compileWithPlan(trees, interrupts, true, model, &addressPlan{})
	}
	plan := &addressPlan{readers: map[string]*readerGroup{}}
	p, err := compileWithPlan(trees, interrupts, false, model, plan)
	if err != nil {
		return nil, err
	}
	layout := p.readerLayout(plan.readers, model)
	if len(layout.literalPools) == 0 && len(layout.full) == 0 {
		return p, nil
	}
	// An unsupported literal use or forwarding path can prevent rebasing.
	// Keep the verified program in that case, before starting size search.
	if q, err := compileWithPlan(trees, interrupts, false, model, layout); err == nil {
		return q, nil
	}
	return p, nil
}

func compileWithPlan(trees []syntaxUnit, interrupts map[int]string, checkOnly bool, model MemoryModel, plan *addressPlan) (*Program, error) {
	if model.RecursionStack < 0 || model.RecursionStack > model.XDATABytes {
		return nil, fmt.Errorf("-recursion-stack=%d outside XDATA capacity 0..%d", model.RecursionStack, model.XDATABytes)
	}
	if plan.full == nil {
		plan.full = map[string]bool{}
	}
	for pass := 0; ; pass++ {
		plan.changed = false
		plan.current = maps.Clone(plan.full)
		m, err := checkUnits(trees, interrupts, model, plan)
		if err != nil {
			return nil, err
		}
		if pass == 0 && !checkOnly && len(trees) > 1 && len(m.shared) > 0 {
			m.linkPrivateParameters(plan)
		}
		prog, err := m.build(plan, checkOnly, len(trees))
		if err != nil || checkOnly || !plan.changed {
			return prog, err
		}
	}
}

func checkUnits(units []syntaxUnit, interrupts map[int]string, model MemoryModel, plan *addressPlan) (*checkedModule, error) {
	var errs diagnostics
	check := func(fallback map[inlineKey]bool) *checkedModule {
		m := newModule(model, interrupts)
		m.fallback = fallback
		if fallback != nil {
			m.functionUses = map[string]bool{}
		}
		for k, u := range units {
			if len(errs) >= maxDiagnostics {
				break
			}
			m.checkUnit(u, k, len(units) > 1, false, plan.current, &errs)
		}
		return m
	}
	m := check(nil)
	if len(errs) == 0 && len(m.inlineBodies) > 0 {
		// A later extern declaration can make a body external. Replay
		// checked linkage decisions on the same immutable syntax trees.
		fallback := map[inlineKey]bool{}
		for key := range m.inlineBodies {
			fallback[key] = !m.linked[key.name].defined
		}
		m = check(fallback)
	}
	if len(errs) == 0 {
		m.bindRecordAddresses()
		m.bindAssertions(&errs)
		if len(errs) == 0 {
			m.checkShared(plan, &errs, nil, nil)
		}
	}
	if len(errs) != 0 {
		return nil, errors.Join(errs...)
	}
	return m, nil
}

// A generated runtime, when needed, is a separate compilation unit with
// its own syntax and checked definitions.
func (m *checkedModule) build(plan *addressPlan, checkOnly bool, unitCount int) (*Program, error) {
	var errs diagnostics
	model := m.model
	prog := &Program{recursionStack: model.RecursionStack, FarPointers: model.FarPointers, xdataBytes: model.XDATABytes, Bools: map[string]bool{}}
	callbacks := newCallbacks()
	m.lower(prog, callbacks, plan, &errs)
	var private map[string]Func
	if !checkOnly && !plan.changed && len(m.shared) > 0 && unitCount > 1 {
		private = m.indexPrivate(prog)
	}
	if !checkOnly && !plan.changed && len(errs) == 0 {
		values := m.scalarConstants()
		if model.Threads > 0 {
			if err := m.threadTiming(prog, values); err != nil {
				return nil, err
			}
		}
		prog.propagateScalars(values)
		runtime, err := prog.lowerFloats()
		if err != nil {
			return nil, err
		}
		if len(runtime) != 0 {
			prog.RuntimeSource = &Unit{Name: "<softfloat>", Source: runtime}
			u := readUnit(*prog.RuntimeSource, true)
			rt := newModule(model, nil)
			rt.linked, rt.files, rt.anonymous, rt.hot = m.linked, m.files, m.anonymous, m.hot
			rt.Interrupts, rt.IRQPriorities, rt.FirmwareIRQs = prog.Interrupts, prog.IRQPriorities, prog.FirmwareIRQs
			rt.XDataLayout = prog.XDataLayout
			rt.FixedCode, rt.RAMRegions, rt.Registers = prog.FixedCode, prog.RAMRegions, prog.Registers
			rt.Initial, rt.Addresses = prog.Initial, prog.Addresses
			rt.checkUnit(u, unitCount, unitCount > 1, true, plan.current, &errs)
			if len(errs) == 0 {
				rt.lower(prog, callbacks, plan, &errs)
			}
		}
	}
	if len(errs) != 0 {
		return nil, errors.Join(errs...)
	}
	linked, files, anonymous, hot := m.linked, m.files, m.anonymous, m.hot
	if checkOnly || plan.changed {
		return nil, nil
	}
	if main := linked["main"]; !main.function || !main.defined {
		return nil, fmt.Errorf("1:1: missing main definition")
	}

	for i := 1; i < model.Threads; i++ {
		prog.ThreadRoots = append(prog.ThreadRoots, fmt.Sprintf("__thread%d", i))
	}
	if model.Threads > 0 && linked["timespec_get"].defined {
		prog.useCalendarSleep()
	}
	if err := callbacks.resolve(prog, anonymous, m.stdio); err != nil {
		return nil, err
	}
	prog.checkAccesses(m.warn)
	if err := prog.pruneVariadicReads(); err != nil {
		return nil, err
	}
	m.redirectStdio(prog)
	prog.floatStorage()

	if err := prog.filterReachable(files, true); err != nil {
		return nil, err
	}
	if len(m.fallback) > 0 {
		// Source references count even in dead code. Also include roots
		// and callback targets supplied by the compiler or command line.
		used := m.functionUses
		for _, f := range prog.Funcs {
			used[f.Name] = true
		}
		for name := range callbacks.ids {
			used[name] = true
		}
		m.checkShared(plan, &errs, used, private)
		if len(errs) != 0 {
			return nil, errors.Join(errs...)
		}
	}
	if len(prog.ThreadRoots) > 0 || linked["__djnz_rand_state"].name != "" {
		prog.trimRuntimeStorage(fmt.Sprintf("u%d.", unitCount-1))
	}
	// A prototype can follow the definition in another unit. Apply the
	// attribute by linked name before pointer specialization copies bodies.
	for i, f := range prog.Funcs {
		prog.Funcs[i].Hot = hot[f.Name]
	}
	// Specialization by a caller's static base is invalid when the
	// same automatic object can exist in several active frames.
	if prog.hasCycles && prog.prepareCycles(plan) {
		return nil, nil
	}
	if err := prog.prepareTLS(m.tls); err != nil {
		return nil, err
	}
	if len(plan.literalPools) > 0 {
		if err := prog.poolLiteralArguments(plan.literalPools); err != nil {
			return nil, err
		}
	}
	if err := prog.resolvePointers(plan.readers); err != nil {
		return nil, err
	}
	if prog.hasCycles {
		if err := prog.lowerCycles(files); err != nil {
			return nil, err
		}
		prog.hasCycles = false
	}
	var threadOwners map[string]string
	if prog.FirmwareIRQs {
		// Specialization resolves formal bases before escape analysis.
		owners, err := prog.entryOwners(files, false)
		if err != nil {
			return nil, err
		}
		if len(prog.ThreadRoots) > 0 {
			threadOwners = owners
			if err := prog.checkThreads(owners); err != nil {
				return nil, err
			}
		}
		prog.preserveShared(owners)
	}
	if len(prog.RAMRegions) > 0 {
		for name, region := range prog.RAMRegions {
			if region == "BIT" && !prog.Bools[name] {
				return nil, fmt.Errorf("djnz51_test_and_clear requires a bit-addressable bool without a byte address: %s", name)
			}
		}
		for name := range prog.FixedCode {
			if prog.RAMRegions[name] != "" {
				return nil, fmt.Errorf("conflicting RAM and CODE placement for %s", name)
			}
		}
		for _, o := range prog.Objects {
			if o.Size > 256 && internalRAM(prog.RAMRegions[o.Name]) {
				return nil, fmt.Errorf("RAM array %s exceeds 256 bytes", o.Name)
			}
		}
		for _, t := range prog.Tables {
			if len(t.Data) > 256 && internalRAM(prog.RAMRegions[t.Name]) {
				return nil, fmt.Errorf("RAM array %s exceeds 256 bytes", t.Name)
			}
		}
	}
	prog.Warnings = m.warnings
	prog.pinTables()
	prog.promoteTables(m.tls, model.KeepRAM, threadOwners)
	prog.placeConstants()
	prog.constants = nil
	borrowed := prog.borrowedArrays()
	usedTables := map[string]bool{}
	globals := map[string]bool{}
	for _, g := range prog.Globals {
		globals[g.Name] = true
	}
	for _, f := range prog.Funcs {
		locals := map[string]bool{}
		for _, local := range f.Locals {
			locals[local.Name] = true
		}
		for _, i := range f.Code {
			switch i.Op {
			case OpLoad, OpStore, OpALoad, OpAStore:
				if !globals[i.Name] && !locals[i.Name] && !borrowed[f.Name][i.Name] {
					return nil, fmt.Errorf("%s%d:1: unresolved object %s", files[f.Name], i.Line, i.Name)
				}
			case OpAddr, OpLookup:
				if d := linked[i.Name]; d.table && !d.defined {
					return nil, fmt.Errorf("%s%d:1: unresolved table %s", files[f.Name], i.Line, i.Name)
				}
				if d, ok := linked[i.Name]; ok && !d.table && !d.defined && !d.tentative && !globals[i.Name] {
					return nil, fmt.Errorf("%s%d:1: unresolved object %s", files[f.Name], i.Line, i.Name)
				}
				usedTables[i.Name] = true
			case OpCall:
				for _, name := range i.Bases {
					if d := linked[name]; d.table && !d.defined {
						return nil, fmt.Errorf("%s%d:1: unresolved table %s", files[f.Name], i.Line, name)
					}
					usedTables[name] = true
				}
			}
		}
	}
	prog.retainTables(usedTables)
	prog.widenIndexes()
	prog.internNames()
	if err := prog.Verify(); err != nil {
		return nil, fmt.Errorf("invalid IR: %w", err)
	}
	return prog, nil
}

func internalRAM(region string) bool { return region == "DATA" || region == "IDATA" }

func (d declaration) compatible(prev declaration) bool {
	return d.compatibleWith(prev, nil)
}

func (d declaration) compatibleWith(prev declaration, records anonymousRecords) bool {
	return d.threadLocal == prev.threadLocal && d.target == prev.target && records.compatible(d.sourceType(), prev.sourceType())
}

func (p *frontend) numericType(words []token, t token, source *sourceKind) Type {
	var sign, base string
	var longs int
	var short bool
	for _, t := range words {
		switch t.Text {
		case "unsigned", "signed":
			if sign != "" {
				p.fail(t, "conflicting integer sign specifiers")
				return Void
			}
			sign = t.Text
		case "long":
			longs++
			if longs > 2 || short {
				p.fail(t, "invalid integer width")
				return Void
			}
		case "short":
			if short || longs > 0 {
				p.fail(t, "invalid integer width")
				return Void
			}
			short = true
			*source = shortInt
		case "char", "int", "__int24", "double":
			if base != "" {
				p.fail(t, "conflicting integer types")
				return Void
			}
			base = t.Text
		default:
			p.fail(t, "conflicting integer types")
			return Void
		}
	}
	if base == "" && sign == "" && longs == 0 && !short {
		p.fail(t, "unsupported declaration starting with %q", t.Text)
		return Void
	}
	if base == "double" {
		if sign != "" || short || longs > 1 {
			p.fail(t, "invalid double type specifiers")
			return Void
		}
		if longs == 1 {
			return LongDouble
		}
		return Double
	}
	if (longs > 0 || short) && base != "" && base != "int" {
		p.fail(t, "invalid integer width for %s", base)
		return Void
	}
	switch {
	case base == "char":
		if sign == "" {
			*source = plainChar
		}
		if sign == "signed" {
			return Sbyte
		}
		return Byte
	case base == "__int24":
		if sign == "unsigned" {
			return Uint24
		}
		return Int24
	case longs == 2:
		if sign == "unsigned" {
			return UlongLong
		}
		return LongLong
	case longs == 1:
		if sign == "unsigned" {
			return Ulong
		}
		return Long
	default:
		if sign == "unsigned" {
			return Uint
		}
		return Int
	}
}

func (p *frontend) xdataAddress(n *parse.Declaration) int {
	a := n.Attributes[0]
	if len(a.Args) != 1 || len(n.Declarators) != 1 {
		p.fail(a.Name, "xdata_at requires one address and one object")
		return -1
	}
	addr, _ := p.integerConstant(a.Args[0])
	if addr >= 65536 {
		p.fail(a.Name, "xdata_at address outside XDATA")
		return -1
	}
	return int(addr)
}

func (p *frontend) constrainLayout(d declaration, address, alignment int) {
	if p.failed || address < 0 && alignment == 0 {
		return
	}
	if d.threadLocal {
		p.fail(d.pos, "fixed placement or alignment on thread-local object")
		return
	}
	if p.module.XDataLayout == nil {
		p.module.XDataLayout = map[string]XDataLayout{}
	}
	l := p.module.XDataLayout[d.name]
	if address >= 0 {
		if l.Fixed && l.Address != address {
			p.fail(d.pos, "conflicting xdata_at addresses for %q", d.pos.Text)
			return
		}
		l.Address, l.Fixed = address, true
	}
	l.Alignment = max(l.Alignment, alignment)
	if l.Fixed && l.Alignment > 1 && l.Address%l.Alignment != 0 {
		p.fail(d.pos, "xdata_at address violates alignment for %q", d.pos.Text)
		return
	}
	p.module.XDataLayout[d.name] = l
}

func (p *frontend) constrainRAM(d declaration, attr string) {
	if attr == "" || p.failed {
		return
	}
	if _, register := p.module.Registers[d.name]; register || d.function || d.target != "" {
		p.fail(d.pos, "[[djnz51::%s]] requires a RAM object with static storage duration", attr)
		return
	}
	region := strings.ToUpper(attr)
	if p.module.RAMRegions == nil {
		p.module.RAMRegions = map[string]string{}
	}
	if prev := p.module.RAMRegions[d.name]; prev != "" && prev != region {
		p.fail(d.pos, "conflicting RAM regions for %q: %s and %s", d.pos.Text, prev, region)
		return
	}
	p.module.RAMRegions[d.name] = region
}

func (p *frontend) declaration(linked map[string]declaration, hot map[string]int, node *parse.Declaration, extended bool) {
	tree := node.Body
	if tree != nil && len(node.Declarators) != 1 {
		p.fail(node.At, "function definition cannot share a declaration")
		return
	}
	var attribute string
	address := -1
	var vector, irqPriority, codeAddress uint64
	priority, depth := 2, 0
	attrs := node.Attributes
	if extended {
		if attrs[0].Name.Text == "extended_inline" {
			attrs = attrs[1:]
		} else {
			attrs = attrs[:len(attrs)-1]
		}
	}
	if len(attrs) > 1 {
		p.fail(node.At, "only one djnz51 code generation attribute is supported per declaration")
		return
	}
	if len(attrs) == 1 {
		a := attrs[0]
		if extended && (a.Name.Text == "sfr" || a.Name.Text == "sbit" || a.Name.Text == "xdata_at" || a.Name.Text == "code_at") {
			p.fail(a.Name, "extended_inline cannot accompany %s", a.Name.Text)
			return
		}
		attribute = a.Name.Text
		if a.Namespace.Text != "djnz51" {
			p.fail(a.Name, "expected djnz51 attribute")
			return
		}
		n := len(a.Args)
		switch attribute {
		case "hot":
			if n == 1 {
				v, _ := p.integerConstant(a.Args[0])
				priority = int(v)
			}
			if a.Parenthesized && n == 0 || n > 1 || priority < 1 || priority > 3 {
				p.fail(a.Name, "hot requires a constant from 1 to 3")
				return
			}
		case "data", "idata", "xdata":
			if n != 0 {
				p.fail(a.Name, "expected djnz51 attribute closing brackets")
				return
			}
		case "xdata_at":
			address = p.xdataAddress(node)
			attribute = "xdata"
		case "code_at":
			if n != 1 || len(node.Declarators) != 1 || node.Declarators[0].Init != nil {
				p.fail(a.Name, "code_at requires one address and one uninitialized const object")
				return
			}
			codeAddress, _ = p.integerConstant(a.Args[0])
			if codeAddress >= maxCodeObject {
				p.fail(a.Name, "code_at address outside CODE")
				return
			}
		case "sfr", "sbit":
			bit := attribute == "sbit"
			if bit && n != 2 || !bit && n != 1 {
				p.fail(a.Name, "invalid register address")
				return
			}
			p.registerDeclaration(p.registerAddress(bit, a.Args), node)
			return
		case "interrupt":
			if n < 1 || n > 2 {
				p.fail(a.Name, "expected interrupt vector and optional priority")
				return
			}
			vector, _ = p.integerConstant(a.Args[0])
			if n == 2 {
				irqPriority, _ = p.integerConstant(a.Args[1])
				if irqPriority > uint64(^uint(0)>>1) {
					p.fail(a.Name, "invalid interrupt priority")
					return
				}
			}
		case "assert_handler", "putchar", "getchar", "private":
			if a.Parenthesized {
				p.fail(a.Name, "%s takes no arguments", attribute)
				return
			}
		case "max_depth":
			if n == 1 {
				v, _ := p.integerConstant(a.Args[0])
				depth = int(v)
			}
			if depth < 1 || depth > 256 {
				p.fail(a.Name, "max_depth requires a constant from 1 to 256")
				return
			}
		default:
			p.fail(a.Name, "expected djnz51 attribute")
			return
		}
	}
	var static, extern, inline, noreturn, tls, ce bool
	alignment := p.ramAlignment(node, attribute)
	aligned := len(node.Alignments) != 0
	for _, t := range node.Storage {
		if t.Text == "constexpr" && !ce {
			ce = true
			continue
		}
		if (t.Text == "_Thread_local" || t.Text == "thread_local") && !tls && p.module.model.Threads > 0 {
			tls = true
			continue
		}
		if static || extern || t.Text != "static" && t.Text != "extern" {
			p.fail(t, "unsupported declaration starting with %q", t.Text)
			return
		}
		static = t.Text == "static"
		extern = t.Text == "extern"
	}
	if attribute == "private" {
		if extern || ce || tls {
			p.fail(node.At, "private requires an internal function declaration")
			return
		}
		static = true
	}
	if ce && (extern || tls || tree != nil) {
		p.fail(node.At, "invalid constexpr declaration")
		return
	}
	for _, t := range node.Functions {
		inline = inline || t.Text == "inline"
		noreturn = noreturn || t.Text == "_Noreturn"
	}
	spec := p.resolveSpec(&node.Specifiers)
	spec.constexpr = ce
	if p.failed {
		return
	}
	for i, item := range node.Declarators {
		body := tree != nil
		t, _ := p.composeType(spec, item.Declarator)
		if p.failed {
			return
		}
		if attribute == "private" {
			if t.kind != cFunction {
				p.fail(item.Name, "private requires a function declaration")
				return
			}
			p.declarePrivate(item.Name)
		} else if p.private[item.Name.Source].names[item.Name.Text] != "" {
			p.fail(item.Name, "redeclaration of %q must also be private", item.Name.Text)
			return
		}
		if p.failed {
			return
		}
		var fallback, alternative bool
		if body && inline && !static {
			fallback, alternative = p.module.fallback[inlineKey{p.prefix, item.Name.Text}]
		}
		variable := inline && t.kind != cFunction
		if extended && !(variable || inline && body) {
			p.fail(item.Name, "extended_inline requires an inline function definition or inline variable")
			return
		}
		if variable && !extended {
			p.module.warnInline(item.Name, p.unitName, item.Name.Text, "C11 permits inline only on functions")
		}
		shared := fallback || variable && !static && (!extern || item.Init != nil)
		if variable && (tls || attribute != "" || p.actionPlan != nil) {
			p.fail(item.Name, "inline variables require file scope without placement attributes or thread storage")
			return
		}
		var capture *inlineCapture
		if shared || alternative {
			capture = p.beginInline(item.Name, shared)
			if p.failed {
				return
			}
			if capture.parent != p.module {
				defer func(parent *checkedModule) { p.module = parent }(capture.parent)
			}
		}
		if alternative {
			p.inlineDiagnostics = capture.parent
			if !extended {
				p.inlineWarningName = item.Name.Text
			}
			defer func() { p.inlineDiagnostics, p.inlineWarningName = nil, "" }()
		}
		d, names := p.linkedDeclarator(spec, static || ce && !variable, extern || attribute == "code_at", attribute, item, body, t, tls)
		if body && len(p.scopes) > 0 {
			defer p.popScope()
		}
		if p.failed {
			return
		}
		if tls {
			p.threadLocal(d)
		}
		if p.failed {
			return
		}
		if aligned && d.function {
			p.fail(d.pos, "alignment requires an object declaration")
			return
		}
		if noreturn && !d.function {
			p.fail(d.pos, "function specifier requires a function declaration")
			return
		}
		if d.function && inline && !extern && !d.static {
			prev, exists := p.decls[d.pos.Text]
			libraryBody := body && strings.HasPrefix(d.pos.File, "<djnz51/")
			if libraryBody {
				d.libraryHeader = d.pos.File
			}
			d.inlineOnly = !fallback && (libraryBody || !exists || prev.inlineOnly)
		}
		if body && stdioName(d.pos.Text) {
			p.fail(d.pos, "%s is reserved by <stdio.h>, use [[djnz51::%s]] on a differently named function", d.pos.Text, d.pos.Text)
			return
		}
		switch attribute {
		case "putchar", "getchar":
			p.bindStdio(attribute, d)
			if p.failed {
				return
			}
		case "code_at":
			if d.function || d.stored != 0 || d.callback != nil || d.incomplete || d.typ == Void && d.tag == "" || !d.table && !d.codeEligible() || d.hasFlexibleMember() {
				p.fail(d.pos, "code_at requires a complete nonvolatile const object")
				return
			}
			if !p.bindFixedCode(d, int(codeAddress)) {
				return
			}
			d.defined = true
			d.fixedCode = true
		case "data", "idata", "xdata":
			p.constrainRAM(d, attribute)
			p.constrainLayout(d, address, alignment)
			if p.failed {
				return
			}
		case "interrupt":
			if !d.function || d.static || d.typ != Void || d.variadic || len(d.params) != 0 || !body {
				p.fail(d.pos, "interrupt requires an external void function definition with no parameters")
				return
			}
			p.bindInterrupt(d, int(vector), int(irqPriority))
		case "assert_handler":
			if !validAssertHandler(d) {
				p.fail(d.pos, "assert_handler requires void return and parameters (void), (unsigned), (const char *, unsigned) or (const char *, unsigned, const char *)")
				return
			}
			if d.inlineOnly {
				p.fail(d.pos, "assert_handler requires a definition with storage: use static inline or omit inline")
				return
			}
			if first := p.module.assertHandler; first != nil {
				prev := first.pos
				p.fail(d.pos, "multiple assertion handlers: %q conflicts with %q", d.pos.Text, prev.Text)
				p.errors.report(prev, "first assertion handler %q defined here", prev.Text)
				return
			}
			handler := d
			p.module.assertHandler = &handler
		case "max_depth":
			if !d.function || !body {
				p.fail(d.pos, "max_depth requires a function definition")
				return
			}
		case "hot":
			if !d.function {
				p.fail(d.pos, "[[djnz51::hot]] requires a function declaration")
				return
			}
			hot[d.name] = max(hot[d.name], priority)
		}
		if body && !d.function {
			p.fail(d.pos, "expected function declarator")
			return
		}
		if body {
			if i != 0 {
				p.fail(d.pos, "function definition cannot share a declaration")
				return
			}
			if d.defined {
				p.fail(d.pos, "duplicate definition of %q", d.pos.Text)
				return
			}
			if len(names) != len(d.params) {
				p.fail(d.pos, "function definition requires parameter names")
				return
			}
			d.defined = true
		}
		key := p.fileKey(d.pos)
		d.private = attribute == "private"
		wasInline := p.decls[key].inlineOnly
		p.decls[key] = d
		if prev, ok := linked[d.name]; ok {
			if !d.compatibleWith(prev, p.anonymous) {
				p.fail(d.pos, "conflicting declaration of %q", d.name)
				return
			}
			// A prototype or extern may inherit defined from an earlier
			// declaration. An extern following an inline-only definition
			// makes that definition external.
			defines := body || wasInline && d.defined || !d.function && (!extern || item.Init != nil || attribute == "code_at")
			repeated := attribute == "code_at" && prev.fixedCode ||
				shared && len(p.module.shared[d.name]) > 0
			if (prev.defined || prev.tentative) && defines && !d.inlineOnly && !repeated {
				p.fail(d.pos, "duplicate definition of %q", d.name)
				return
			}
		}
		if body {
			p.function(d, names, depth, inline, tree)
		}
		if capture != nil {
			if shared {
				p.finishInline(capture, d, item.InlineTokens, extended)
			}
			p.module = capture.parent
		}
		if body {
			return
		}
	}
}

// Each declarator gets its own linkage, pointer depth and array bound.
func (p *frontend) linkedDeclarator(spec declaration, static, extern bool, attribute string, item parse.InitDeclarator, body bool, t *constructor, tls bool) (declaration, map[string]int) {
	id := item.Name
	original := spec
	if p.failed {
		return declaration{}, nil
	}
	spec, suffix := p.projectDecl(spec, t, id, namedDecl)
	if len(spec.effects) > 0 || spec.ctype.variablyModified() {
		p.fail(id, "variably modified type requires block or prototype scope and no linkage")
		return declaration{}, nil
	}
	if original.constexpr {
		p.qualifyConstant(&spec, item, t)
		if p.failed {
			return declaration{}, nil
		}
	}
	var op *parse.Operator
	if len(suffix) > 0 && suffix[0].function() {
		op = suffix[0].op
		suffix = nil
	}
	array := len(suffix) != 0
	init := item.Init
	typ, tag, boolean, constant, volatile := spec.typ, spec.tag, spec.boolean, spec.readOnly, spec.volatile
	pointer := spec.stored != 0
	atomicPointer := pointer && spec.atomic != 0
	if p.failed {
		return declaration{}, nil
	}
	key := p.fileKey(id)
	prev, exists := p.decls[key]
	if exists && (prev.alias || prev.enumerator) {
		p.fail(id, "conflicting declaration of %q", id.Text)
		return declaration{}, nil
	}
	function := spec.funcAlias || op != nil
	// Only an external tentative definition can wait for its tag
	// to be completed later in this translation unit.
	if incompleteFields(spec.fields) && (init != nil || !extern && (static || array || function || p.actionPlan != nil)) {
		p.fail(id, "unknown struct tag or incomplete aggregate type")
		return declaration{}, nil
	}
	// An extern redeclaration, or a function declaration without a storage
	// class, inherits the linkage of an earlier visible declaration.
	if exists && (extern || function && !static) {
		static = prev.static
	}
	d := declaration{ctype: spec.ctype, restricted: spec.restricted, name: id.Text, typ: typ, static: static, volatile: volatile, function: function, table: constant, pos: id}
	if spec.callback != nil {
		if function {
			d.callbackResult = spec.callback
		} else {
			d.callback = spec.callback
		}
		d.table = false
		d.readOnly = constant
		if !pointer {
			constant = false
		}
	}
	d.atomic = spec.atomic
	d.constexpr = original.constexpr
	d.row = spec.row
	d.layers = spec.layers
	if d.layers != "" && spec.tag != "" {
		p.fail(id, "expected scalar pointer object")
		return declaration{}, nil
	}
	if spec.row != nil {
		d.table = false
		d.readOnly = constant
		constant = false
	}
	d.stored, d.pointee, d.record = spec.stored, spec.pointee, spec.record
	d.atomicTarget = spec.atomicTarget
	d.tag = tag
	d.source = spec.source
	d.fields = spec.fields
	d.boolean = boolean
	d.vaList = spec.vaList
	if static {
		d.name = p.prefix + key
	}
	// Only a const pointer to a single object can be a fixed alias.
	d.threadLocal = tls
	alias := !tls && attribute == "" && pointer && original.stored == 0 && spec.row == nil && !atomicPointer && d.layers == "" && d.callback == nil && static && constant && !volatile && !original.readOnly && !original.volatile && !function &&
		init != nil && init.Expr != nil && init.Expr.Kind == parse.ExprPrefix && init.Expr.At.Text == "&" && init.Expr.Left.Kind == parse.ExprName && p.decls[init.Expr.Left.At.Text].length == 0
	if alias {
		if exists {
			p.fail(id, "duplicate pointer declaration")
			return declaration{}, nil
		}
		original.name, original.static, original.pos = d.name, true, id
		return p.pointer(original, init.Expr.Left.At), nil
	}
	if pointer {
		d.table = false
		d.readOnly = spec.readOnly
		constant = false
	}
	// Byte tables also accept string initializers. Other constants use
	// the ordinary initializer and layout before CODE placement.
	if constant && !function && (tls || d.atomic != 0 || d.tag != "" || volatile || d.boolean || !d.typ.IsByte() || !array) {
		d.table = false
		d.readOnly = true
		constant = false
	}
	if array {
		// A visible complete declaration supplies the outer bound before
		// the initializer is checked, even for a partial initializer.
		boundInit := init
		inherited := exists && prev.length > 0 && !prev.incomplete
		if inherited {
			boundInit = nil
		}
		allowIncomplete := extern || inherited || !static && p.actionPlan == nil
		d.length = p.arrayBound(&d, allowIncomplete, suffix, boundInit, attribute)
	}
	if p.failed {
		return declaration{}, nil
	}
	var names map[string]int
	if d.function {
		if d.tag != "" {
			if id.Text == "main" {
				p.fail(id, "main cannot return an aggregate")
				return declaration{}, nil
			}
			d.typ = p.pointerType() // The result is the address of caller-owned storage.
		}
		// Result qualifiers participate in signature compatibility. They
		// do not designate a constant table or make a call an lvalue.
		d.table, d.readOnly = false, spec.readOnly
		if spec.funcAlias {
			name, static, pos := d.name, d.static, d.pos
			d = *spec.callback
			d.name, d.static, d.pos = name, static, pos
			d.params = slices.Clone(d.params)
			for k := range d.params {
				if d.formalType(k).stored != 0 {
					p.module.full = append(p.module.full, formal(name, k))
				}
			}
		} else {
			d.unspecified = len(op.Params) == 0 && !body && !op.Variadic
			// The return type belongs to the surrounding scope, even for
			// a pointer-to-array result with a bound after the parameter list.
			// A definition keeps the parameter scope open through its body.
			p.pushScope()
			d.params, names = p.parameters(&d, op)
			if !body {
				p.popScope()
			}
			if len(op.Identifiers) > 0 && !p.failed {
				promoteIdentifierParameters(&d)
			}
			if p.failed {
				return declaration{}, nil
			}
			d.ctype = d.functionType(spec.sourceType())
		}
		if id.Text == "main" && (static || d.variadic || len(d.params) != 0) {
			p.fail(id, "main must have external linkage and no parameters")
			return declaration{}, nil
		}
	}
	d.bindShape()
	if exists {
		if prev.static != static || !d.compatible(prev) {
			p.fail(id, "conflicting or duplicate declaration of %q", id.Text)
			return declaration{}, nil
		}
		d.ctype = d.ctype.composite(prev.ctype)
		d.defined, d.tentative = prev.defined, prev.tentative
		d.fixedCode = prev.fixedCode
		// A library prototype declares the same shared function. It cannot
		// turn a bundled definition into a separate one in each caller.
		if !body && prev.libraryHeader != "" {
			d.libraryHeader = prev.libraryHeader
			d.inlineOnly = prev.inlineOnly
		}
		if d.unspecified && !prev.unspecified {
			d.copyParameters(prev)
		}
		if d.incomplete && !prev.incomplete {
			d.length, d.dims, d.incomplete = prev.length, prev.dims, false
		}
	}
	if extern && p.actionPlan != nil && init != nil {
		p.fail(id, "block extern cannot have an initializer")
		return declaration{}, nil
	}
	switch {
	case d.function:
		if init != nil {
			p.fail(id, "function cannot have initializer")
		}
		return d, names
	case constant:
		if init == nil {
			if !extern && !prev.defined {
				if static && d.incomplete {
					p.fail(id, "incomplete static table")
					return declaration{}, nil
				}
				d.tentative = true
			}
			return d, nil
		}
		if prev.defined {
			p.fail(id, "duplicate definition of %q", id.Text)
			return declaration{}, nil
		}
		d.defined = true
		p.decls[key] = d
		d.length = p.defineTable(d, init, attribute)
		d.bindShape()
	default:
		if d.typ == Void && tag == "" {
			p.fail(id, "void object %q", id.Text)
			return declaration{}, nil
		}
		if init != nil {
			if prev.defined {
				p.fail(id, "duplicate definition of %q", id.Text)
				return declaration{}, nil
			}
			// The declarator is in scope in its initializer, including
			// addresses of its own members in static data.
			p.decls[id.Text] = d
			p.globalValue(&d, init)
			d.defined = true
		} else if !extern {
			d.tentative = true
		}
		if !d.pendingLayout() && !prev.defined && (!prev.tentative || prev.pendingLayout()) && (d.defined || d.tentative) {
			p.planObject(d)
		}
	}
	return d, nil
}

func (p *frontend) parameters(fn *declaration, op *parse.Operator) ([]Type, map[string]int) {
	fn.parameterInfo = &parameterInfo{}
	fn.variadic = op.Variadic
	if op.Variadic && len(op.Params) == 0 {
		p.extension(op.At, "C11 requires a parameter before ...")
	}
	names := map[string]int{}
	count := len(op.Params)
	var ordered []parameterDeclaration
	if len(op.Identifiers) > 0 {
		ordered = p.identifierDeclarations(op)
		count = len(ordered)
	}
	params := make([]Type, count)
	var base declaration
	var group *parse.Declaration
	for j := 0; j < count; j++ {
		k := j
		var param *parse.Declaration
		var item *parse.Declarator
		if ordered != nil {
			param, item, k = ordered[j].group, ordered[j].item, ordered[j].index
			fn.declarationOrder = append(fn.declarationOrder, k)
		} else {
			param = op.Params[j]
			if len(param.Declarators) == 1 {
				item = param.Declarators[0].Declarator
			}
		}
		if p.failed {
			return nil, nil
		}
		t := param.At
		if count > maxNamedParams {
			p.fail(t, "expected up to %d parameters", maxNamedParams)
			return nil, nil
		}
		if item == nil || len(param.Functions)+len(param.Attributes)+len(param.Alignments) > 0 || len(param.Storage) > 1 || len(param.Storage) == 1 && param.Storage[0].Text != "register" {
			p.fail(t, "expected parameter type")
			return nil, nil
		}

		// Both typeof operands and every array bound in a declarator
		// see preceding parameters, including bounds behind pointers.
		q := *p
		q.outerParams, q.paramDepth = p, len(p.scopes)
		q.params, q.signature = names, *fn
		q.signature.params = params
		q.actionPlan = nil
		q.prototype = true
		q.nextLocal = fn.entryLocals
		if group != param {
			base = q.resolveSpec(&param.Specifiers)
			group = param
		}
		if q.failed {
			p.failed = true
			return nil, nil
		}
		decl, id := p.composeType(base, item)
		if p.failed {
			return nil, nil
		}
		if decl.kind == cScalar && decl.saved.scalar == Void && len(op.Params) == 1 && id.Text == "" && !op.Variadic && len(param.Keywords) == 1 && param.Keywords[0].Text == "void" {
			return nil, nil
		}
		if id.Text != "" {
			if _, ok := names[id.Text]; ok {
				p.fail(id, "duplicate parameter %q", id.Text)
				return nil, nil
			}
		}
		spec := q.parameterType(fn, k, base, decl, id)
		if q.failed {
			p.failed = true
			return nil, nil
		}
		if id.Text != "" {
			// An enumerator in the bound can precede even the name of
			// the array parameter whose declarator contains it.
			if _, exists := p.scopes[len(p.scopes)-1][id.Text]; exists {
				p.fail(id, "conflicting declaration of parameter %q", id.Text)
				return nil, nil
			}
			names[id.Text] = k
		}
		arg := &formalType{lvalue: spec.objectSlot(), vaList: spec.vaList, register: len(param.Storage) != 0}
		fn.formals[k] = arg
		if a, ok := fn.arrays[k]; ok && a.rank > 1 {
			q.parameterRow(&a, arg)
			if q.failed {
				p.failed = true
				return nil, nil
			}
			fn.arrays[k] = a
		}
		fn.entryLocals = q.nextLocal
		if spec.stored != 0 {
			if fn.arrays[k].rank > 1 && spec.record.tag != "" || fn.arrays[k].nested != nil || spec.callback != nil || spec.layers != "" || spec.atomicTarget != 0 && spec.record.tag != "" || spec.record.tag == "" && spec.pointee == Void || p.fullParams[formal(fn.name, k)] {
				spec.typ = p.pointerType()
			} else {
				spec.typ = Byte
			}
		} else {
			if spec.typ == Void && spec.tag == "" || incompleteFields(spec.fields) {
				p.fail(t, "expected integer, aggregate or pointer parameter")
				return nil, nil
			}
			if spec.tag != "" {
				arg.record = spec.recordType()
				spec.typ = p.pointerType()
			}
		}

		params[k] = spec.typ
	}
	return params, names
}

func (p *frontend) function(d declaration, names map[string]int, depth int, inline bool, tree *parse.Stmt) {
	before := len(*p.errors)
	defer func() {
		p.params = nil
		p.signature = declaration{}
		p.reservations = nil
	}()
	// Hidden slots follow the named parameters, with the result last.
	if d.variadic || d.tag != "" {
		d.params = append(slices.Clone(d.params), p.pointerType())
		if d.variadic && d.tag != "" {
			d.params = append(d.params, p.pointerType())
		}
	}
	p.signature = d
	p.params = names
	p.nextRegion = 0
	p.nextLocal = 0
	if d.parameterInfo != nil {
		p.nextLocal = d.entryLocals
	}
	var entry checkedAction
	p.actionPlan = &entry
	p.parameterShapes()
	p.actionPlan = nil
	body := p.checkBody(tree)
	if len(*p.errors) != before {
		return
	}
	f := checkedFunction{signature: d, entry: entry, body: body, lines: bodyFiles(d.pos, tree.Lines), end: tree.End, nextLocal: p.nextLocal, depth: depth, inline: inline, reservations: p.reservations, parameterNames: make([]string, len(d.params))}
	for name, k := range names {
		f.parameterNames[k] = name
	}
	p.module.functions = append(p.module.functions, f)
}

func (p *lowerer) lowerFunction(f checkedFunction) {
	d, depth := f.signature, f.depth
	p.fn = &Func{Inline: f.inline, Internal: d.static, Name: d.name, File: d.pos.File, DefinitionLine: d.pos.Line, Ret: d.typ}
	p.signature, p.boolReturn, p.nextLocal, p.reservations = d, d.boolean, f.nextLocal, f.reservations
	p.lowerAction(f.entry)
	p.lowerStatement(f.body)
	if p.failed {
		return
	}
	p.fn.lineFiles = f.lines

	if end := f.end; end.File == d.pos.File {
		p.fn.EndLine = end.Line
	}
	p.patchLabels()
	// Falling off the end is valid when the caller discards the result.
	// Supply a typed zero for the return ABI (also the result of main).
	result := -1
	if d.typ != Void {
		result = p.value(d.typ, Inst{Op: OpConst, Line: f.end.Line})
	}
	p.emit(Inst{Op: OpRet, X: result, Line: f.end.Line})
	p.placeDispatch()
	p.fn.forwardTailReturns()
	if err := p.fn.trim(); err != nil {
		p.errors.report(d.pos, "%s", err)
		return
	}
	p.fn.maxDepth = depth
	if err := p.lowerRecursion(d, depth); err != nil {
		p.errors.report(d.pos, "%s", err)
		return
	}
	p.copyParameters(d, f.parameterNames)
	p.fn.RepairLifetimes()
	p.sizeReservations()
	p.program.Funcs = append(p.program.Funcs, *p.fn)
}

func (f *Func) SourceFile(line int) string {
	if file, ok := f.lineFiles[line]; ok {
		return file
	}
	return f.File
}
