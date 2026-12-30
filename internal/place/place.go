// Package place assigns whole-program objects to 8051 storage regions.
//
// Access costs are estimated instruction units per access: DATA=1, BIT=1,
// IDATA=2, and XDATA=6. These weights model the extra addressing work of
// upper indirect RAM and external RAM. The solver minimizes weighted accesses
// subject to region capacities. For up to ten objects it enumerates legal
// placements to find a global minimum. Larger inputs use deterministic
// access-per-byte ordering and greedy placement.
package place

import (
	"fmt"
	"sort"
)

const (
	dataStart    = 8
	dataMax      = 128
	bitByteStart = 0x20
	idataStart   = 128
	idataEnd     = 256
	xdataStart   = 0
	xdataEnd     = 256
	exactLimit   = 10
)

var spaceOrder = []Space{DATA, BIT, IDATA, XDATA}

var accessWeight = [...]int{
	DATA:  1,
	BIT:   1,
	IDATA: 2,
	XDATA: 6,
}

// Object describes a named storage object. Bit objects must be one-byte
// booleans. Fixed restricts placement to DATA, IDATA, XDATA, or BIT.
type Object struct {
	Name     string
	Size     int
	Accesses int
	Bit      bool
	Fixed    Space
}

// Location gives the region and byte or bit address assigned to an object.
type Location struct {
	Space   Space
	Address int
}

// Result contains object placements, weighted access cost, and exclusive end
// addresses. DirectEnd includes reserved bit-backing bytes. IndirectEnd and
// ExternalEnd are exclusive ends in their respective regions.
type Result struct {
	Locations   map[string]Location
	Cost        int
	DirectEnd   int
	IndirectEnd int
	ExternalEnd int
}

func Solve(objects []Object, direct int) (Result, error) {
	return SolveWithXDATA(objects, direct, xdataEnd)
}

// SolveWithXDATA limits both forced and inferred external allocations.
func SolveWithXDATA(objects []Object, direct, xdataEnd int) (Result, error) {
	return SolveWithBanks(objects, direct, xdataEnd, 1)
}

// SolveWithBanks reserves consecutive register banks below all DATA objects.
func SolveWithBanks(objects []Object, direct, xdataEnd, banks int) (Result, error) {
	start := banks * 8
	if banks < 1 || banks > 4 {
		return Result{}, fmt.Errorf("invalid register bank count %d", banks)
	}
	if direct < start || direct > dataMax {
		return Result{}, fmt.Errorf("DATA limit %d must be in %d..%d", direct, start, dataMax)
	}
	ordered := append([]Object(nil), objects...)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].Name < ordered[j].Name })
	seen := make(map[string]bool, len(ordered))
	remaining := map[Space]int{DATA: direct - start, IDATA: idataEnd - idataStart, XDATA: xdataEnd - xdataStart}
	for _, obj := range ordered {
		if obj.Name == "" {
			return Result{}, fmt.Errorf("object name is empty")
		}
		if seen[obj.Name] {
			return Result{}, fmt.Errorf("duplicate object %q", obj.Name)
		}
		seen[obj.Name] = true
		if obj.Size <= 0 {
			return Result{}, fmt.Errorf("object %q has invalid size %d", obj.Name, obj.Size)
		}
		if obj.Accesses < 0 {
			return Result{}, fmt.Errorf("object %q has negative access count", obj.Name)
		}
		if obj.Bit && obj.Size != 1 {
			return Result{}, fmt.Errorf("bit object %q must have size 1", obj.Name)
		}
		switch obj.Fixed {
		case Unspecified, DATA, IDATA, XDATA, BIT:
		default:
			return Result{}, fmt.Errorf("object %q has unknown fixed space %q", obj.Name, obj.Fixed)
		}
		if available, ok := remaining[obj.Fixed]; ok {
			if obj.Size > available {
				return Result{}, fmt.Errorf("required %s object %q needs %d bytes, only %d available", obj.Fixed, obj.Name, obj.Size, available)
			}
			remaining[obj.Fixed] -= obj.Size
		}
		if obj.Fixed == BIT && !obj.Bit {
			return Result{}, fmt.Errorf("fixed BIT object %q is not a one-byte boolean", obj.Name)
		}
	}
	var assignments []Space
	if len(ordered) <= exactLimit {
		assignments = solveExact(ordered, direct, xdataEnd, start)
	} else {
		assignments = solveGreedy(ordered, direct, xdataEnd, start)
	}
	if assignments == nil {
		return Result{}, fmt.Errorf("objects do not fit DATA, IDATA, XDATA, or BIT capacities")
	}
	return materializeLimit(ordered, assignments, direct, start, xdataEnd)
}

func solveExact(objects []Object, direct, xdataEnd, start int) []Space {
	assignments := make([]Space, len(objects))
	bestCost := int(^uint(0) >> 1)
	var best []Space
	found := false
	// No remaining access can cost less than one unit.
	remaining := make([]int, len(objects)+1)
	for i := len(objects) - 1; i >= 0; i-- {
		remaining[i] = remaining[i+1] + objects[i].Accesses
	}
	var visit func(index, usedData, usedIDATA, usedXDATA, usedBits, cost int)
	visit = func(index, usedData, usedIDATA, usedXDATA, usedBits, cost int) {
		if usedData > dataCapacity(direct, usedBits) || usedIDATA > idataEnd-idataStart || usedXDATA > xdataEnd-xdataStart || usedBits > bitCapacity(direct) {
			return
		}
		if found && cost+remaining[index] >= bestCost {
			return
		}
		if index == len(objects) {
			if _, err := materializeLimit(objects, assignments, direct, start, xdataEnd); err != nil {
				return
			}
			if !found || cost < bestCost {
				bestCost = cost
				best = append(make([]Space, 0, len(assignments)), assignments...)
				found = true
			}
			return
		}
		obj := objects[index]
		spaces := spacesFor(obj)
		for _, space := range spaces {
			assignments[index] = space
			nextData, nextIDATA, nextXDATA, nextBits := usedData, usedIDATA, usedXDATA, usedBits
			switch space {
			case DATA:
				nextData += obj.Size
			case IDATA:
				nextIDATA += obj.Size
			case XDATA:
				nextXDATA += obj.Size
			case BIT:
				nextBits++
			}
			visit(index+1, nextData, nextIDATA, nextXDATA, nextBits, cost+obj.Accesses*accessWeight[space])
		}
	}
	visit(0, start-dataStart, 0, 0, 0, 0)
	if !found {
		return nil
	}
	return best
}

func spacesFor(obj Object) []Space {
	if obj.Fixed != Unspecified {
		return []Space{obj.Fixed}
	}
	spaces := []Space{DATA}
	if obj.Bit {
		spaces = append(spaces, BIT)
	}
	spaces = append(spaces, IDATA, XDATA)
	return spaces
}

func bitCapacity(direct int) int {
	if direct <= bitByteStart {
		return 0
	}
	capacity := (direct - bitByteStart) * 8
	if capacity > 128 {
		return 128
	}
	return capacity
}

func dataCapacity(direct, bits int) int {
	capacity := direct - dataStart
	reserved := (bits + 7) / 8
	availableBacking := direct - bitByteStart
	if availableBacking < 0 {
		availableBacking = 0
	}
	if reserved > availableBacking {
		reserved = availableBacking
	}
	return capacity - reserved
}

func solveGreedy(objects []Object, direct, xdataEnd, start int) []Space {
	assignments := make([]Space, len(objects))
	usedData, usedIDATA, usedXDATA, usedBits := start-dataStart, 0, 0, 0
	for i, obj := range objects {
		if obj.Fixed == Unspecified {
			continue
		}
		assignments[i] = obj.Fixed
		switch obj.Fixed {
		case DATA:
			usedData += obj.Size
		case IDATA:
			usedIDATA += obj.Size
		case XDATA:
			usedXDATA += obj.Size
		case BIT:
			usedBits++
		}
	}
	if usedData > dataCapacity(direct, usedBits) || usedIDATA > idataEnd-idataStart || usedXDATA > xdataEnd-xdataStart || usedBits > bitCapacity(direct) {
		return nil
	}
	presetBit := make(map[int]bool)
	dataDemand := usedData
	optionalBits := make([]int, 0)
	for i, obj := range objects {
		if obj.Fixed != Unspecified {
			continue
		}
		dataDemand += obj.Size
		if obj.Bit {
			optionalBits = append(optionalBits, i)
		}
	}
	sort.Slice(optionalBits, func(i, j int) bool {
		a, b := objects[optionalBits[i]], objects[optionalBits[j]]
		if a.Accesses != b.Accesses {
			return a.Accesses < b.Accesses
		}
		return a.Name < b.Name
	})
	for dataDemand > dataCapacity(direct, usedBits) && len(optionalBits) > 0 && usedBits < bitCapacity(direct) {
		index := optionalBits[0]
		optionalBits = optionalBits[1:]
		presetBit[index] = true
		dataDemand--
		usedBits++
		if usedBits > bitCapacity(direct) {
			return nil
		}
	}
	indices := make([]int, 0, len(objects))
	for i, obj := range objects {
		if presetBit[i] {
			assignments[i] = BIT
		} else if obj.Fixed == Unspecified {
			indices = append(indices, i)
		}
	}
	sort.Slice(indices, func(i, j int) bool {
		a, b := objects[indices[i]], objects[indices[j]]
		// Keep the most expensive-to-displace accesses in scarce lower RAM.
		left := int64(a.Accesses) * int64(max(b.Size, 1))
		right := int64(b.Accesses) * int64(max(a.Size, 1))
		if left != right {
			return left > right
		}
		return a.Name < b.Name
	})
	for _, index := range indices {
		obj := objects[index]
		spaces := spacesFor(obj)
		sort.SliceStable(spaces, func(i, j int) bool {
			left := obj.Accesses * accessWeight[spaces[i]]
			right := obj.Accesses * accessWeight[spaces[j]]
			if left != right {
				return left < right
			}
			return spaceIndex(spaces[i]) < spaceIndex(spaces[j])
		})
		placed := false
		for _, space := range spaces {
			nextData, nextIDATA, nextXDATA, nextBits := usedData, usedIDATA, usedXDATA, usedBits
			switch space {
			case DATA:
				nextData += obj.Size
			case IDATA:
				nextIDATA += obj.Size
			case XDATA:
				nextXDATA += obj.Size
			case BIT:
				nextBits++
			}
			if nextData > dataCapacity(direct, nextBits) || nextIDATA > idataEnd-idataStart || nextXDATA > xdataEnd-xdataStart || nextBits > bitCapacity(direct) {
				continue
			}
			assignments[index] = space
			usedData, usedIDATA, usedXDATA, usedBits = nextData, nextIDATA, nextXDATA, nextBits
			placed = true
			break
		}
		if !placed {
			return nil
		}
	}
	return assignments
}

func spaceIndex(space Space) int {
	for i, candidate := range spaceOrder {
		if space == candidate {
			return i
		}
	}
	return len(spaceOrder)
}

func materialize(objects []Object, assignments []Space, direct, start int) (Result, error) {
	return materializeLimit(objects, assignments, direct, start, xdataEnd)
}
func materializeLimit(objects []Object, assignments []Space, direct, start, xdataEnd int) (Result, error) {
	result := Result{Locations: make(map[string]Location, len(objects)), DirectEnd: start, IndirectEnd: idataStart, ExternalEnd: xdataStart}
	bitCount := 0
	for i, obj := range objects {
		space := assignments[i]
		if space == Unspecified {
			return Result{}, fmt.Errorf("internal placement error for %q", obj.Name)
		}
		result.Cost += obj.Accesses * accessWeight[space]
		if space == BIT {
			bitCount++
		}
	}
	bitBytes := (bitCount + 7) / 8
	bitAddress, err := packDirect(objects, assignments, bitBytes, direct, &result)
	if err != nil {
		return Result{}, err
	}
	idataAddress, xdataAddress := idataStart, xdataStart
	for i, obj := range objects {
		space := assignments[i]
		switch space {
		case DATA:
			continue
		case IDATA:
			if idataAddress+obj.Size > idataEnd {
				return Result{}, fmt.Errorf("internal IDATA allocation overflow")
			}
			result.Locations[obj.Name] = Location{Space: space, Address: idataAddress}
			idataAddress += obj.Size
			result.IndirectEnd = idataAddress
		case XDATA:
			if xdataAddress+obj.Size > xdataEnd {
				return Result{}, fmt.Errorf("internal XDATA allocation overflow")
			}
			result.Locations[obj.Name] = Location{Space: space, Address: xdataAddress}
			xdataAddress += obj.Size
			result.ExternalEnd = xdataAddress
		case BIT:
			result.Locations[obj.Name] = Location{Space: space, Address: bitAddress}
			bitAddress++
		default:
			return Result{}, fmt.Errorf("internal invalid space %q", space)
		}
	}
	if result.DirectEnd > direct {
		return Result{}, fmt.Errorf("internal direct allocation overflow")
	}
	return result, nil
}

// packDirect places whole objects on either side of the bit backing bytes.
// A subset-sum search finds how much can fit before the reserved interval.
// It may slide the interval inside 0x20..0x2f to avoid splitting an object.
func packDirect(objects []Object, spaces []Space, bitBytes, limit int, r *Result) (int, error) {
	start := r.DirectEnd
	if bitBytes == 0 {
		for i, o := range objects {
			if spaces[i] != DATA {
				continue
			}
			r.Locations[o.Name] = Location{DATA, r.DirectEnd}
			r.DirectEnd += o.Size
		}
		if r.DirectEnd > limit {
			return 0, fmt.Errorf("DATA capacity exceeded")
		}
		return 0, nil
	}
	maxLeft := min(limit, 0x30) - bitBytes - start
	if maxLeft < bitByteStart-start {
		return 0, fmt.Errorf("insufficient bit backing bytes")
	}
	// Each positive entry stores one plus the final object index.
	last := make([]int, maxLeft+1)
	last[0] = -1
	total := 0
	for i, o := range objects {
		if spaces[i] != DATA {
			continue
		}
		total += o.Size
		for n := maxLeft; n >= o.Size; n-- {
			if last[n] == 0 && last[n-o.Size] != 0 {
				last[n] = i + 1
			}
		}
	}
	n := maxLeft
	for last[n] == 0 {
		n--
	}
	bitBase := max(bitByteStart, start+n)
	r.DirectEnd = bitBase + bitBytes + total - n
	if r.DirectEnd > limit {
		return 0, fmt.Errorf("no contiguous DATA layout around bit backing bytes")
	}
	left := make([]bool, len(objects))
	for n > 0 {
		i := last[n] - 1
		left[i] = true
		n -= objects[i].Size
	}
	low, high := start, bitBase+bitBytes
	for i, o := range objects {
		if spaces[i] != DATA {
			continue
		}
		if left[i] {
			r.Locations[o.Name] = Location{DATA, low}
			low += o.Size
		} else {
			r.Locations[o.Name] = Location{DATA, high}
			high += o.Size
		}
	}
	return (bitBase - bitByteStart) * 8, nil
}

// RepackDATA keeps the chosen spaces and the direct memory bound. Put a
// preferred aggregate first and leave dedicated register slots out of the
// ordinary packing problem. The caller verifies ownership of those slots.
func (r Result) RepackDATA(objects []Object, banks int, slots map[string]int, first string) (Result, bool) {
	if banks < 1 || banks > 4 {
		return Result{}, false
	}
	ordered := make([]Object, 0, len(objects))
	var reserved [32]bool
	for _, o := range objects {
		if addr, ok := slots[o.Name]; ok {
			if r.Locations[o.Name].Space != DATA || o.Size != 1 || addr < 8 || addr >= banks*8 || reserved[addr] {
				return Result{}, false
			}
			reserved[addr] = true
			continue
		}
		ordered = append(ordered, o)
	}
	if len(ordered)+len(slots) != len(objects) {
		return Result{}, false
	}
	sort.Slice(ordered, func(i, j int) bool {
		a, b := ordered[i].Name, ordered[j].Name
		if a == first || b == first {
			return a == first && b != first
		}
		return a < b
	})
	spaces := make([]Space, len(ordered))
	for i, o := range ordered {
		spaces[i] = r.Locations[o.Name].Space
	}
	out, err := materializeLimit(ordered, spaces, r.DirectEnd, banks*8, r.ExternalEnd)
	if err != nil || first != "" && out.Locations[first] != (Location{DATA, banks * 8}) {
		return Result{}, false
	}
	for name, addr := range slots {
		out.Locations[name] = Location{DATA, addr}
	}
	out.Cost = r.Cost
	return out, true
}
