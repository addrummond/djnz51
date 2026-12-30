package probe

import "testing"

func TestProbeSerial(t *testing.T) {
	for _, id := range []string{`USB\VID_1366&PID_1024\000123`, `USB\VID_1366&PID_0105\000123`} {
		if sn, ok := probeSerial(id); !ok || sn != "000123" {
			t.Errorf("%q: got %q, %v", id, sn, ok)
		}
	}
	for _, id := range []string{
		`USB\VID_1366&PID_1024&MI_00\000123`,
		`USB\VID_2E8A&PID_1024\000123`,
		`USB\VID_1366&PID_0001\000123`,
		`USB\VID_1366&PID_1024\`,
		`USB\VID_1366&PID_1024\6&abcd&0&0002`,
	} {
		if _, ok := probeSerial(id); ok {
			t.Errorf("accepted %q", id)
		}
	}
}
