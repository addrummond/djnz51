package mcs51

import "fmt"

func (buf *instructionBuffer) extraEncoding(n node, addr int, ok bool) ([]byte, error) {
	info := instructions[n.op]
	if n.label == "" && len(n.args) > 0 {
		reg := n.args[0]
		if reg >= 0 && reg <= 7 && len(n.args) == 1 {
			if info.form == registerForm {
				return append(buf[:0], info.bits+byte(reg)), nil
			}
			if n.op == opMOVAR {
				return append(buf[:0], 0xe8+byte(reg)), nil
			}
			if n.op == opMOVRA {
				return append(buf[:0], 0xf8+byte(reg)), nil
			}
		}
		if len(n.args) == 2 {
			addr := n.args[1]
			if n.op == opMOVDR {
				reg, addr = addr, reg
			}
			if reg >= 0 && reg <= 7 && addr >= 0 && addr <= 255 {
				if n.op == opMOVRD {
					return append(buf[:0], 0xa8+byte(reg), byte(addr)), nil
				}
				if n.op == opMOVDR {
					return append(buf[:0], 0x88+byte(reg), byte(addr)), nil
				}
			}
		}
	}
	if n.op == opMOVDPTR {
		if n.label == "" && len(n.args) == 1 && n.args[0] >= 0 && n.args[0] <= 0xffff {
			addr := n.args[0]
			return append(buf[:0], 0x90, byte(addr>>8), byte(addr)), nil
		}

		if !ok || len(n.args) != 0 {
			return nil, fmt.Errorf("line %d: MOVDPTR requires a label", n.line)
		}
		return append(buf[:0], 0x90, byte(addr>>8), byte(addr)), nil
	}
	if info.form == implied && len(n.args) == 0 && n.label == "" {
		return append(buf[:0], info.bits), nil
	}
	if info.form == byteForm && len(n.args) == 1 && n.label == "" && n.args[0] >= 0 && n.args[0] <= 255 {
		if n.op == opDB {
			return append(buf[:0], byte(n.args[0])), nil
		}
		return append(buf[:0], info.bits, byte(n.args[0])), nil
	}
	return nil, fmt.Errorf("line %d: invalid operands for %s", n.line, n.op)
}
