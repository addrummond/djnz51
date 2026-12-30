package place

import (
	"math"
	"testing"
)

func TestEmptyPlacement(t *testing.T) {
	result, err := Solve(nil, 8)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Locations) != 0 || result.Cost != 0 || result.DirectEnd != 8 || result.IndirectEnd != 128 || result.ExternalEnd != 0 {
		t.Fatalf("unexpected empty result: %#v", result)
	}
}

func TestPrefersDATAAndKeepsHotObjectsThere(t *testing.T) {
	result, err := Solve([]Object{
		{Name: "cold", Size: 1, Accesses: 2},
		{Name: "hot", Size: 1, Accesses: 100},
	}, 9)
	if err != nil {
		t.Fatal(err)
	}
	if result.Locations["hot"].Space != DATA || result.Locations["cold"].Space != IDATA {
		t.Fatalf("hot data was not kept in scarce DATA: %#v", result.Locations)
	}
	if result.Cost != 104 {
		t.Fatalf("cost = %d, want 104", result.Cost)
	}
}

func TestBitPackingRelievesDirectPressure(t *testing.T) {
	objects := make([]Object, 0, 27)
	for i := 0; i < 8; i++ {
		objects = append(objects, Object{Name: name("bool", i), Size: 1, Accesses: 10, Bit: true})
	}
	objects = append(objects, Object{Name: "payload", Size: 19, Accesses: 100})
	result, err := Solve(objects, 34)
	if err != nil {
		t.Fatal(err)
	}
	bitCount, dataCount := 0, 0
	for _, location := range result.Locations {
		switch location.Space {
		case BIT:
			bitCount++
		case DATA:
			dataCount++
		}
	}
	if bitCount != 2 || dataCount != 7 || result.Locations["payload"].Space != DATA {
		t.Fatalf("placement did not pack booleans: %#v", result.Locations)
	}
	if result.DirectEnd > 34 {
		t.Fatalf("direct end %d exceeds limit", result.DirectEnd)
	}
}

func TestDataAvoidsBitBackingBytes(t *testing.T) {
	result, err := Solve([]Object{
		{Name: "a", Size: 23, Accesses: 1},
		{Name: "b", Size: 1, Accesses: 1, Bit: true, Fixed: BIT},
	}, 34)
	if err != nil {
		t.Fatal(err)
	}
	bit := result.Locations["b"]
	data := result.Locations["a"]
	if bit.Address != 0 || data.Address+23 > 34 {
		t.Fatalf("unexpected placement: %#v", result.Locations)
	}
	for address := data.Address; address < data.Address+23; address++ {
		if address == 32 {
			t.Fatalf("DATA object overlaps bit backing at 0x20")
		}
	}
}

func TestFixedRegionsAndCapacities(t *testing.T) {
	result, err := Solve([]Object{
		{Name: "d", Size: 2, Fixed: DATA},
		{Name: "i", Size: 128, Fixed: IDATA},
		{Name: "x", Size: 256, Fixed: XDATA},
	}, 16)
	if err != nil {
		t.Fatal(err)
	}
	if result.Locations["d"].Address != 8 || result.Locations["i"].Address != 128 || result.Locations["x"].Address != 0 {
		t.Fatalf("unexpected fixed placements: %#v", result.Locations)
	}
	if result.IndirectEnd != 256 || result.ExternalEnd != 256 || result.DirectEnd != 10 {
		t.Fatalf("unexpected exclusive ends: %#v", result)
	}
	for _, objects := range [][]Object{
		{{Name: "i", Size: 129, Fixed: IDATA}},
		{{Name: "x", Size: 257, Fixed: XDATA}},
		{{Name: "d", Size: 2, Fixed: DATA}},
		{{Name: "b", Size: 1, Bit: true, Fixed: BIT}},
	} {
		direct := 9
		if objects[0].Name == "b" {
			direct = 32
		}
		if _, err := Solve(objects, direct); err == nil {
			t.Errorf("expected capacity error for %#v", objects)
		}
	}
}

func TestDeterministicOrderingAndNoOverlap(t *testing.T) {
	objects := []Object{
		{Name: "z", Size: 2, Accesses: 4},
		{Name: "a", Size: 1, Accesses: 10},
		{Name: "m", Size: 1, Bit: true},
	}
	first, err := Solve(objects, 34)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Solve([]Object{objects[2], objects[0], objects[1]}, 34)
	if err != nil {
		t.Fatal(err)
	}
	if first.Cost != second.Cost || first.DirectEnd != second.DirectEnd {
		t.Fatalf("input order changed result: %#v vs %#v", first, second)
	}
	for name, location := range first.Locations {
		if second.Locations[name] != location {
			t.Fatalf("input order changed %s placement: %#v vs %#v", name, location, second.Locations[name])
		}
	}
}

func TestInvalidInputs(t *testing.T) {
	for _, test := range []struct {
		objects []Object
		direct  int
	}{
		{nil, 7},
		{nil, 129},
		{[]Object{{Name: "x", Size: 0}}, 32},
		{[]Object{{Name: "x", Size: 1}, {Name: "x", Size: 1}}, 32},
		{[]Object{{Name: "x", Size: 2, Bit: true}}, 34},
		{[]Object{{Name: "x", Size: 1, Fixed: BIT}}, 34},
		{[]Object{{Name: "x", Size: 1, Fixed: Space(255)}}, 34},
	} {
		if _, err := Solve(test.objects, test.direct); err == nil {
			t.Errorf("Solve(%#v,%d) succeeded", test.objects, test.direct)
		}
	}
}

func name(prefix string, i int) string {
	const digits = "0123456789"
	if i < 10 {
		return prefix + digits[i:i+1]
	}
	return prefix + string(rune('a'+i-10))
}

// oracleCost enumerates all legal assignments independently for a tiny fixture.
func oracleCost(objects []Object, direct int) int {
	best := math.MaxInt
	current := make([]Space, len(objects))
	var visit func(int)
	visit = func(index int) {
		if index == len(objects) {
			data, idata, xdata, bits, cost := 0, 0, 0, 0, 0
			for i, obj := range objects {
				space := current[i]
				cost += obj.Accesses * accessWeight[space]
				switch space {
				case DATA:
					data += obj.Size
				case IDATA:
					idata += obj.Size
				case XDATA:
					xdata += obj.Size
				case BIT:
					bits++
				}
			}
			if bits > bitCapacity(direct) || data > dataCapacity(direct, bits) || idata > 128 || xdata > 256 {
				return
			}
			if cost < best {
				best = cost
			}
			return
		}
		obj := objects[index]
		spaces := spacesFor(obj)
		for _, space := range spaces {
			current[index] = space
			visit(index + 1)
		}
	}
	visit(0)
	return best
}

func TestExactSolverMatchesTinyExhaustiveOracle(t *testing.T) {
	cases := [][]Object{
		{
			{Name: "a", Size: 2, Accesses: 9},
			{Name: "b", Size: 1, Accesses: 3, Bit: true},
			{Name: "c", Size: 3, Accesses: 1},
		},
		{
			{Name: "a", Size: 1, Accesses: 8, Bit: true, Fixed: BIT},
			{Name: "b", Size: 2, Accesses: 7},
			{Name: "c", Size: 1, Accesses: 2},
			{Name: "d", Size: 1, Accesses: 5, Fixed: IDATA},
		},
	}
	for _, objects := range cases {
		result, err := Solve(objects, 34)
		if err != nil {
			t.Fatal(err)
		}
		if want := oracleCost(objects, 34); result.Cost != want {
			t.Errorf("cost = %d, exhaustive oracle = %d", result.Cost, want)
		}
	}
}

func TestGreedyHeuristicLossAgainstTinyOracle(t *testing.T) {
	objects := []Object{
		{Name: "a", Size: 1, Accesses: 20, Bit: true},
		{Name: "b", Size: 2, Accesses: 9},
		{Name: "c", Size: 1, Accesses: 12},
		{Name: "d", Size: 3, Accesses: 6},
		{Name: "e", Size: 1, Accesses: 2, Bit: true},
		{Name: "f", Size: 2, Accesses: 4},
		{Name: "g", Size: 1, Accesses: 11},
		{Name: "h", Size: 2, Accesses: 8},
		{Name: "i", Size: 1, Accesses: 1},
		{Name: "j", Size: 1, Accesses: 3},
		{Name: "k", Size: 1, Accesses: 5},
	}
	greedy := solveGreedy(objects, 17, xdataEnd, dataStart)
	if greedy == nil {
		t.Fatal("greedy placement failed")
	}
	result, err := materialize(objects, greedy, 17, dataStart)
	if err != nil {
		t.Fatal(err)
	}
	optimal := oracleCost(objects, 17)
	loss := result.Cost - optimal
	if loss < 0 {
		t.Fatalf("heuristic cost %d beat oracle %d", result.Cost, optimal)
	}
	t.Logf("greedy cost %d, tiny exhaustive optimum %d, heuristic loss %d", result.Cost, optimal, loss)
}

func TestGreedyPlansBitPackingUnderPressure(t *testing.T) {
	objects := make([]Object, 135)
	for i := range objects {
		objects[i] = Object{Name: name("b", i), Size: 1, Accesses: 1, Bit: true}
	}
	result, err := Solve(objects, 128)
	if err != nil {
		t.Fatal(err)
	}
	bits, data := 0, 0
	for _, location := range result.Locations {
		switch location.Space {
		case BIT:
			bits++
		case DATA:
			data++
		}
	}
	if bits < 18 || data > 117 || bits+data != len(objects) {
		t.Fatalf("did not plan enough bit packing: bits=%d data=%d ends=%#v", bits, data, result)
	}
}

func TestPartitionAroundBitBacking(t *testing.T) {
	// A 30-byte object cannot fit below 0x20, but can precede a flag at 0x26.
	r, e := Solve([]Object{{Name: "row", Size: 30, Fixed: DATA}, {Name: "flag", Size: 1, Bit: true, Fixed: BIT}}, 39)
	if e != nil || r.DirectEnd != 39 || r.Locations["flag"].Address != 48 {
		t.Fatalf("sliding backing: %+v %v", r, e)
	}
	// The larger object belongs above the bit bytes, leaving room for the smaller one.
	r, e = Solve([]Object{{Name: "large", Size: 70, Fixed: DATA}, {Name: "small", Size: 24, Fixed: DATA}, {Name: "flag", Size: 1, Bit: true, Fixed: BIT}}, 103)
	if e != nil || r.Locations["small"].Address != 8 || r.Locations["large"].Address != 33 {
		t.Fatalf("split DATA: %+v %v", r, e)
	}
}

func TestGreedyCanMissACombination(t *testing.T) {
	// Four free bytes. The densest object occupies three, leaving no room
	// for either two-byte object. Together the smaller pair is more valuable.
	objects := []Object{{Name: "a", Size: 3, Accesses: 5}, {Name: "b", Size: 2, Accesses: 3}, {Name: "c", Size: 2, Accesses: 3}}
	for j := range 8 {
		objects = append(objects, Object{Name: name("reserved", j), Size: 1, Fixed: IDATA})
	}
	best := oracleCost(objects, 12)
	got, err := Solve(objects, 12)
	if err != nil || best != 16 || got.Cost < best || got.Cost > best+1 {
		t.Fatalf("greedy=%+v exact=%d err=%v", got, best, err)
	}
	t.Logf("greedy cost %d, exhaustive optimum %d, loss %d", got.Cost, best, got.Cost-best)
}

func TestRepackDATA(t *testing.T) {
	objects := []Object{
		{Name: "counter", Size: 1, Fixed: DATA},
		{Name: "a", Size: 1, Fixed: DATA},
		{Name: "bytes", Size: 8, Fixed: DATA},
		{Name: "state", Size: 1, Bit: true, Fixed: BIT},
		{Name: "external", Size: 4, Fixed: XDATA},
	}
	r, err := SolveWithBanks(objects, 40, 4, 2)
	if err != nil {
		t.Fatal(err)
	}
	slots := map[string]int{"counter": 13}
	alt, ok := r.RepackDATA(objects, 2, slots, "bytes")
	if !ok || alt.DirectEnd > r.DirectEnd || alt.Locations["bytes"].Address != 16 || alt.Locations["counter"].Address != 13 || alt.Locations["external"] != r.Locations["external"] || alt.Locations["state"].Space != BIT {
		t.Fatal(alt)
	}
	if _, ok := r.RepackDATA(objects, 2, slots, "external"); ok {
		t.Fatal("moved fixed XDATA")
	}
	if _, ok := r.RepackDATA(objects, 2, map[string]int{"counter": 1}, "bytes"); ok {
		t.Fatal("reserved foreground register")
	}
}
