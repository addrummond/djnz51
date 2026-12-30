package main

import (
	"bufio"
	"encoding/hex"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// Extract candidate patterns only. The listing does not establish liveness
// or exclude branches into the middle of a sequence.
func windows(r io.Reader) ([]string, error) {
	type item struct {
		code string
		reg  int
	}
	var recent []item
	var result []string
	seen := map[string]bool{}
	next := 0
	scan := bufio.NewScanner(r)
	for scan.Scan() {
		line := scan.Text()
		fields := strings.SplitN(line, "  ", 4)
		if len(fields) != 4 {
			return nil, fmt.Errorf("invalid listing row %q", line)
		}
		addr, err := strconv.ParseUint(fields[0], 16, 16)
		if err != nil {
			return nil, err
		}
		data, err := hex.DecodeString(strings.ReplaceAll(fields[1], " ", ""))
		if err != nil || len(data) == 0 {
			return nil, fmt.Errorf("invalid bytes in %q", line)
		}
		if int(addr) != next {
			recent = nil
		}
		next = int(addr) + len(data)
		if strings.HasPrefix(fields[3], "DB ") || strings.HasPrefix(fields[3], "INLINE ") {
			recent = nil
			continue
		}
		reg := -1
		switch data[0] & 0xf8 {
		case 0x08, 0x18, 0x28, 0x38, 0x48, 0x58, 0x68, 0x78, 0x98, 0xc8, 0xe8, 0xf8:
			reg = int(data[0] & 7)
			data[0] &= 0xf8
		default:
			switch data[0] {
			case 0x04, 0x14, 0xf4, 0x23, 0x03, 0xc4, 0x33, 0x13, 0xc3, 0xd3, 0xb3, 0xe4, 0x24, 0x34, 0x94, 0x54, 0x44, 0x64, 0x74:
			case 0x25, 0x35, 0x95:
				if len(data) != 2 || data[1] != 0xe0 {
					recent = nil
					continue
				}
			default:
				recent = nil
				continue
			}
		}
		if len(recent) == 6 {
			recent = recent[1:]
		}
		recent = append(recent, item{string(data), reg})
		code := ""
		for i := len(recent) - 1; i >= 0; i-- {
			x := recent[i]
			if x.reg >= 0 {
				if reg >= 0 && x.reg != reg {
					break
				}
				reg = x.reg
			}
			code = x.code + code
			if i < len(recent)-1 && reg >= 0 && !seen[code] {
				result = append(result, code)
				seen[code] = true
			}
		}
	}
	return result, scan.Err()
}
