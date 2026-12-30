// Package ihex reads and writes sparse Intel HEX images.
package ihex

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
)

const recordData byte = 0x00
const recordEOF byte = 0x01
const recordSegment byte = 0x02
const recordLinear byte = 0x04

// Image maps each programmed address to its byte value.
type Image map[uint32]byte

// Range is an inclusive interval of occupied or permitted addresses.
type Range struct {
	Start uint32
	End   uint32
}

// Parse parses Intel HEX data records and extended address records.
// It rejects malformed records, unsupported record types, duplicate addresses,
// missing EOF records, and any data after EOF.
func Parse(input []byte) (Image, error) {
	image := make(Image)
	var base uint32
	eofSeen := false
	lines := bytes.Split(input, []byte("\n"))
	for lineIndex, raw := range lines {
		lineNumber := lineIndex + 1
		line := strings.TrimSpace(string(raw))
		if line == "" {
			continue
		}
		if eofSeen {
			return nil, fmt.Errorf("line %d: record after EOF", lineNumber)
		}
		if len(line) < 11 || line[0] != ':' {
			return nil, fmt.Errorf("line %d: malformed Intel HEX record", lineNumber)
		}
		if (len(line)-1)%2 != 0 {
			return nil, fmt.Errorf("line %d: odd number of hexadecimal digits", lineNumber)
		}
		record := make([]byte, (len(line)-1)/2)
		if _, err := hex.Decode(record, []byte(line[1:])); err != nil {
			return nil, fmt.Errorf("line %d: invalid hexadecimal data: %w", lineNumber, err)
		}
		count := int(record[0])
		if len(record) != count+5 {
			return nil, fmt.Errorf("line %d: byte count is %d but record contains %d data bytes", lineNumber, count, len(record)-5)
		}
		var checksum byte
		for _, b := range record {
			checksum += b
		}
		if checksum != 0 {
			return nil, fmt.Errorf("line %d: checksum mismatch", lineNumber)
		}
		offset := uint32(record[1])<<8 | uint32(record[2])
		kind := record[3]
		data := record[4 : 4+count]
		switch kind {
		case recordData:
			if count == 0 {
				return nil, fmt.Errorf("line %d: empty data record", lineNumber)
			}
			if uint64(base)+uint64(offset)+uint64(count)-1 > uint64(^uint32(0)) {
				return nil, fmt.Errorf("line %d: address overflow", lineNumber)
			}
			for i, b := range data {
				address := base + offset + uint32(i)
				if _, exists := image[address]; exists {
					return nil, fmt.Errorf("line %d: duplicate data at address 0x%X", lineNumber, address)
				}
				image[address] = b
			}
		case recordEOF:
			if count != 0 || offset != 0 {
				return nil, fmt.Errorf("line %d: malformed EOF record", lineNumber)
			}
			eofSeen = true
		case recordSegment:
			if count != 2 || offset != 0 {
				return nil, fmt.Errorf("line %d: malformed extended segment address record", lineNumber)
			}
			base = (uint32(data[0])<<8 | uint32(data[1])) << 4
		case recordLinear:
			if count != 2 || offset != 0 {
				return nil, fmt.Errorf("line %d: malformed extended linear address record", lineNumber)
			}
			base = (uint32(data[0])<<8 | uint32(data[1])) << 16
		default:
			return nil, fmt.Errorf("line %d: unsupported record type 0x%02X", lineNumber, kind)
		}
	}
	if !eofSeen {
		return nil, fmt.Errorf("missing EOF record")
	}
	return image, nil
}

// Encode emits a deterministic Intel HEX representation of the image. Data
// records contain at most 16 bytes and never cross a 64 KiB address boundary.
func (image Image) Encode() ([]byte, error) {
	addresses := make([]uint32, 0, len(image))
	for address := range image {
		addresses = append(addresses, address)
	}
	sort.Slice(addresses, func(i, j int) bool { return addresses[i] < addresses[j] })
	var out strings.Builder
	var upper uint32
	haveUpper := false
	for index := 0; index < len(addresses); {
		address := addresses[index]
		nextUpper := address >> 16
		if !haveUpper || nextUpper != upper {
			data := []byte{byte(nextUpper >> 8), byte(nextUpper)}
			out.WriteString(formatRecord(0, recordLinear, data))
			upper, haveUpper = nextUpper, true
		}
		offset := uint16(address)
		data := make([]byte, 0, 16)
		for index < len(addresses) && len(data) < 16 {
			candidate := addresses[index]
			if candidate>>16 != upper || uint16(candidate) != offset+uint16(len(data)) {
				break
			}
			data = append(data, image[candidate])
			index++
		}
		out.WriteString(formatRecord(offset, recordData, data))
	}
	out.WriteString(formatRecord(0, recordEOF, nil))
	return []byte(out.String()), nil
}

func formatRecord(address uint16, kind byte, data []byte) string {
	record := make([]byte, 0, len(data)+5)
	record = append(record, byte(len(data)), byte(address>>8), byte(address), kind)
	record = append(record, data...)
	var sum byte
	for _, b := range record {
		sum += b
	}
	record = append(record, -sum)
	return ":" + strings.ToUpper(hex.EncodeToString(record)) + "\n"
}

// Ranges returns sorted, coalesced inclusive intervals of occupied addresses.
func (image Image) Ranges() []Range {
	addresses := make([]uint32, 0, len(image))
	for address := range image {
		addresses = append(addresses, address)
	}
	sort.Slice(addresses, func(i, j int) bool { return addresses[i] < addresses[j] })
	ranges := make([]Range, 0)
	for _, address := range addresses {
		if n := len(ranges); n > 0 && ranges[n-1].End != ^uint32(0) && address == ranges[n-1].End+1 {
			ranges[n-1].End = address
			continue
		}
		ranges = append(ranges, Range{Start: address, End: address})
	}
	return ranges
}

// Validate verifies that every occupied address is inside an allowed interval.
func (image Image) Validate(allowed []Range) error {
	for _, r := range allowed {
		if r.Start > r.End {
			return fmt.Errorf("invalid allowed range 0x%X..0x%X", r.Start, r.End)
		}
	}
	for _, occupied := range image.Ranges() {
		covered := false
		for _, permitted := range allowed {
			if occupied.Start >= permitted.Start && occupied.End <= permitted.End {
				covered = true
				break
			}
		}
		if !covered {
			return fmt.Errorf("occupied range 0x%X..0x%X is outside allowed ranges", occupied.Start, occupied.End)
		}
	}
	return nil
}
