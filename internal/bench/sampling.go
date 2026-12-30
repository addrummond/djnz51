package bench

import "github.com/addrummond/djnz51/internal/sim"

const (
	samplingMax byte = 4 + iota
	samplingHigh
	samplingMid
	samplingLow
	samplingCountHigh
	samplingCountLow
	samplingStatus
	samplingState
	samplingExit
)

const (
	samplingRead = 16
	seedLow      = 20
	seedMid      = 21
	seedHigh     = 22
	seedNearWrap = 23
	seedCount    = 24
)

type samplingCommands []sim.Command

func (list *samplingCommands) command(op, payload byte) {
	*list = append(*list, sim.Command{Command: op, Sample: payload})
}

func (list *samplingCommands) reading(value uint16) {
	list.command(samplingRead+byte(value/256), byte(value))
}

func (list *samplingCommands) snapshot() {
	for op := samplingMax; op <= samplingExit; op++ {
		list.command(op, 0)
	}
}

func (list samplingCommands) batch() batch {
	var oracle samplingOracle
	want := make([]byte, 0, len(list))
	for _, cmd := range list {
		want = append(want, oracle.step(cmd))
	}
	return batch{[]sim.Command(append(list, sim.Command{Command: sim.Finish})), want}
}

func samplingBatches() []batch {
	var thresholds, carries, count samplingCommands

	thresholds.snapshot()
	for _, reading := range []uint16{0, 399, 400, 982, 401, 512, 321, 981, 980, 982, 319, 320, 1023} {
		thresholds.reading(reading)
		thresholds.snapshot()
	}

	carries.reading(401)
	for _, seed := range []struct {
		high, mid, low byte
		reading        uint16
	}{{1, 9, 250, 321}, {6, 255, 250, 981}, {255, 255, 252, 321}} {
		carries.command(seedHigh, seed.high)
		carries.command(seedMid, seed.mid)
		carries.command(seedLow, seed.low)
		carries.reading(seed.reading)
		carries.snapshot()
	}

	count.reading(401)
	count.command(seedCount, 255)
	count.reading(321)
	count.snapshot()
	count.command(seedNearWrap, 254)
	for _, reading := range []uint16{400, 982, 320, 401, 981} {
		count.reading(reading)
		count.snapshot()
	}
	count.command(sim.Reset, 0)
	count.snapshot()
	count.reading(321)
	count.snapshot()

	return []batch{thresholds.batch(), carries.batch(), count.batch()}
}

type samplingOracle struct {
	total        uint32
	count        uint16
	max          byte
	status, exit byte
	active       bool
}

func (s *samplingOracle) step(cmd sim.Command) byte {
	x := cmd.Sample
	switch cmd.Command {
	case sim.Reset:
		*s = samplingOracle{}
	case samplingMax:
		return s.max
	case samplingHigh:
		return byte(s.total >> 16)
	case samplingMid:
		return byte(s.total >> 8)
	case samplingLow:
		return byte(s.total)
	case samplingCountHigh:
		return byte(s.count >> 8)
	case samplingCountLow:
		return byte(s.count)
	case samplingStatus:
		return s.status
	case samplingState:
		if s.active {
			return 1
		}
	case samplingExit:
		return s.exit
	case samplingRead, samplingRead + 1, samplingRead + 2, samplingRead + 3:
		return s.measure(uint16(cmd.Command-samplingRead)*256 + uint16(x))
	case seedHigh:
		s.total = (s.total & 0x00ffff) | uint32(x)<<16
	case seedMid:
		s.total = (s.total & 0xff00ff) | uint32(x)<<8
	case seedLow:
		s.total = (s.total & 0xffff00) | uint32(x)
	case seedNearWrap:
		s.count = 0xff00 | uint16(x)
	case seedCount:
		s.count = uint16(x)
	default:
		panic("invalid sampling vector command")
	}
	return 0
}

func (s *samplingOracle) measure(reading uint16) byte {
	if reading > 981 {
		return 3
	}
	if !s.active {
		if reading <= 400 {
			s.exit = 1
			return 0
		}
		s.active = true
	} else if reading <= 320 {
		s.exit = 3
		return 2
	}
	s.count++
	if s.count == 0 {
		s.status = 1
		return 1
	}
	scaled := byte(reading / 8)
	s.max = max(s.max, scaled)
	s.total = (s.total + uint32(scaled)) & 0xffffff
	s.exit = 7
	return s.status
}
