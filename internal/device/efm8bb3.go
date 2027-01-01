// EFM8BB3 Reference Manual, rev. 0.7, chapters 3–23.
// https://www.silabs.com/documents/public/reference-manuals/efm8bb3-rm.pdf
package device

import (
	"slices"
	"sync"
)

var bb3Registers []Register
var bb3Once sync.Once

// BB3Registers adds the BB3 field and reset data to each page alias.
// Keep descriptions out of the simulator, which only needs the bank map.
func BB3Registers() []Register {
	bb3Once.Do(func() {
		bb3Registers = slices.Clone(LB1.Registers)
		fields := bb3Fields()
		for i := range bb3Registers {
			r := &bb3Registers[i]
			info := fields[r.Name]
			r.Reset, r.Known, r.Fields = info.reset, info.known, info.fields
		}
	})
	return bb3Registers
}

// BB3Words maps the low byte of each word binding to its C name.
var BB3Words = map[string]string{
	"ADC0ASAL": "ADC0ASA", "ADC0GTL": "ADC0GT", "ADC0L": "ADC0", "ADC0LTL": "ADC0LT",
	"DPL": "DP", "PCA0L": "PCA0",
	"PCA0CPL0": "PCA0CP0", "PCA0CPL1": "PCA0CP1", "PCA0CPL2": "PCA0CP2",
	"PCA0CPL3": "PCA0CP3", "PCA0CPL4": "PCA0CP4", "PCA0CPL5": "PCA0CP5",
	"TMR2L": "TMR2", "TMR2RLL": "TMR2RL", "TMR3L": "TMR3", "TMR3RLL": "TMR3RL",
	"TMR4L": "TMR4", "TMR4RLL": "TMR4RL", "TMR5L": "TMR5", "TMR5RLL": "TMR5RL",
}

type registerFields struct {
	reset, known byte
	fields       []Field
}

func bb3Fields() map[string]registerFields {
	return map[string]registerFields{
		"ACC": {0x00, 0xff, []Field{
			{"ACC", 0xff, "RW", nil},
		}},
		"ADC0ASAH": {0x00, 0xff, []Field{
			{"STADDRH", 0x0f, "RW", nil},
		}},
		"ADC0ASAL": {0x00, 0xff, []Field{
			{"STADDRL", 0xfe, "RW", nil},
			{"ENDIAN", 0x01, "RW", []Value{{"BIG_ENDIAN", 0}, {"LITTLE_ENDIAN", 1}}},
		}},
		"ADC0ASCF": {0x00, 0xff, []Field{
			{"ASEN", 0x80, "RW", []Value{{"HALT_SCAN", 0}, {"START_SCAN", 1}}},
			{"STEN", 0x40, "RW", []Value{{"MULTIPLE_TRIGGERS", 0}, {"SINGLE_TRIGGER", 1}}},
			{"ASACT", 0x20, "R", []Value{{"NOT_ACTIVE", 0}, {"ACTIVE", 1}}},
			{"NASCH", 0x03, "RW", []Value{{"ONE", 0}, {"TWO", 1}, {"THREE", 2}, {"FOUR", 3}}},
		}},
		"ADC0ASCT": {0x00, 0xff, []Field{
			{"ASCNT", 0x3f, "RW", nil},
		}},
		"ADC0CF0": {0xf8, 0xff, []Field{
			{"ADSC", 0xf8, "RW", nil},
			{"ADCLKSEL", 0x04, "RW", []Value{{"SYSCLK", 0}, {"HFOSC0", 1}}},
		}},
		"ADC0CF1": {0x9e, 0xff, []Field{
			{"ADTK", 0x3f, "RW", nil},
		}},
		"ADC0CF2": {0x7f, 0xff, []Field{
			{"GNDSL", 0x80, "RW", []Value{{"GND_PIN", 0}, {"AGND_PIN", 1}}},
			{"REFSL", 0x60, "RW", []Value{{"VREF_PIN", 0}, {"VDD_PIN", 1}, {"INTERNAL_LDO", 2}, {"INTERNAL_VREF", 3}}},
			{"ADPWR", 0x1f, "RW", nil},
		}},
		"ADC0CN0": {0x00, 0xff, []Field{
			{"ADEN", 0x80, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"IPOEN", 0x40, "RW", []Value{{"ALWAYS_ON", 0}, {"POWER_DOWN", 1}}},
			{"ADINT", 0x20, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"ADBUSY", 0x10, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"ADWINT", 0x08, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"ADGN", 0x06, "RW", []Value{{"GAIN_1", 0}, {"GAIN_0P75", 1}, {"GAIN_0P5", 2}, {"GAIN_0P25", 3}}},
			{"TEMPE", 0x01, "RW", []Value{{"TEMP_DISABLED", 0}, {"TEMP_ENABLED", 1}}},
		}},
		"ADC0CN1": {0x40, 0xff, []Field{
			{"ADBITS", 0xc0, "RW", []Value{{"10_BIT", 0}, {"12_BIT", 1}}},
			{"ADSJST", 0x38, "RW", []Value{{"RIGHT_NO_SHIFT", 0}, {"RIGHT_SHIFT_1", 1}, {"RIGHT_SHIFT_2", 2}, {"RIGHT_SHIFT_3", 3}}},
			{"ADRPT", 0x07, "RW", []Value{{"ACC_1", 0}, {"ACC_4", 1}, {"ACC_8", 2}, {"ACC_16", 3}, {"ACC_32", 4}}},
		}},
		"ADC0CN2": {0x00, 0xff, []Field{
			{"PACEN", 0x80, "RW", []Value{{"PAC_DISABLED", 0}, {"PAC_ENABLED", 1}}},
			{"ADCM", 0x0f, "RW", []Value{{"ADBUSY", 0}, {"TIMER0", 1}, {"TIMER2", 2}, {"TIMER3", 3}, {"CNVSTR", 4}, {"CEX5", 5}, {"TIMER4", 6}, {"TIMER5", 7}, {"CLU0", 8}, {"CLU1", 9}, {"CLU2", 10}, {"CLU3", 11}}},
		}},
		"ADC0GTH": {0xff, 0xff, []Field{
			{"ADC0GTH", 0xff, "RW", nil},
		}},
		"ADC0GTL": {0xff, 0xff, []Field{
			{"ADC0GTL", 0xff, "RW", nil},
		}},
		"ADC0H": {0x00, 0xff, []Field{
			{"ADC0H", 0xff, "RW", nil},
		}},
		"ADC0L": {0x00, 0xff, []Field{
			{"ADC0L", 0xff, "RW", nil},
		}},
		"ADC0LTH": {0x00, 0xff, []Field{
			{"ADC0LTH", 0xff, "RW", nil},
		}},
		"ADC0LTL": {0x00, 0xff, []Field{
			{"ADC0LTL", 0xff, "RW", nil},
		}},
		"ADC0MX": {0x1f, 0xff, []Field{
			{"ADC0MX", 0x1f, "RW", []Value{{"ADC0P0", 0}, {"ADC0P1", 1}, {"ADC0P2", 2}, {"ADC0P3", 3}, {"ADC0P4", 4}, {"ADC0P5", 5}, {"ADC0P6", 6}, {"ADC0P7", 7}, {"ADC0P8", 8}, {"ADC0P9", 9}, {"ADC0P10", 10}, {"ADC0P11", 11}, {"ADC0P12", 12}, {"ADC0P13", 13}, {"ADC0P14", 14}, {"ADC0P15", 15}, {"ADC0P16", 16}, {"ADC0P17", 17}, {"ADC0P18", 18}, {"ADC0P19", 19}, {"TEMP", 20}, {"LDO_OUT", 21}, {"VDD", 22}, {"GND", 23}, {"NONE", 31}}},
		}},
		"B": {0x00, 0xff, []Field{
			{"B", 0xff, "RW", nil},
		}},
		"CKCON0": {0x00, 0xff, []Field{
			{"T3MH", 0x80, "RW", []Value{{"EXTERNAL_CLOCK", 0}, {"SYSCLK", 1}}},
			{"T3ML", 0x40, "RW", []Value{{"EXTERNAL_CLOCK", 0}, {"SYSCLK", 1}}},
			{"T2MH", 0x20, "RW", []Value{{"EXTERNAL_CLOCK", 0}, {"SYSCLK", 1}}},
			{"T2ML", 0x10, "RW", []Value{{"EXTERNAL_CLOCK", 0}, {"SYSCLK", 1}}},
			{"T1M", 0x08, "RW", []Value{{"PRESCALE", 0}, {"SYSCLK", 1}}},
			{"T0M", 0x04, "RW", []Value{{"PRESCALE", 0}, {"SYSCLK", 1}}},
			{"SCA", 0x03, "RW", []Value{{"SYSCLK_DIV_12", 0}, {"SYSCLK_DIV_4", 1}, {"SYSCLK_DIV_48", 2}, {"EXTOSC_DIV_8", 3}}},
		}},
		"CKCON1": {0x00, 0xff, []Field{
			{"T5MH", 0x08, "RW", []Value{{"EXTERNAL_CLOCK", 0}, {"SYSCLK", 1}}},
			{"T5ML", 0x04, "RW", []Value{{"EXTERNAL_CLOCK", 0}, {"SYSCLK", 1}}},
			{"T4MH", 0x02, "RW", []Value{{"EXTERNAL_CLOCK", 0}, {"SYSCLK", 1}}},
			{"T4ML", 0x01, "RW", []Value{{"EXTERNAL_CLOCK", 0}, {"SYSCLK", 1}}},
		}},
		"CLEN0": {0x00, 0xff, []Field{
			{"C3EN", 0x08, "RW", []Value{{"DISABLE", 0}, {"ENABLE", 1}}},
			{"C2EN", 0x04, "RW", []Value{{"DISABLE", 0}, {"ENABLE", 1}}},
			{"C1EN", 0x02, "RW", []Value{{"DISABLE", 0}, {"ENABLE", 1}}},
			{"C0EN", 0x01, "RW", []Value{{"DISABLE", 0}, {"ENABLE", 1}}},
		}},
		"CLIE0": {0x00, 0xff, []Field{
			{"C3RIE", 0x80, "RW", []Value{{"DISABLE", 0}, {"ENABLE", 1}}},
			{"C3FIE", 0x40, "RW", []Value{{"DISABLE", 0}, {"ENABLE", 1}}},
			{"C2RIE", 0x20, "RW", []Value{{"DISABLE", 0}, {"ENABLE", 1}}},
			{"C2FIE", 0x10, "RW", []Value{{"DISABLE", 0}, {"ENABLE", 1}}},
			{"C1RIE", 0x08, "RW", []Value{{"DISABLE", 0}, {"ENABLE", 1}}},
			{"C1FIE", 0x04, "RW", []Value{{"DISABLE", 0}, {"ENABLE", 1}}},
			{"C0RIE", 0x02, "RW", []Value{{"DISABLE", 0}, {"ENABLE", 1}}},
			{"C0FIE", 0x01, "RW", []Value{{"DISABLE", 0}, {"ENABLE", 1}}},
		}},
		"CLIF0": {0x00, 0xff, []Field{
			{"C3RIF", 0x80, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"C3FIF", 0x40, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"C2RIF", 0x20, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"C2FIF", 0x10, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"C1RIF", 0x08, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"C1FIF", 0x04, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"C0RIF", 0x02, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"C0FIF", 0x01, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
		}},
		"CLKSEL": {0xb0, 0xff, []Field{
			{"DIVRDY", 0x80, "R", []Value{{"NOT_READY", 0}, {"READY", 1}}},
			{"CLKDIV", 0x70, "RW", []Value{{"SYSCLK_DIV_1", 0}, {"SYSCLK_DIV_2", 1}, {"SYSCLK_DIV_4", 2}, {"SYSCLK_DIV_8", 3}, {"SYSCLK_DIV_16", 4}, {"SYSCLK_DIV_32", 5}, {"SYSCLK_DIV_64", 6}, {"SYSCLK_DIV_128", 7}}},
			{"CLKSL", 0x07, "RW", []Value{{"HFOSC0", 0}, {"EXTOSC", 1}, {"LFOSC", 2}, {"HFOSC1", 3}, {"HFOSC0_DIV_1P5", 4}, {"HFOSC1_DIV_1P5", 7}}},
		}},
		"CLOUT0": {0x00, 0xff, []Field{
			{"C3OUT", 0x08, "R", nil},
			{"C2OUT", 0x04, "R", nil},
			{"C1OUT", 0x02, "R", nil},
			{"C0OUT", 0x01, "R", nil},
		}},
		"CLU0CF": {0x00, 0xff, []Field{
			{"OUTSEL", 0x80, "RW", []Value{{"D_FF", 0}, {"LUT", 1}}},
			{"OEN", 0x40, "RW", []Value{{"DISABLE", 0}, {"ENABLE", 1}}},
			{"RST", 0x08, "RW", []Value{{"RESET", 1}}},
			{"CLKINV", 0x04, "RW", []Value{{"NORMAL", 0}, {"INVERT", 1}}},
			{"CLKSEL", 0x03, "RW", []Value{{"CARRY_IN", 0}, {"MXA_INPUT", 1}, {"SYSCLK", 2}}},
		}},
		"CLU0FN": {0x00, 0xff, []Field{
			{"FNSEL", 0xff, "RW", nil},
		}},
		"CLU0MX": {0x00, 0xff, []Field{
			{"MXA", 0xf0, "RW", []Value{{"CLU0A0", 0}, {"CLU0A1", 1}, {"CLU0A2", 2}, {"CLU0A3", 3}, {"CLU0A4", 4}, {"CLU0A5", 5}, {"CLU0A6", 6}, {"CLU0A7", 7}, {"CLU0A8", 8}, {"CLU0A9", 9}, {"CLU0A10", 10}, {"CLU0A11", 11}, {"CLU0A12", 12}, {"CLU0A13", 13}, {"CLU0A14", 14}, {"CLU0A15", 15}}},
			{"MXB", 0x0f, "RW", []Value{{"CLU0B0", 0}, {"CLU0B1", 1}, {"CLU0B2", 2}, {"CLU0B3", 3}, {"CLU0B4", 4}, {"CLU0B5", 5}, {"CLU0B6", 6}, {"CLU0B7", 7}, {"CLU0B8", 8}, {"CLU0B9", 9}, {"CLU0B10", 10}, {"CLU0B11", 11}, {"CLU0B12", 12}, {"CLU0B13", 13}, {"CLU0B14", 14}, {"CLU0B15", 15}}},
		}},
		"CLU1CF": {0x00, 0xff, []Field{
			{"OUTSEL", 0x80, "RW", []Value{{"D_FF", 0}, {"LUT", 1}}},
			{"OEN", 0x40, "RW", []Value{{"DISABLE", 0}, {"ENABLE", 1}}},
			{"RST", 0x08, "RW", []Value{{"RESET", 1}}},
			{"CLKINV", 0x04, "RW", []Value{{"NORMAL", 0}, {"INVERT", 1}}},
			{"CLKSEL", 0x03, "RW", []Value{{"CARRY_IN", 0}, {"MXA_INPUT", 1}, {"SYSCLK", 2}}},
		}},
		"CLU1FN": {0x00, 0xff, []Field{
			{"FNSEL", 0xff, "RW", nil},
		}},
		"CLU1MX": {0x00, 0xff, []Field{
			{"MXA", 0xf0, "RW", []Value{{"CLU1A0", 0}, {"CLU1A1", 1}, {"CLU1A2", 2}, {"CLU1A3", 3}, {"CLU1A4", 4}, {"CLU1A5", 5}, {"CLU1A6", 6}, {"CLU1A7", 7}, {"CLU1A8", 8}, {"CLU1A9", 9}, {"CLU1A10", 10}, {"CLU1A11", 11}, {"CLU1A12", 12}, {"CLU1A13", 13}, {"CLU1A14", 14}, {"CLU1A15", 15}}},
			{"MXB", 0x0f, "RW", []Value{{"CLU1B0", 0}, {"CLU1B1", 1}, {"CLU1B2", 2}, {"CLU1B3", 3}, {"CLU1B4", 4}, {"CLU1B5", 5}, {"CLU1B6", 6}, {"CLU1B7", 7}, {"CLU1B8", 8}, {"CLU1B9", 9}, {"CLU1B10", 10}, {"CLU1B11", 11}, {"CLU1B12", 12}, {"CLU1B13", 13}, {"CLU1B14", 14}, {"CLU1B15", 15}}},
		}},
		"CLU2CF": {0x00, 0xff, []Field{
			{"OUTSEL", 0x80, "RW", []Value{{"D_FF", 0}, {"LUT", 1}}},
			{"OEN", 0x40, "RW", []Value{{"DISABLE", 0}, {"ENABLE", 1}}},
			{"RST", 0x08, "RW", []Value{{"RESET", 1}}},
			{"CLKINV", 0x04, "RW", []Value{{"NORMAL", 0}, {"INVERT", 1}}},
			{"CLKSEL", 0x03, "RW", []Value{{"CARRY_IN", 0}, {"MXA_INPUT", 1}, {"SYSCLK", 2}}},
		}},
		"CLU2FN": {0x00, 0xff, []Field{
			{"FNSEL", 0xff, "RW", nil},
		}},
		"CLU2MX": {0x00, 0xff, []Field{
			{"MXA", 0xf0, "RW", []Value{{"CLU2A0", 0}, {"CLU2A1", 1}, {"CLU2A2", 2}, {"CLU2A3", 3}, {"CLU2A4", 4}, {"CLU2A5", 5}, {"CLU2A6", 6}, {"CLU2A7", 7}, {"CLU2A8", 8}, {"CLU2A9", 9}, {"CLU2A10", 10}, {"CLU2A11", 11}, {"CLU2A12", 12}, {"CLU2A13", 13}, {"CLU2A14", 14}, {"CLU2A15", 15}}},
			{"MXB", 0x0f, "RW", []Value{{"CLU2B0", 0}, {"CLU2B1", 1}, {"CLU2B2", 2}, {"CLU2B3", 3}, {"CLU2B4", 4}, {"CLU2B5", 5}, {"CLU2B6", 6}, {"CLU2B7", 7}, {"CLU2B8", 8}, {"CLU2B9", 9}, {"CLU2B10", 10}, {"CLU2B11", 11}, {"CLU2B12", 12}, {"CLU2B13", 13}, {"CLU2B14", 14}, {"CLU2B15", 15}}},
		}},
		"CLU3CF": {0x00, 0xff, []Field{
			{"OUTSEL", 0x80, "RW", []Value{{"D_FF", 0}, {"LUT", 1}}},
			{"OEN", 0x40, "RW", []Value{{"DISABLE", 0}, {"ENABLE", 1}}},
			{"RST", 0x08, "RW", []Value{{"RESET", 1}}},
			{"CLKINV", 0x04, "RW", []Value{{"NORMAL", 0}, {"INVERT", 1}}},
			{"CLKSEL", 0x03, "RW", []Value{{"CARRY_IN", 0}, {"MXA_INPUT", 1}, {"SYSCLK", 2}}},
		}},
		"CLU3FN": {0x00, 0xff, []Field{
			{"FNSEL", 0xff, "RW", nil},
		}},
		"CLU3MX": {0x00, 0xff, []Field{
			{"MXA", 0xf0, "RW", []Value{{"CLU3A0", 0}, {"CLU3A1", 1}, {"CLU3A2", 2}, {"CLU3A3", 3}, {"CLU3A4", 4}, {"CLU3A5", 5}, {"CLU3A6", 6}, {"CLU3A7", 7}, {"CLU3A8", 8}, {"CLU3A9", 9}, {"CLU3A10", 10}, {"CLU3A11", 11}, {"CLU3A12", 12}, {"CLU3A13", 13}, {"CLU3A14", 14}, {"CLU3A15", 15}}},
			{"MXB", 0x0f, "RW", []Value{{"CLU3B0", 0}, {"CLU3B1", 1}, {"CLU3B2", 2}, {"CLU3B3", 3}, {"CLU3B4", 4}, {"CLU3B5", 5}, {"CLU3B6", 6}, {"CLU3B7", 7}, {"CLU3B8", 8}, {"CLU3B9", 9}, {"CLU3B10", 10}, {"CLU3B11", 11}, {"CLU3B12", 12}, {"CLU3B13", 13}, {"CLU3B14", 14}, {"CLU3B15", 15}}},
		}},
		"CMP0CN0": {0x00, 0xff, []Field{
			{"CPEN", 0x80, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"CPOUT", 0x40, "R", []Value{{"POS_LESS_THAN_NEG", 0}, {"POS_GREATER_THAN_NEG", 1}}},
			{"CPRIF", 0x20, "RW", []Value{{"NOT_SET", 0}, {"RISING_EDGE", 1}}},
			{"CPFIF", 0x10, "RW", []Value{{"NOT_SET", 0}, {"FALLING_EDGE", 1}}},
			{"CPHYP", 0x0c, "RW", []Value{{"DISABLED", 0}, {"ENABLED_MODE1", 1}, {"ENABLED_MODE2", 2}, {"ENABLED_MODE3", 3}}},
			{"CPHYN", 0x03, "RW", []Value{{"DISABLED", 0}, {"ENABLED_MODE1", 1}, {"ENABLED_MODE2", 2}, {"ENABLED_MODE3", 3}}},
		}},
		"CMP0CN1": {0x00, 0xff, []Field{
			{"CPINH", 0x80, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"DACLVL", 0x3f, "RW", nil},
		}},
		"CMP0MD": {0x02, 0xff, []Field{
			{"CPLOUT", 0x80, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"CPINV", 0x40, "RW", []Value{{"NORMAL", 0}, {"INVERT", 1}}},
			{"CPRIE", 0x20, "RW", []Value{{"RISE_INT_DISABLED", 0}, {"RISE_INT_ENABLED", 1}}},
			{"CPFIE", 0x10, "RW", []Value{{"FALL_INT_DISABLED", 0}, {"FALL_INT_ENABLED", 1}}},
			{"INSL", 0x0c, "RW", []Value{{"CMXP_CMXN", 0}, {"CMXP_GND", 1}, {"DAC_CMXN", 2}, {"CMXP_DAC", 3}}},
			{"CPMD", 0x03, "RW", []Value{{"MODE0", 0}, {"MODE1", 1}, {"MODE2", 2}, {"MODE3", 3}}},
		}},
		"CMP0MX": {0xff, 0xff, []Field{
			{"CMXN", 0xf0, "RW", []Value{{"CMP0N0", 0}, {"CMP0N1", 1}, {"CMP0N2", 2}, {"CMP0N3", 3}, {"CMP0N4", 4}, {"CMP0N5", 5}, {"CMP0N6", 6}, {"CMP0N7", 7}, {"CMP0N8", 8}, {"CMP0N9", 9}, {"CMP0N10", 10}, {"CMP0N11", 11}, {"CMP0N12", 12}, {"CMP0N15", 15}}},
			{"CMXP", 0x0f, "RW", []Value{{"CMP0P0", 0}, {"CMP0P1", 1}, {"CMP0P2", 2}, {"CMP0P3", 3}, {"CMP0P4", 4}, {"CMP0P5", 5}, {"CMP0P6", 6}, {"CMP0P7", 7}, {"CMP0P8", 8}, {"CMP0P9", 9}, {"CMP0P10", 10}, {"CMP0P11", 11}, {"CMP0P12", 12}, {"CMP0P15", 15}}},
		}},
		"CMP1CN0": {0x00, 0xff, []Field{
			{"CPEN", 0x80, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"CPOUT", 0x40, "R", []Value{{"POS_LESS_THAN_NEG", 0}, {"POS_GREATER_THAN_NEG", 1}}},
			{"CPRIF", 0x20, "RW", []Value{{"NOT_SET", 0}, {"RISING_EDGE", 1}}},
			{"CPFIF", 0x10, "RW", []Value{{"NOT_SET", 0}, {"FALLING_EDGE", 1}}},
			{"CPHYP", 0x0c, "RW", []Value{{"DISABLED", 0}, {"ENABLED_MODE1", 1}, {"ENABLED_MODE2", 2}, {"ENABLED_MODE3", 3}}},
			{"CPHYN", 0x03, "RW", []Value{{"DISABLED", 0}, {"ENABLED_MODE1", 1}, {"ENABLED_MODE2", 2}, {"ENABLED_MODE3", 3}}},
		}},
		"CMP1CN1": {0x00, 0xff, []Field{
			{"CPINH", 0x80, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"DACLVL", 0x3f, "RW", nil},
		}},
		"CMP1MD": {0x02, 0xff, []Field{
			{"CPLOUT", 0x80, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"CPINV", 0x40, "RW", []Value{{"NORMAL", 0}, {"INVERT", 1}}},
			{"CPRIE", 0x20, "RW", []Value{{"RISE_INT_DISABLED", 0}, {"RISE_INT_ENABLED", 1}}},
			{"CPFIE", 0x10, "RW", []Value{{"FALL_INT_DISABLED", 0}, {"FALL_INT_ENABLED", 1}}},
			{"INSL", 0x0c, "RW", []Value{{"CMXP_CMXN", 0}, {"CMXP_GND", 1}, {"DAC_CMXN", 2}, {"CMXP_DAC", 3}}},
			{"CPMD", 0x03, "RW", []Value{{"MODE0", 0}, {"MODE1", 1}, {"MODE2", 2}, {"MODE3", 3}}},
		}},
		"CMP1MX": {0xff, 0xff, []Field{
			{"CMXN", 0xf0, "RW", []Value{{"CMP1N0", 0}, {"CMP1N1", 1}, {"CMP1N2", 2}, {"CMP1N3", 3}, {"CMP1N4", 4}, {"CMP1N5", 5}, {"CMP1N6", 6}, {"CMP1N7", 7}, {"CMP1N8", 8}, {"CMP1N9", 9}, {"CMP1N10", 10}, {"CMP1N11", 11}, {"CMP1N12", 12}, {"CMP1N15", 15}}},
			{"CMXP", 0x0f, "RW", []Value{{"CMP1P0", 0}, {"CMP1P1", 1}, {"CMP1P2", 2}, {"CMP1P3", 3}, {"CMP1P4", 4}, {"CMP1P5", 5}, {"CMP1P6", 6}, {"CMP1P7", 7}, {"CMP1P8", 8}, {"CMP1P9", 9}, {"CMP1P10", 10}, {"CMP1P11", 11}, {"CMP1P12", 12}, {"CMP1P15", 15}}},
		}},
		"CRC0CN0": {0x10, 0xff, []Field{
			{"CRCINIT", 0x08, "W", []Value{{"DO_NOT_INIT", 0}, {"INIT", 1}}},
			{"CRCVAL", 0x04, "RW", []Value{{"SET_ZEROES", 0}, {"SET_ONES", 1}}},
			{"CRCPNT", 0x01, "RW", []Value{{"ACCESS_LOWER", 0}, {"ACCESS_UPPER", 1}}},
		}},
		"CRC0CN1": {0x40, 0xff, []Field{
			{"AUTOEN", 0x80, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"CRCDN", 0x40, "R", []Value{{"NOT_SET", 0}, {"SET", 1}}},
		}},
		"CRC0CNT": {0x00, 0xff, []Field{
			{"CRCCNT", 0xff, "RW", nil},
		}},
		"CRC0DAT": {0x00, 0xff, []Field{
			{"CRC0DAT", 0xff, "RW", nil},
		}},
		"CRC0FLIP": {0x00, 0xff, []Field{
			{"CRC0FLIP", 0xff, "RW", nil},
		}},
		"CRC0IN": {0x00, 0xff, []Field{
			{"CRC0IN", 0xff, "RW", nil},
		}},
		"CRC0ST": {0x00, 0xff, []Field{
			{"CRCST", 0xff, "RW", nil},
		}},
		"DAC0CF0": {0x00, 0xff, []Field{
			{"EN", 0x80, "RW", []Value{{"DISABLE", 0}, {"ENABLE", 1}}},
			{"RSTMD", 0x40, "RW", []Value{{"NORMAL", 0}, {"PERSIST", 1}}},
			{"LJST", 0x20, "RW", []Value{{"RIGHT_JUSTIFY", 0}, {"LEFT_JUSTIFY", 1}}},
			{"UPDATE", 0x07, "RW", []Value{{"SYSCLK", 0}, {"TIMER3", 1}, {"TIMER4", 2}, {"TIMER5", 3}, {"CLU0", 4}, {"CLU1", 5}, {"CLU2", 6}, {"CLU3", 7}}},
		}},
		"DAC0CF1": {0x01, 0xff, []Field{
			{"DRVGAIN", 0x03, "RW", []Value{{"GAIN_2P0", 0}, {"GAIN_2P4", 1}, {"GAIN_3P0", 2}}},
		}},
		"DAC0H": {0x00, 0xff, []Field{
			{"DAC0H", 0xff, "RW", nil},
		}},
		"DAC0L": {0x00, 0xff, []Field{
			{"DAC0L", 0xff, "RW", nil},
		}},
		"DAC1CF0": {0x00, 0xff, []Field{
			{"EN", 0x80, "RW", []Value{{"DISABLE", 0}, {"ENABLE", 1}}},
			{"RSTMD", 0x40, "RW", []Value{{"NORMAL", 0}, {"PERSIST", 1}}},
			{"LJST", 0x20, "RW", []Value{{"RIGHT_JUSTIFY", 0}, {"LEFT_JUSTIFY", 1}}},
			{"UPDATE", 0x07, "RW", []Value{{"SYSCLK", 0}, {"TIMER3", 1}, {"TIMER4", 2}, {"TIMER5", 3}, {"CLU0", 4}, {"CLU1", 5}, {"CLU2", 6}, {"CLU3", 7}}},
		}},
		"DAC1CF1": {0x01, 0xff, []Field{
			{"DRVGAIN", 0x03, "RW", []Value{{"GAIN_2P0", 0}, {"GAIN_2P4", 1}, {"GAIN_3P0", 2}}},
		}},
		"DAC1H": {0x00, 0xff, []Field{
			{"DAC1H", 0xff, "RW", nil},
		}},
		"DAC1L": {0x00, 0xff, []Field{
			{"DAC1L", 0xff, "RW", nil},
		}},
		"DAC2CF0": {0x00, 0xff, []Field{
			{"EN", 0x80, "RW", []Value{{"DISABLE", 0}, {"ENABLE", 1}}},
			{"RSTMD", 0x40, "RW", []Value{{"NORMAL", 0}, {"PERSIST", 1}}},
			{"LJST", 0x20, "RW", []Value{{"RIGHT_JUSTIFY", 0}, {"LEFT_JUSTIFY", 1}}},
			{"UPDATE", 0x07, "RW", []Value{{"SYSCLK", 0}, {"TIMER3", 1}, {"TIMER4", 2}, {"TIMER5", 3}, {"CLU0", 4}, {"CLU1", 5}, {"CLU2", 6}, {"CLU3", 7}}},
		}},
		"DAC2CF1": {0x01, 0xff, []Field{
			{"DRVGAIN", 0x03, "RW", []Value{{"GAIN_2P0", 0}, {"GAIN_2P4", 1}, {"GAIN_3P0", 2}}},
		}},
		"DAC2H": {0x00, 0xff, []Field{
			{"DAC2H", 0xff, "RW", nil},
		}},
		"DAC2L": {0x00, 0xff, []Field{
			{"DAC2L", 0xff, "RW", nil},
		}},
		"DAC3CF0": {0x00, 0xff, []Field{
			{"EN", 0x80, "RW", []Value{{"DISABLE", 0}, {"ENABLE", 1}}},
			{"RSTMD", 0x40, "RW", []Value{{"NORMAL", 0}, {"PERSIST", 1}}},
			{"LJST", 0x20, "RW", []Value{{"RIGHT_JUSTIFY", 0}, {"LEFT_JUSTIFY", 1}}},
			{"UPDATE", 0x07, "RW", []Value{{"SYSCLK", 0}, {"TIMER3", 1}, {"TIMER4", 2}, {"TIMER5", 3}, {"CLU0", 4}, {"CLU1", 5}, {"CLU2", 6}, {"CLU3", 7}}},
		}},
		"DAC3CF1": {0x01, 0xff, []Field{
			{"DRVGAIN", 0x03, "RW", []Value{{"GAIN_2P0", 0}, {"GAIN_2P4", 1}, {"GAIN_3P0", 2}}},
		}},
		"DAC3H": {0x00, 0xff, []Field{
			{"DAC3H", 0xff, "RW", nil},
		}},
		"DAC3L": {0x00, 0xff, []Field{
			{"DAC3L", 0xff, "RW", nil},
		}},
		"DACGCF0": {0x88, 0xff, []Field{
			{"D23REFSL", 0x80, "RW", []Value{{"VREF", 0}, {"VDD", 1}}},
			{"D3AMEN", 0x40, "RW", []Value{{"NORMAL", 0}, {"ALTERNATE", 1}}},
			{"D3SRC", 0x30, "RW", []Value{{"DAC3", 0}, {"DAC3_INVERT", 1}, {"DAC2", 2}, {"DAC2_INVERT", 3}}},
			{"D01REFSL", 0x08, "RW", []Value{{"VREF", 0}, {"VDD", 1}}},
			{"D1AMEN", 0x04, "RW", []Value{{"NORMAL", 0}, {"ALTERNATE", 1}}},
			{"D1SRC", 0x03, "RW", []Value{{"DAC1", 0}, {"DAC1_INVERT", 1}, {"DAC0", 2}, {"DAC0_INVERT", 3}}},
		}},
		"DACGCF1": {0x00, 0xff, []Field{
			{"D3UDIS", 0x08, "RW", []Value{{"ENABLE", 0}, {"DISABLE", 1}}},
			{"D2UDIS", 0x04, "RW", []Value{{"ENABLE", 0}, {"DISABLE", 1}}},
			{"D1UDIS", 0x02, "RW", []Value{{"ENABLE", 0}, {"DISABLE", 1}}},
			{"D0UDIS", 0x01, "RW", []Value{{"ENABLE", 0}, {"DISABLE", 1}}},
		}},
		"DACGCF2": {0x11, 0xff, []Field{
			{"D23REFGN", 0x30, "RW", []Value{{"ATTEN_2P0", 0}, {"ATTEN_2P4", 1}, {"ATTEN_3P0", 2}}},
			{"D01REFGN", 0x03, "RW", []Value{{"ATTEN_2P0", 0}, {"ATTEN_2P4", 1}, {"ATTEN_3P0", 2}}},
		}},
		"DERIVID": {0x00, 0x00, []Field{
			{"DERIVID", 0xff, "R", []Value{{"EFM8BB31F64G_QFN32", 1}, {"EFM8BB31F64G_QFP32", 2}, {"EFM8BB31F64G_QSOP24", 3}, {"EFM8BB31F64G_QFN24", 4}, {"EFM8BB31F32G_QFN32", 5}, {"EFM8BB31F32G_QFP32", 6}, {"EFM8BB31F32G_QSOP24", 7}, {"EFM8BB31F32G_QFN24", 8}, {"EFM8BB31F16G_QFN32", 9}, {"EFM8BB31F16G_QFP32", 10}, {"EFM8BB31F16G_QSOP24", 11}, {"EFM8BB31F16G_QFN24", 12}, {"EFM8BB31F64I_QFN32", 17}, {"EFM8BB31F64I_QFP32", 18}, {"EFM8BB31F64I_QSOP24", 19}, {"EFM8BB31F64I_QFN24", 20}, {"EFM8BB31F32I_QFN32", 21}, {"EFM8BB31F32I_QFP32", 22}, {"EFM8BB31F32I_QSOP24", 23}, {"EFM8BB31F32I_QFN24", 24}, {"EFM8BB31F16I_QFN32", 25}, {"EFM8BB31F16I_QFP32", 26}, {"EFM8BB31F16I_QSOP24", 27}, {"EFM8BB31F16I_QFN24", 28}, {"EFM8BB31F64A_QFN32", 33}, {"EFM8BB31F64A_QFP32", 34}, {"EFM8BB31F64A_QSOP24", 35}, {"EFM8BB31F64A_QFN24", 36}, {"EFM8BB31F32A_QFN32", 37}, {"EFM8BB31F32A_QFP32", 38}, {"EFM8BB31F32A_QSOP24", 39}, {"EFM8BB31F32A_QFN24", 40}, {"EFM8BB31F16A_QFN32", 41}, {"EFM8BB31F16A_QFP32", 42}, {"EFM8BB31F16A_QSOP24", 43}, {"EFM8BB31F16A_QFN24", 44}}},
		}},
		"DEVICEID": {0x34, 0xff, []Field{
			{"DEVICEID", 0xff, "R", nil},
		}},
		"DPH": {0x00, 0xff, []Field{
			{"DPH", 0xff, "RW", nil},
		}},
		"DPL": {0x00, 0xff, []Field{
			{"DPL", 0xff, "RW", nil},
		}},
		"EIE1": {0x00, 0xff, []Field{
			{"ET3", 0x80, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"ECP1", 0x40, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"ECP0", 0x20, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"EPCA0", 0x10, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"EADC0", 0x08, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"EWADC0", 0x04, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"EMAT", 0x02, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"ESMB0", 0x01, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
		}},
		"EIE2": {0x00, 0xff, []Field{
			{"CL0", 0x10, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"ET5", 0x08, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"ET4", 0x04, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"EI2C0", 0x02, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"ES1", 0x01, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
		}},
		"EIP1": {0x00, 0xff, []Field{
			{"PT3", 0x80, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"PCP1", 0x40, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"PCP0", 0x20, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"PPCA0", 0x10, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"PADC0", 0x08, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"PWADC0", 0x04, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"PMAT", 0x02, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"PSMB0", 0x01, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
		}},
		"EIP1H": {0x00, 0xff, []Field{
			{"PHT3", 0x80, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"PHCP1", 0x40, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"PHCP0", 0x20, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"PHPCA0", 0x10, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"PHADC0", 0x08, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"PHWADC0", 0x04, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"PHMAT", 0x02, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"PHSMB0", 0x01, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
		}},
		"EIP2": {0x00, 0xff, []Field{
			{"PCL0", 0x10, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"PT5", 0x08, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"PT4", 0x04, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"PI2C0", 0x02, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"PS1", 0x01, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
		}},
		"EIP2H": {0x00, 0xff, []Field{
			{"PHCL0", 0x10, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"PHT5", 0x08, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"PHT4", 0x04, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"PHI2C0", 0x02, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"PHS1", 0x01, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
		}},
		"EMI0CN": {0x00, 0xff, []Field{
			{"PGSEL", 0x0f, "RW", nil},
		}},
		"FLKEY": {0x00, 0xff, []Field{
			{"FLKEY", 0xff, "RW", []Value{{"LOCKED", 0}, {"FIRST", 1}, {"UNLOCKED", 2}, {"DISABLED", 3}, {"KEY1", 165}, {"KEY2", 241}}},
		}},
		"HFO0CAL": {0x00, 0x00, []Field{
			{"HFO0CAL", 0xff, "RW", nil},
		}},
		"HFO1CAL": {0x00, 0x80, []Field{
			{"HFO1CAL", 0x7f, "RW", nil},
		}},
		"HFOCN": {0x00, 0xff, []Field{
			{"HFO1EN", 0x80, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"HFO0EN", 0x08, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
		}},
		"I2C0ADM": {0xff, 0xff, []Field{
			{"FACS", 0x80, "RW", []Value{{"DONT_FORCE_STRETCH", 0}, {"FORCE_STRETCH", 1}}},
			{"SLVM", 0x7f, "RW", nil},
		}},
		"I2C0CN0": {0x05, 0xff, []Field{
			{"ADDRCHK", 0x40, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"PINDRV", 0x20, "RW", []Value{{"LOW_DRIVE", 0}, {"HIGH_DRIVE", 1}}},
			{"PINMD", 0x10, "RW", []Value{{"GPIO_MODE", 0}, {"I2C_MODE", 1}}},
			{"TIMEOUT", 0x08, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"PRELOAD", 0x04, "RW", []Value{{"ENABLED", 0}, {"DISABLED", 1}}},
			{"I2C0EN", 0x02, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"BUSY", 0x01, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
		}},
		"I2C0DIN": {0x00, 0x00, []Field{
			{"I2C0DIN", 0xff, "R", nil},
		}},
		"I2C0DOUT": {0x00, 0x00, []Field{
			{"I2C0DOUT", 0xff, "RW", nil},
		}},
		"I2C0FCN0": {0x00, 0xff, []Field{
			{"TFRQE", 0x80, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"TFLSH", 0x40, "RW", []Value{{"FLUSH", 1}}},
			{"TXTH", 0x30, "RW", []Value{{"ZERO", 0}, {"ONE", 1}}},
			{"RFRQE", 0x08, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"RFLSH", 0x04, "RW", []Value{{"FLUSH", 1}}},
			{"RXTH", 0x03, "RW", []Value{{"ZERO", 0}, {"ONE", 1}}},
		}},
		"I2C0FCN1": {0xc4, 0xff, []Field{
			{"TFRQ", 0x80, "R", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"TXNF", 0x40, "R", []Value{{"FULL", 0}, {"NOT_FULL", 1}}},
			{"RFRQ", 0x08, "R", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"RXE", 0x04, "R", []Value{{"NOT_EMPTY", 0}, {"EMPTY", 1}}},
		}},
		"I2C0FCT": {0x00, 0xff, []Field{
			{"TXCNT", 0x70, "R", nil},
			{"RXCNT", 0x07, "R", nil},
		}},
		"I2C0SLAD": {0x00, 0xff, []Field{
			{"I2C0SLAD", 0x7f, "RW", nil},
		}},
		"I2C0STAT": {0x00, 0xff, []Field{
			{"HSMODE", 0x80, "R", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"ACTIVE", 0x40, "R", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"I2C0INT", 0x20, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"NACK", 0x10, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"START", 0x08, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"STOP", 0x04, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"WR", 0x02, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"RD", 0x01, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
		}},
		"IE": {0x00, 0xff, []Field{
			{"EA", 0x80, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"ESPI0", 0x40, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"ET2", 0x20, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"ES0", 0x10, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"ET1", 0x08, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"EX1", 0x04, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"ET0", 0x02, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"EX0", 0x01, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
		}},
		"IP": {0x80, 0xff, []Field{
			{"PSPI0", 0x40, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"PT2", 0x20, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"PS0", 0x10, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"PT1", 0x08, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"PX1", 0x04, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"PT0", 0x02, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"PX0", 0x01, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
		}},
		"IPH": {0x80, 0xff, []Field{
			{"PHSPI0", 0x40, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"PHT2", 0x20, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"PHS0", 0x10, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"PHT1", 0x08, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"PHX1", 0x04, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"PHT0", 0x02, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"PHX0", 0x01, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
		}},
		"IT01CF": {0x01, 0xff, []Field{
			{"IN1PL", 0x80, "RW", []Value{{"ACTIVE_LOW", 0}, {"ACTIVE_HIGH", 1}}},
			{"IN1SL", 0x70, "RW", []Value{{"P0_0", 0}, {"P0_1", 1}, {"P0_2", 2}, {"P0_3", 3}, {"P0_4", 4}, {"P0_5", 5}, {"P0_6", 6}, {"P0_7", 7}}},
			{"IN0PL", 0x08, "RW", []Value{{"ACTIVE_LOW", 0}, {"ACTIVE_HIGH", 1}}},
			{"IN0SL", 0x07, "RW", []Value{{"P0_0", 0}, {"P0_1", 1}, {"P0_2", 2}, {"P0_3", 3}, {"P0_4", 4}, {"P0_5", 5}, {"P0_6", 6}, {"P0_7", 7}}},
		}},
		"LFO0CN": {0x43, 0xc3, []Field{
			{"OSCLEN", 0x80, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"OSCLRDY", 0x40, "R", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"OSCLF", 0x3c, "RW", nil},
			{"OSCLD", 0x03, "RW", []Value{{"DIVIDE_BY_8", 0}, {"DIVIDE_BY_4", 1}, {"DIVIDE_BY_2", 2}, {"DIVIDE_BY_1", 3}}},
		}},
		"P0": {0xff, 0xff, []Field{
			{"B7", 0x80, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"B6", 0x40, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"B5", 0x20, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"B4", 0x10, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"B3", 0x08, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"B2", 0x04, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"B1", 0x02, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"B0", 0x01, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
		}},
		"P0MASK": {0x00, 0xff, []Field{
			{"B7", 0x80, "RW", []Value{{"IGNORED", 0}, {"COMPARED", 1}}},
			{"B6", 0x40, "RW", []Value{{"IGNORED", 0}, {"COMPARED", 1}}},
			{"B5", 0x20, "RW", []Value{{"IGNORED", 0}, {"COMPARED", 1}}},
			{"B4", 0x10, "RW", []Value{{"IGNORED", 0}, {"COMPARED", 1}}},
			{"B3", 0x08, "RW", []Value{{"IGNORED", 0}, {"COMPARED", 1}}},
			{"B2", 0x04, "RW", []Value{{"IGNORED", 0}, {"COMPARED", 1}}},
			{"B1", 0x02, "RW", []Value{{"IGNORED", 0}, {"COMPARED", 1}}},
			{"B0", 0x01, "RW", []Value{{"IGNORED", 0}, {"COMPARED", 1}}},
		}},
		"P0MAT": {0xff, 0xff, []Field{
			{"B7", 0x80, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"B6", 0x40, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"B5", 0x20, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"B4", 0x10, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"B3", 0x08, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"B2", 0x04, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"B1", 0x02, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"B0", 0x01, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
		}},
		"P0MDIN": {0xff, 0xff, []Field{
			{"B7", 0x80, "RW", []Value{{"ANALOG", 0}, {"DIGITAL", 1}}},
			{"B6", 0x40, "RW", []Value{{"ANALOG", 0}, {"DIGITAL", 1}}},
			{"B5", 0x20, "RW", []Value{{"ANALOG", 0}, {"DIGITAL", 1}}},
			{"B4", 0x10, "RW", []Value{{"ANALOG", 0}, {"DIGITAL", 1}}},
			{"B3", 0x08, "RW", []Value{{"ANALOG", 0}, {"DIGITAL", 1}}},
			{"B2", 0x04, "RW", []Value{{"ANALOG", 0}, {"DIGITAL", 1}}},
			{"B1", 0x02, "RW", []Value{{"ANALOG", 0}, {"DIGITAL", 1}}},
			{"B0", 0x01, "RW", []Value{{"ANALOG", 0}, {"DIGITAL", 1}}},
		}},
		"P0MDOUT": {0x00, 0xff, []Field{
			{"B7", 0x80, "RW", []Value{{"OPEN_DRAIN", 0}, {"PUSH_PULL", 1}}},
			{"B6", 0x40, "RW", []Value{{"OPEN_DRAIN", 0}, {"PUSH_PULL", 1}}},
			{"B5", 0x20, "RW", []Value{{"OPEN_DRAIN", 0}, {"PUSH_PULL", 1}}},
			{"B4", 0x10, "RW", []Value{{"OPEN_DRAIN", 0}, {"PUSH_PULL", 1}}},
			{"B3", 0x08, "RW", []Value{{"OPEN_DRAIN", 0}, {"PUSH_PULL", 1}}},
			{"B2", 0x04, "RW", []Value{{"OPEN_DRAIN", 0}, {"PUSH_PULL", 1}}},
			{"B1", 0x02, "RW", []Value{{"OPEN_DRAIN", 0}, {"PUSH_PULL", 1}}},
			{"B0", 0x01, "RW", []Value{{"OPEN_DRAIN", 0}, {"PUSH_PULL", 1}}},
		}},
		"P0SKIP": {0x00, 0xff, []Field{
			{"B7", 0x80, "RW", []Value{{"NOT_SKIPPED", 0}, {"SKIPPED", 1}}},
			{"B6", 0x40, "RW", []Value{{"NOT_SKIPPED", 0}, {"SKIPPED", 1}}},
			{"B5", 0x20, "RW", []Value{{"NOT_SKIPPED", 0}, {"SKIPPED", 1}}},
			{"B4", 0x10, "RW", []Value{{"NOT_SKIPPED", 0}, {"SKIPPED", 1}}},
			{"B3", 0x08, "RW", []Value{{"NOT_SKIPPED", 0}, {"SKIPPED", 1}}},
			{"B2", 0x04, "RW", []Value{{"NOT_SKIPPED", 0}, {"SKIPPED", 1}}},
			{"B1", 0x02, "RW", []Value{{"NOT_SKIPPED", 0}, {"SKIPPED", 1}}},
			{"B0", 0x01, "RW", []Value{{"NOT_SKIPPED", 0}, {"SKIPPED", 1}}},
		}},
		"P1": {0xff, 0xff, []Field{
			{"B7", 0x80, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"B6", 0x40, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"B5", 0x20, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"B4", 0x10, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"B3", 0x08, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"B2", 0x04, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"B1", 0x02, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"B0", 0x01, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
		}},
		"P1MASK": {0x00, 0xff, []Field{
			{"B7", 0x80, "RW", []Value{{"IGNORED", 0}, {"COMPARED", 1}}},
			{"B6", 0x40, "RW", []Value{{"IGNORED", 0}, {"COMPARED", 1}}},
			{"B5", 0x20, "RW", []Value{{"IGNORED", 0}, {"COMPARED", 1}}},
			{"B4", 0x10, "RW", []Value{{"IGNORED", 0}, {"COMPARED", 1}}},
			{"B3", 0x08, "RW", []Value{{"IGNORED", 0}, {"COMPARED", 1}}},
			{"B2", 0x04, "RW", []Value{{"IGNORED", 0}, {"COMPARED", 1}}},
			{"B1", 0x02, "RW", []Value{{"IGNORED", 0}, {"COMPARED", 1}}},
			{"B0", 0x01, "RW", []Value{{"IGNORED", 0}, {"COMPARED", 1}}},
		}},
		"P1MAT": {0xff, 0xff, []Field{
			{"B7", 0x80, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"B6", 0x40, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"B5", 0x20, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"B4", 0x10, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"B3", 0x08, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"B2", 0x04, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"B1", 0x02, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"B0", 0x01, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
		}},
		"P1MDIN": {0xff, 0xff, []Field{
			{"B7", 0x80, "RW", []Value{{"ANALOG", 0}, {"DIGITAL", 1}}},
			{"B6", 0x40, "RW", []Value{{"ANALOG", 0}, {"DIGITAL", 1}}},
			{"B5", 0x20, "RW", []Value{{"ANALOG", 0}, {"DIGITAL", 1}}},
			{"B4", 0x10, "RW", []Value{{"ANALOG", 0}, {"DIGITAL", 1}}},
			{"B3", 0x08, "RW", []Value{{"ANALOG", 0}, {"DIGITAL", 1}}},
			{"B2", 0x04, "RW", []Value{{"ANALOG", 0}, {"DIGITAL", 1}}},
			{"B1", 0x02, "RW", []Value{{"ANALOG", 0}, {"DIGITAL", 1}}},
			{"B0", 0x01, "RW", []Value{{"ANALOG", 0}, {"DIGITAL", 1}}},
		}},
		"P1MDOUT": {0x00, 0xff, []Field{
			{"B7", 0x80, "RW", []Value{{"OPEN_DRAIN", 0}, {"PUSH_PULL", 1}}},
			{"B6", 0x40, "RW", []Value{{"OPEN_DRAIN", 0}, {"PUSH_PULL", 1}}},
			{"B5", 0x20, "RW", []Value{{"OPEN_DRAIN", 0}, {"PUSH_PULL", 1}}},
			{"B4", 0x10, "RW", []Value{{"OPEN_DRAIN", 0}, {"PUSH_PULL", 1}}},
			{"B3", 0x08, "RW", []Value{{"OPEN_DRAIN", 0}, {"PUSH_PULL", 1}}},
			{"B2", 0x04, "RW", []Value{{"OPEN_DRAIN", 0}, {"PUSH_PULL", 1}}},
			{"B1", 0x02, "RW", []Value{{"OPEN_DRAIN", 0}, {"PUSH_PULL", 1}}},
			{"B0", 0x01, "RW", []Value{{"OPEN_DRAIN", 0}, {"PUSH_PULL", 1}}},
		}},
		"P1SKIP": {0x00, 0xff, []Field{
			{"B7", 0x80, "RW", []Value{{"NOT_SKIPPED", 0}, {"SKIPPED", 1}}},
			{"B6", 0x40, "RW", []Value{{"NOT_SKIPPED", 0}, {"SKIPPED", 1}}},
			{"B5", 0x20, "RW", []Value{{"NOT_SKIPPED", 0}, {"SKIPPED", 1}}},
			{"B4", 0x10, "RW", []Value{{"NOT_SKIPPED", 0}, {"SKIPPED", 1}}},
			{"B3", 0x08, "RW", []Value{{"NOT_SKIPPED", 0}, {"SKIPPED", 1}}},
			{"B2", 0x04, "RW", []Value{{"NOT_SKIPPED", 0}, {"SKIPPED", 1}}},
			{"B1", 0x02, "RW", []Value{{"NOT_SKIPPED", 0}, {"SKIPPED", 1}}},
			{"B0", 0x01, "RW", []Value{{"NOT_SKIPPED", 0}, {"SKIPPED", 1}}},
		}},
		"P2": {0x7f, 0xff, []Field{
			{"B6", 0x40, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"B5", 0x20, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"B4", 0x10, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"B3", 0x08, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"B2", 0x04, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"B1", 0x02, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"B0", 0x01, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
		}},
		"P2MASK": {0x00, 0xff, []Field{
			{"B6", 0x40, "RW", []Value{{"IGNORED", 0}, {"COMPARED", 1}}},
			{"B5", 0x20, "RW", []Value{{"IGNORED", 0}, {"COMPARED", 1}}},
			{"B4", 0x10, "RW", []Value{{"IGNORED", 0}, {"COMPARED", 1}}},
			{"B3", 0x08, "RW", []Value{{"IGNORED", 0}, {"COMPARED", 1}}},
			{"B2", 0x04, "RW", []Value{{"IGNORED", 0}, {"COMPARED", 1}}},
			{"B1", 0x02, "RW", []Value{{"IGNORED", 0}, {"COMPARED", 1}}},
			{"B0", 0x01, "RW", []Value{{"IGNORED", 0}, {"COMPARED", 1}}},
		}},
		"P2MAT": {0xff, 0xff, []Field{
			{"B6", 0x40, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"B5", 0x20, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"B4", 0x10, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"B3", 0x08, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"B2", 0x04, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"B1", 0x02, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"B0", 0x01, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
		}},
		"P2MDIN": {0xff, 0xff, []Field{
			{"B6", 0x40, "RW", []Value{{"ANALOG", 0}, {"DIGITAL", 1}}},
			{"B5", 0x20, "RW", []Value{{"ANALOG", 0}, {"DIGITAL", 1}}},
			{"B4", 0x10, "RW", []Value{{"ANALOG", 0}, {"DIGITAL", 1}}},
			{"B3", 0x08, "RW", []Value{{"ANALOG", 0}, {"DIGITAL", 1}}},
			{"B2", 0x04, "RW", []Value{{"ANALOG", 0}, {"DIGITAL", 1}}},
			{"B1", 0x02, "RW", []Value{{"ANALOG", 0}, {"DIGITAL", 1}}},
			{"B0", 0x01, "RW", []Value{{"ANALOG", 0}, {"DIGITAL", 1}}},
		}},
		"P2MDOUT": {0x00, 0xff, []Field{
			{"B6", 0x40, "RW", []Value{{"OPEN_DRAIN", 0}, {"PUSH_PULL", 1}}},
			{"B5", 0x20, "RW", []Value{{"OPEN_DRAIN", 0}, {"PUSH_PULL", 1}}},
			{"B4", 0x10, "RW", []Value{{"OPEN_DRAIN", 0}, {"PUSH_PULL", 1}}},
			{"B3", 0x08, "RW", []Value{{"OPEN_DRAIN", 0}, {"PUSH_PULL", 1}}},
			{"B2", 0x04, "RW", []Value{{"OPEN_DRAIN", 0}, {"PUSH_PULL", 1}}},
			{"B1", 0x02, "RW", []Value{{"OPEN_DRAIN", 0}, {"PUSH_PULL", 1}}},
			{"B0", 0x01, "RW", []Value{{"OPEN_DRAIN", 0}, {"PUSH_PULL", 1}}},
		}},
		"P2SKIP": {0x00, 0xff, []Field{
			{"B3", 0x08, "RW", []Value{{"NOT_SKIPPED", 0}, {"SKIPPED", 1}}},
			{"B2", 0x04, "RW", []Value{{"NOT_SKIPPED", 0}, {"SKIPPED", 1}}},
			{"B1", 0x02, "RW", []Value{{"NOT_SKIPPED", 0}, {"SKIPPED", 1}}},
			{"B0", 0x01, "RW", []Value{{"NOT_SKIPPED", 0}, {"SKIPPED", 1}}},
		}},
		"P3": {0x9f, 0xff, []Field{
			{"B7", 0x80, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"B4", 0x10, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"B3", 0x08, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"B2", 0x04, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"B1", 0x02, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"B0", 0x01, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
		}},
		"P3MDIN": {0xff, 0xff, []Field{
			{"B7", 0x80, "RW", []Value{{"ANALOG", 0}, {"DIGITAL", 1}}},
			{"B4", 0x10, "RW", []Value{{"ANALOG", 0}, {"DIGITAL", 1}}},
			{"B3", 0x08, "RW", []Value{{"ANALOG", 0}, {"DIGITAL", 1}}},
			{"B2", 0x04, "RW", []Value{{"ANALOG", 0}, {"DIGITAL", 1}}},
			{"B1", 0x02, "RW", []Value{{"ANALOG", 0}, {"DIGITAL", 1}}},
			{"B0", 0x01, "RW", []Value{{"ANALOG", 0}, {"DIGITAL", 1}}},
		}},
		"P3MDOUT": {0x00, 0xff, []Field{
			{"B7", 0x80, "RW", []Value{{"OPEN_DRAIN", 0}, {"PUSH_PULL", 1}}},
			{"B4", 0x10, "RW", []Value{{"OPEN_DRAIN", 0}, {"PUSH_PULL", 1}}},
			{"B3", 0x08, "RW", []Value{{"OPEN_DRAIN", 0}, {"PUSH_PULL", 1}}},
			{"B2", 0x04, "RW", []Value{{"OPEN_DRAIN", 0}, {"PUSH_PULL", 1}}},
			{"B1", 0x02, "RW", []Value{{"OPEN_DRAIN", 0}, {"PUSH_PULL", 1}}},
			{"B0", 0x01, "RW", []Value{{"OPEN_DRAIN", 0}, {"PUSH_PULL", 1}}},
		}},
		"PCA0CENT": {0x00, 0xff, []Field{
			{"CEX5CEN", 0x20, "RW", []Value{{"EDGE", 0}, {"CENTER", 1}}},
			{"CEX4CEN", 0x10, "RW", []Value{{"EDGE", 0}, {"CENTER", 1}}},
			{"CEX3CEN", 0x08, "RW", []Value{{"EDGE", 0}, {"CENTER", 1}}},
			{"CEX2CEN", 0x04, "RW", []Value{{"EDGE", 0}, {"CENTER", 1}}},
			{"CEX1CEN", 0x02, "RW", []Value{{"EDGE", 0}, {"CENTER", 1}}},
			{"CEX0CEN", 0x01, "RW", []Value{{"EDGE", 0}, {"CENTER", 1}}},
		}},
		"PCA0CLR": {0x00, 0xff, []Field{
			{"CPCPOL", 0x80, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"CPCSEL", 0x40, "RW", []Value{{"CMP_0", 0}, {"CMP_1", 1}}},
			{"CPCE5", 0x20, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"CPCE4", 0x10, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"CPCE3", 0x08, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"CPCE2", 0x04, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"CPCE1", 0x02, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"CPCE0", 0x01, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
		}},
		"PCA0CN0": {0x00, 0xff, []Field{
			{"CF", 0x80, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"CR", 0x40, "RW", []Value{{"STOP", 0}, {"RUN", 1}}},
			{"CCF5", 0x20, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"CCF4", 0x10, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"CCF3", 0x08, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"CCF2", 0x04, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"CCF1", 0x02, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"CCF0", 0x01, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
		}},
		"PCA0CPH0": {0x00, 0xff, []Field{
			{"PCA0CPH0", 0xff, "RW", nil},
		}},
		"PCA0CPH1": {0x00, 0xff, []Field{
			{"PCA0CPH1", 0xff, "RW", nil},
		}},
		"PCA0CPH2": {0x00, 0xff, []Field{
			{"PCA0CPH2", 0xff, "RW", nil},
		}},
		"PCA0CPH3": {0x00, 0xff, []Field{
			{"PCA0CPH3", 0xff, "RW", nil},
		}},
		"PCA0CPH4": {0x00, 0xff, []Field{
			{"PCA0CPH4", 0xff, "RW", nil},
		}},
		"PCA0CPH5": {0x00, 0xff, []Field{
			{"PCA0CPH5", 0xff, "RW", nil},
		}},
		"PCA0CPL0": {0x00, 0xff, []Field{
			{"PCA0CPL0", 0xff, "RW", nil},
		}},
		"PCA0CPL1": {0x00, 0xff, []Field{
			{"PCA0CPL1", 0xff, "RW", nil},
		}},
		"PCA0CPL2": {0x00, 0xff, []Field{
			{"PCA0CPL2", 0xff, "RW", nil},
		}},
		"PCA0CPL3": {0x00, 0xff, []Field{
			{"PCA0CPL3", 0xff, "RW", nil},
		}},
		"PCA0CPL4": {0x00, 0xff, []Field{
			{"PCA0CPL4", 0xff, "RW", nil},
		}},
		"PCA0CPL5": {0x00, 0xff, []Field{
			{"PCA0CPL5", 0xff, "RW", nil},
		}},
		"PCA0CPM0": {0x00, 0xff, []Field{
			{"PWM16", 0x80, "RW", []Value{{"8_BIT", 0}, {"16_BIT", 1}}},
			{"ECOM", 0x40, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"CAPP", 0x20, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"CAPN", 0x10, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"MAT", 0x08, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"TOG", 0x04, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"PWM", 0x02, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"ECCF", 0x01, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
		}},
		"PCA0CPM1": {0x00, 0xff, []Field{
			{"PWM16", 0x80, "RW", []Value{{"8_BIT", 0}, {"16_BIT", 1}}},
			{"ECOM", 0x40, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"CAPP", 0x20, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"CAPN", 0x10, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"MAT", 0x08, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"TOG", 0x04, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"PWM", 0x02, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"ECCF", 0x01, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
		}},
		"PCA0CPM2": {0x00, 0xff, []Field{
			{"PWM16", 0x80, "RW", []Value{{"8_BIT", 0}, {"16_BIT", 1}}},
			{"ECOM", 0x40, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"CAPP", 0x20, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"CAPN", 0x10, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"MAT", 0x08, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"TOG", 0x04, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"PWM", 0x02, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"ECCF", 0x01, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
		}},
		"PCA0CPM3": {0x00, 0xff, []Field{
			{"PWM16", 0x80, "RW", []Value{{"8_BIT", 0}, {"16_BIT", 1}}},
			{"ECOM", 0x40, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"CAPP", 0x20, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"CAPN", 0x10, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"MAT", 0x08, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"TOG", 0x04, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"PWM", 0x02, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"ECCF", 0x01, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
		}},
		"PCA0CPM4": {0x00, 0xff, []Field{
			{"PWM16", 0x80, "RW", []Value{{"8_BIT", 0}, {"16_BIT", 1}}},
			{"ECOM", 0x40, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"CAPP", 0x20, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"CAPN", 0x10, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"MAT", 0x08, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"TOG", 0x04, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"PWM", 0x02, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"ECCF", 0x01, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
		}},
		"PCA0CPM5": {0x00, 0xff, []Field{
			{"PWM16", 0x80, "RW", []Value{{"8_BIT", 0}, {"16_BIT", 1}}},
			{"ECOM", 0x40, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"CAPP", 0x20, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"CAPN", 0x10, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"MAT", 0x08, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"TOG", 0x04, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"PWM", 0x02, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"ECCF", 0x01, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
		}},
		"PCA0H": {0x00, 0xff, []Field{
			{"PCA0H", 0xff, "RW", nil},
		}},
		"PCA0L": {0x00, 0xff, []Field{
			{"PCA0L", 0xff, "RW", nil},
		}},
		"PCA0MD": {0x00, 0xff, []Field{
			{"CIDL", 0x80, "RW", []Value{{"NORMAL", 0}, {"SUSPEND", 1}}},
			{"CPS", 0x0e, "RW", []Value{{"SYSCLK_DIV_12", 0}, {"SYSCLK_DIV_4", 1}, {"T0_OVERFLOW", 2}, {"ECI", 3}, {"SYSCLK", 4}, {"EXTOSC_DIV_8", 5}, {"LFOSC_DIV_8", 6}}},
			{"ECF", 0x01, "RW", []Value{{"OVF_INT_DISABLED", 0}, {"OVF_INT_ENABLED", 1}}},
		}},
		"PCA0POL": {0x00, 0xff, []Field{
			{"CEX5POL", 0x20, "RW", []Value{{"DEFAULT", 0}, {"INVERT", 1}}},
			{"CEX4POL", 0x10, "RW", []Value{{"DEFAULT", 0}, {"INVERT", 1}}},
			{"CEX3POL", 0x08, "RW", []Value{{"DEFAULT", 0}, {"INVERT", 1}}},
			{"CEX2POL", 0x04, "RW", []Value{{"DEFAULT", 0}, {"INVERT", 1}}},
			{"CEX1POL", 0x02, "RW", []Value{{"DEFAULT", 0}, {"INVERT", 1}}},
			{"CEX0POL", 0x01, "RW", []Value{{"DEFAULT", 0}, {"INVERT", 1}}},
		}},
		"PCA0PWM": {0x00, 0xff, []Field{
			{"ARSEL", 0x80, "RW", []Value{{"CAPTURE_COMPARE", 0}, {"AUTORELOAD", 1}}},
			{"ECOV", 0x40, "RW", []Value{{"COVF_MASK_DISABLED", 0}, {"COVF_MASK_ENABLED", 1}}},
			{"COVF", 0x20, "RW", []Value{{"NO_OVERFLOW", 0}, {"OVERFLOW", 1}}},
			{"CLSEL", 0x07, "RW", []Value{{"8_BITS", 0}, {"9_BITS", 1}, {"10_BITS", 2}, {"11_BITS", 3}}},
		}},
		"PCON0": {0x00, 0xff, []Field{
			{"GF5", 0x80, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"GF4", 0x40, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"GF3", 0x20, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"GF2", 0x10, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"GF1", 0x08, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"GF0", 0x04, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"STOP", 0x02, "RW", []Value{{"NORMAL", 0}, {"STOP", 1}}},
			{"IDLE", 0x01, "RW", []Value{{"NORMAL", 0}, {"IDLE", 1}}},
		}},
		"PCON1": {0x02, 0xff, []Field{
			{"SNOOZE", 0x80, "RW", []Value{{"NORMAL", 0}, {"SNOOZE", 1}}},
			{"SUSPEND", 0x40, "RW", []Value{{"NORMAL", 0}, {"SUSPEND", 1}}},
			{"PINRSTMD", 0x01, "RW", []Value{{"RESET", 0}, {"RETAIN", 1}}},
		}},
		"PFE0CN": {0x00, 0xff, []Field{
			{"FLRT", 0x30, "RW", []Value{{"SYSCLK_BELOW_25_MHZ", 0}, {"SYSCLK_BELOW_50_MHZ", 1}}},
		}},
		"PRTDRV": {0x0f, 0xff, []Field{
			{"P3DRV", 0x08, "RW", []Value{{"LOW_DRIVE", 0}, {"HIGH_DRIVE", 1}}},
			{"P2DRV", 0x04, "RW", []Value{{"LOW_DRIVE", 0}, {"HIGH_DRIVE", 1}}},
			{"P1DRV", 0x02, "RW", []Value{{"LOW_DRIVE", 0}, {"HIGH_DRIVE", 1}}},
			{"P0DRV", 0x01, "RW", []Value{{"LOW_DRIVE", 0}, {"HIGH_DRIVE", 1}}},
		}},
		"PSCTL": {0x00, 0xff, []Field{
			{"PSEE", 0x02, "RW", []Value{{"ERASE_DISABLED", 0}, {"ERASE_ENABLED", 1}}},
			{"PSWE", 0x01, "RW", []Value{{"WRITE_DISABLED", 0}, {"WRITE_ENABLED", 1}}},
		}},
		"PSTAT0": {0x00, 0xff, []Field{
			{"CL0WK", 0x20, "RW", nil},
			{"SPI0WK", 0x10, "RW", nil},
			{"I2C0WK", 0x08, "RW", nil},
			{"TMR4WK", 0x04, "RW", nil},
			{"PMATWK", 0x02, "RW", nil},
			{"CPT0WK", 0x01, "RW", nil},
		}},
		"PSW": {0x00, 0xff, []Field{
			{"CY", 0x80, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"AC", 0x40, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"F0", 0x20, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"RS", 0x18, "RW", []Value{{"BANK0", 0}, {"BANK1", 1}, {"BANK2", 2}, {"BANK3", 3}}},
			{"OV", 0x04, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"F1", 0x02, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"PARITY", 0x01, "R", []Value{{"NOT_SET", 0}, {"SET", 1}}},
		}},
		"REF0CN": {0x00, 0xff, []Field{
			{"VREFSL", 0xc0, "RW", []Value{{"NONE", 0}, {"VREF_1P2", 1}, {"VREF_2P4", 2}}},
		}},
		"REG0CN": {0x00, 0xff, []Field{
			{"STOPCF", 0x08, "RW", []Value{{"ACTIVE", 0}, {"SHUTDOWN", 1}}},
		}},
		"REVID": {0x00, 0x00, []Field{
			{"REVID", 0xff, "R", []Value{{"REV_A", 0}}},
		}},
		"RSTSRC": {0x00, 0x00, []Field{
			{"FERROR", 0x40, "R", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"C0RSEF", 0x20, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"SWRSF", 0x10, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"WDTRSF", 0x08, "R", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"MCDRSF", 0x04, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"PORSF", 0x02, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"PINRSF", 0x01, "R", []Value{{"NOT_SET", 0}, {"SET", 1}}},
		}},
		"SBCON1": {0x00, 0xff, []Field{
			{"BREN", 0x40, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"BPS", 0x07, "RW", []Value{{"DIV_BY_12", 0}, {"DIV_BY_4", 1}, {"DIV_BY_48", 2}, {"DIV_BY_1", 3}, {"DIV_BY_8", 4}, {"DIV_BY_16", 5}, {"DIV_BY_24", 6}, {"DIV_BY_32", 7}}},
		}},
		"SBRLH1": {0x00, 0xff, []Field{
			{"BRH", 0xff, "RW", nil},
		}},
		"SBRLL1": {0x00, 0xff, []Field{
			{"BRL", 0xff, "RW", nil},
		}},
		"SBUF0": {0x00, 0x00, []Field{
			{"SBUF0", 0xff, "RW", nil},
		}},
		"SBUF1": {0x00, 0x00, []Field{
			{"SBUF1", 0xff, "RW", nil},
		}},
		"SCON0": {0x40, 0xfb, []Field{
			{"SMODE", 0x80, "RW", []Value{{"8_BIT", 0}, {"9_BIT", 1}}},
			{"MCE", 0x20, "RW", []Value{{"MULTI_DISABLED", 0}, {"MULTI_ENABLED", 1}}},
			{"REN", 0x10, "RW", []Value{{"RECEIVE_DISABLED", 0}, {"RECEIVE_ENABLED", 1}}},
			{"TB8", 0x08, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"RB8", 0x04, "R", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"TI", 0x02, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"RI", 0x01, "R", []Value{{"NOT_SET", 0}, {"SET", 1}}},
		}},
		"SCON1": {0x00, 0xfb, []Field{
			{"OVR", 0x80, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"PERR", 0x40, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"REN", 0x10, "RW", []Value{{"RECEIVE_DISABLED", 0}, {"RECEIVE_ENABLED", 1}}},
			{"TBX", 0x08, "RW", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"RBX", 0x04, "R", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"TI", 0x02, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"RI", 0x01, "R", []Value{{"NOT_SET", 0}, {"SET", 1}}},
		}},
		"SFRPAGE": {0x00, 0xff, []Field{
			{"SFRPAGE", 0xff, "RW", nil},
		}},
		"SFRPGCN": {0x01, 0xff, []Field{
			{"SFRPGIDX", 0x70, "RW", []Value{{"FIRST_BYTE", 0}, {"SECOND_BYTE", 1}, {"THIRD_BYTE", 2}, {"FOURTH_BYTE", 3}, {"FIFTH_BYTE", 4}}},
			{"SFRPGEN", 0x01, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
		}},
		"SFRSTACK": {0x00, 0xff, []Field{
			{"SFRSTACK", 0xff, "R", nil},
		}},
		"SMB0ADM": {0xfe, 0xff, []Field{
			{"SLVM", 0xfe, "RW", nil},
			{"EHACK", 0x01, "RW", []Value{{"ADR_ACK_MANUAL", 0}, {"ADR_ACK_AUTOMATIC", 1}}},
		}},
		"SMB0ADR": {0x00, 0xff, []Field{
			{"SLV", 0xfe, "RW", nil},
			{"GC", 0x01, "RW", []Value{{"IGNORED", 0}, {"RECOGNIZED", 1}}},
		}},
		"SMB0CF": {0x00, 0xff, []Field{
			{"ENSMB", 0x80, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"INH", 0x40, "RW", []Value{{"SLAVE_ENABLED", 0}, {"SLAVE_DISABLED", 1}}},
			{"BUSY", 0x20, "R", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"EXTHOLD", 0x10, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"SMBTOE", 0x08, "RW", []Value{{"SCL_TO_DISABLED", 0}, {"SCL_TO_ENABLED", 1}}},
			{"SMBFTE", 0x04, "RW", []Value{{"FREE_TO_DISABLED", 0}, {"FREE_TO_ENABLED", 1}}},
			{"SMBCS", 0x03, "RW", []Value{{"TIMER0", 0}, {"TIMER1", 1}, {"TIMER2_HIGH", 2}, {"TIMER2_LOW", 3}}},
		}},
		"SMB0CN0": {0x00, 0xff, []Field{
			{"MASTER", 0x80, "R", []Value{{"SLAVE", 0}, {"MASTER", 1}}},
			{"TXMODE", 0x40, "R", []Value{{"RECEIVER", 0}, {"TRANSMITTER", 1}}},
			{"STA", 0x20, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"STO", 0x10, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"ACKRQ", 0x08, "R", []Value{{"NOT_SET", 0}, {"REQUESTED", 1}}},
			{"ARBLOST", 0x04, "R", []Value{{"NOT_SET", 0}, {"ERROR", 1}}},
			{"ACK", 0x02, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"SI", 0x01, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
		}},
		"SMB0DAT": {0x00, 0x00, []Field{
			{"SMB0DAT", 0xff, "RW", nil},
		}},
		"SMB0FCN0": {0x00, 0xff, []Field{
			{"TFRQE", 0x80, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"TFLSH", 0x40, "RW", []Value{{"FLUSH", 1}}},
			{"TXTH", 0x30, "RW", []Value{{"ZERO", 0}}},
			{"RFRQE", 0x08, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"RFLSH", 0x04, "RW", []Value{{"FLUSH", 1}}},
			{"RXTH", 0x03, "RW", []Value{{"ZERO", 0}}},
		}},
		"SMB0FCN1": {0xc4, 0xff, []Field{
			{"TFRQ", 0x80, "R", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"TXNF", 0x40, "R", []Value{{"FULL", 0}, {"NOT_FULL", 1}}},
			{"RFRQ", 0x08, "R", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"RXE", 0x04, "R", []Value{{"NOT_EMPTY", 0}, {"EMPTY", 1}}},
		}},
		"SMB0FCT": {0x00, 0xff, []Field{
			{"TXCNT", 0x10, "R", nil},
			{"RXCNT", 0x01, "R", nil},
		}},
		"SMB0RXLN": {0x00, 0xff, []Field{
			{"RXLN", 0xff, "RW", nil},
		}},
		"SMB0TC": {0x00, 0xff, []Field{
			{"SWAP", 0x80, "RW", []Value{{"SDA_LOW_PIN", 0}, {"SDA_HIGH_PIN", 1}}},
			{"DLYEXT", 0x10, "RW", []Value{{"STANDARD", 0}, {"EXTENDED", 1}}},
			{"SDD", 0x03, "RW", []Value{{"NONE", 0}, {"ADD_2_SYSCLKS", 1}, {"ADD_4_SYSCLKS", 2}, {"ADD_8_SYSCLKS", 3}}},
		}},
		"SMOD1": {0x0c, 0xff, []Field{
			{"MCE", 0x80, "RW", []Value{{"MULTI_DISABLED", 0}, {"MULTI_ENABLED", 1}}},
			{"SPT", 0x60, "RW", []Value{{"ODD_PARITY", 0}, {"EVEN_PARITY", 1}, {"MARK_PARITY", 2}, {"SPACE_PARITY", 3}}},
			{"PE", 0x10, "RW", []Value{{"PARITY_DISABLED", 0}, {"PARITY_ENABLED", 1}}},
			{"SDL", 0x0c, "RW", []Value{{"5_BITS", 0}, {"6_BITS", 1}, {"7_BITS", 2}, {"8_BITS", 3}}},
			{"XBE", 0x02, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"SBL", 0x01, "RW", []Value{{"SHORT", 0}, {"LONG", 1}}},
		}},
		"SP": {0x07, 0xff, []Field{
			{"SP", 0xff, "RW", nil},
		}},
		"SPI0CFG": {0x07, 0xff, []Field{
			{"SPIBSY", 0x80, "R", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"MSTEN", 0x40, "RW", []Value{{"MASTER_DISABLED", 0}, {"MASTER_ENABLED", 1}}},
			{"CKPHA", 0x20, "RW", []Value{{"DATA_CENTERED_FIRST", 0}, {"DATA_CENTERED_SECOND", 1}}},
			{"CKPOL", 0x10, "RW", []Value{{"IDLE_LOW", 0}, {"IDLE_HIGH", 1}}},
			{"SLVSEL", 0x08, "R", []Value{{"NOT_SELECTED", 0}, {"SELECTED", 1}}},
			{"NSSIN", 0x04, "R", []Value{{"LOW", 0}, {"HIGH", 1}}},
			{"SRMT", 0x02, "R", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"RXE", 0x01, "R", []Value{{"NOT_EMPTY", 0}, {"EMPTY", 1}}},
		}},
		"SPI0CKR": {0x00, 0xff, []Field{
			{"SPI0CKR", 0xff, "RW", nil},
		}},
		"SPI0CN0": {0x06, 0xff, []Field{
			{"SPIF", 0x80, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"WCOL", 0x40, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"MODF", 0x20, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"RXOVRN", 0x10, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"NSSMD", 0x0c, "RW", []Value{{"3_WIRE", 0}, {"4_WIRE_SLAVE", 1}, {"4_WIRE_MASTER_NSS_LOW", 2}, {"4_WIRE_MASTER_NSS_HIGH", 3}}},
			{"TXNF", 0x02, "R", []Value{{"FULL", 0}, {"NOT_FULL", 1}}},
			{"SPIEN", 0x01, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
		}},
		"SPI0DAT": {0x00, 0x00, []Field{
			{"SPI0DAT", 0xff, "RW", nil},
		}},
		"SPI0FCN0": {0x00, 0xff, []Field{
			{"TFRQE", 0x80, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"TFLSH", 0x40, "RW", []Value{{"FLUSH", 1}}},
			{"TXTH", 0x30, "RW", []Value{{"ZERO", 0}, {"ONE", 1}}},
			{"RFRQE", 0x08, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"RFLSH", 0x04, "RW", []Value{{"FLUSH", 1}}},
			{"RXTH", 0x03, "RW", []Value{{"ZERO", 0}, {"ONE", 1}}},
		}},
		"SPI0FCN1": {0xd1, 0xff, []Field{
			{"TFRQ", 0x80, "R", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"THPOL", 0x40, "RW", []Value{{"HOLD_0", 0}, {"HOLD_1", 1}}},
			{"TXHOLD", 0x20, "RW", []Value{{"CONTINUE", 0}, {"HOLD", 1}}},
			{"SPIFEN", 0x10, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"RFRQ", 0x08, "R", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"RXTOE", 0x02, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"RXFIFOE", 0x01, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
		}},
		"SPI0FCT": {0x00, 0xff, []Field{
			{"TXCNT", 0x70, "R", nil},
			{"RXCNT", 0x07, "R", nil},
		}},
		"SPI0PCF": {0x00, 0xff, []Field{
			{"SCKSEL", 0x04, "RW", []Value{{"CROSSBAR", 0}, {"CLU1", 1}}},
			{"MISEL", 0x02, "RW", []Value{{"CROSSBAR", 0}, {"CLU2", 1}}},
			{"SISEL", 0x01, "RW", []Value{{"CROSSBAR", 0}, {"CLU3", 1}}},
		}},
		"TCON": {0x00, 0xff, []Field{
			{"TF1", 0x80, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"TR1", 0x40, "RW", []Value{{"STOP", 0}, {"RUN", 1}}},
			{"TF0", 0x20, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"TR0", 0x10, "RW", []Value{{"STOP", 0}, {"RUN", 1}}},
			{"IE1", 0x08, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"IT1", 0x04, "RW", []Value{{"LEVEL", 0}, {"EDGE", 1}}},
			{"IE0", 0x02, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"IT0", 0x01, "RW", []Value{{"LEVEL", 0}, {"EDGE", 1}}},
		}},
		"TH0": {0x00, 0xff, []Field{
			{"TH0", 0xff, "RW", nil},
		}},
		"TH1": {0x00, 0xff, []Field{
			{"TH1", 0xff, "RW", nil},
		}},
		"TL0": {0x00, 0xff, []Field{
			{"TL0", 0xff, "RW", nil},
		}},
		"TL1": {0x00, 0xff, []Field{
			{"TL1", 0xff, "RW", nil},
		}},
		"TMOD": {0x00, 0xff, []Field{
			{"GATE1", 0x80, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"CT1", 0x40, "RW", []Value{{"TIMER", 0}, {"COUNTER", 1}}},
			{"T1M", 0x30, "RW", []Value{{"MODE0", 0}, {"MODE1", 1}, {"MODE2", 2}, {"MODE3", 3}}},
			{"GATE0", 0x08, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"CT0", 0x04, "RW", []Value{{"TIMER", 0}, {"COUNTER", 1}}},
			{"T0M", 0x03, "RW", []Value{{"MODE0", 0}, {"MODE1", 1}, {"MODE2", 2}, {"MODE3", 3}}},
		}},
		"TMR2CN0": {0x00, 0xff, []Field{
			{"TF2H", 0x80, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"TF2L", 0x40, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"TF2LEN", 0x20, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"TF2CEN", 0x10, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"T2SPLIT", 0x08, "RW", []Value{{"16_BIT_RELOAD", 0}, {"8_BIT_RELOAD", 1}}},
			{"TR2", 0x04, "RW", []Value{{"STOP", 0}, {"RUN", 1}}},
			{"T2XCLK", 0x03, "RW", []Value{{"SYSCLK_DIV_12", 0}, {"EXTOSC_DIV_8", 1}}},
		}},
		"TMR2CN1": {0x01, 0xff, []Field{
			{"RLFSEL", 0xe0, "RW", []Value{{"NONE", 0}, {"CLU0_OUT", 1}, {"CLU2_OUT", 2}}},
			{"T2CSEL", 0x07, "RW", []Value{{"PIN", 0}, {"LFOSC", 1}, {"COMPARATOR0", 2}, {"CLU0_OUT", 4}, {"CLU1_OUT", 5}, {"CLU2_OUT", 6}, {"CLU3_OUT", 7}}},
		}},
		"TMR2H": {0x00, 0xff, []Field{
			{"TMR2H", 0xff, "RW", nil},
		}},
		"TMR2L": {0x00, 0xff, []Field{
			{"TMR2L", 0xff, "RW", nil},
		}},
		"TMR2RLH": {0x00, 0xff, []Field{
			{"TMR2RLH", 0xff, "RW", nil},
		}},
		"TMR2RLL": {0x00, 0xff, []Field{
			{"TMR2RLL", 0xff, "RW", nil},
		}},
		"TMR3CN0": {0x00, 0xff, []Field{
			{"TF3H", 0x80, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"TF3L", 0x40, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"TF3LEN", 0x20, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"TF3CEN", 0x10, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"T3SPLIT", 0x08, "RW", []Value{{"16_BIT_RELOAD", 0}, {"8_BIT_RELOAD", 1}}},
			{"TR3", 0x04, "RW", []Value{{"STOP", 0}, {"RUN", 1}}},
			{"T3XCLK", 0x03, "RW", []Value{{"SYSCLK_DIV_12", 0}, {"EXTOSC_DIV_8", 1}, {"LFOSC_DIV_8", 3}}},
		}},
		"TMR3CN1": {0x00, 0xff, []Field{
			{"RLFSEL", 0xe0, "RW", []Value{{"SMB0_SCL", 0}, {"CLU1_OUT", 1}, {"CLU3_OUT", 2}, {"NONE", 3}}},
			{"STSYNC", 0x10, "RW", nil},
			{"T3CSEL", 0x07, "RW", []Value{{"PIN", 0}, {"LFOSC", 1}, {"COMPARATOR0", 2}, {"CLU0_OUT", 4}, {"CLU1_OUT", 5}, {"CLU2_OUT", 6}, {"CLU3_OUT", 7}}},
		}},
		"TMR3H": {0x00, 0xff, []Field{
			{"TMR3H", 0xff, "RW", nil},
		}},
		"TMR3L": {0x00, 0xff, []Field{
			{"TMR3L", 0xff, "RW", nil},
		}},
		"TMR3RLH": {0x00, 0xff, []Field{
			{"TMR3RLH", 0xff, "RW", nil},
		}},
		"TMR3RLL": {0x00, 0xff, []Field{
			{"TMR3RLL", 0xff, "RW", nil},
		}},
		"TMR4CN0": {0x00, 0xff, []Field{
			{"TF4H", 0x80, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"TF4L", 0x40, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"TF4LEN", 0x20, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"TF4CEN", 0x10, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"T4SPLIT", 0x08, "RW", []Value{{"16_BIT_RELOAD", 0}, {"8_BIT_RELOAD", 1}}},
			{"TR4", 0x04, "RW", []Value{{"STOP", 0}, {"RUN", 1}}},
			{"T4XCLK", 0x03, "RW", []Value{{"SYSCLK_DIV_12", 0}, {"EXTOSC_DIV_8", 1}, {"TIMER3", 2}, {"LFOSC_DIV_8", 3}}},
		}},
		"TMR4CN1": {0x00, 0xff, []Field{
			{"RLFSEL", 0xe0, "RW", []Value{{"I2CSLAVE0_SCL", 0}, {"CLU0_OUT", 1}, {"CLU2_OUT", 2}, {"NONE", 3}}},
			{"STSYNC", 0x10, "RW", nil},
			{"T4CSEL", 0x07, "RW", []Value{{"PIN", 0}, {"LFOSC", 1}, {"COMPARATOR0", 2}, {"CLU0_OUT", 4}, {"CLU1_OUT", 5}, {"CLU2_OUT", 6}, {"CLU3_OUT", 7}}},
		}},
		"TMR4H": {0x00, 0xff, []Field{
			{"TMR4H", 0xff, "RW", nil},
		}},
		"TMR4L": {0x00, 0xff, []Field{
			{"TMR4L", 0xff, "RW", nil},
		}},
		"TMR4RLH": {0x00, 0xff, []Field{
			{"TMR4RLH", 0xff, "RW", nil},
		}},
		"TMR4RLL": {0x00, 0xff, []Field{
			{"TMR4RLL", 0xff, "RW", nil},
		}},
		"TMR5CN0": {0x00, 0xff, []Field{
			{"TF5H", 0x80, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"TF5L", 0x40, "RW", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"TF5LEN", 0x20, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"TF5CEN", 0x10, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"T5SPLIT", 0x08, "RW", []Value{{"16_BIT_RELOAD", 0}, {"8_BIT_RELOAD", 1}}},
			{"TR5", 0x04, "RW", []Value{{"STOP", 0}, {"RUN", 1}}},
			{"T5XCLK", 0x03, "RW", []Value{{"SYSCLK_DIV_12", 0}, {"EXTOSC_DIV_8", 1}}},
		}},
		"TMR5CN1": {0x01, 0xff, []Field{
			{"RLFSEL", 0xe0, "RW", []Value{{"NONE", 0}, {"CLU1_OUT", 1}, {"CLU3_OUT", 2}}},
			{"T5CSEL", 0x07, "RW", []Value{{"PIN", 0}, {"LFOSC", 1}, {"COMPARATOR0", 2}, {"CLU0_OUT", 4}, {"CLU1_OUT", 5}, {"CLU2_OUT", 6}, {"CLU3_OUT", 7}}},
		}},
		"TMR5H": {0x00, 0xff, []Field{
			{"TMR5H", 0xff, "RW", nil},
		}},
		"TMR5L": {0x00, 0xff, []Field{
			{"TMR5L", 0xff, "RW", nil},
		}},
		"TMR5RLH": {0x00, 0xff, []Field{
			{"TMR5RLH", 0xff, "RW", nil},
		}},
		"TMR5RLL": {0x00, 0xff, []Field{
			{"TMR5RLL", 0xff, "RW", nil},
		}},
		"UART0PCF": {0x00, 0xff, []Field{
			{"RXSEL", 0x03, "R", []Value{{"CROSSBAR", 0}, {"CLU0", 1}, {"CLU1", 2}, {"CLU2", 3}}},
		}},
		"UART1FCN0": {0x00, 0xff, []Field{
			{"TFRQE", 0x80, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"TFLSH", 0x40, "RW", []Value{{"FLUSH", 1}}},
			{"TXTH", 0x30, "RW", []Value{{"ZERO", 0}}},
			{"RFRQE", 0x08, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"RFLSH", 0x04, "RW", []Value{{"FLUSH", 1}}},
			{"RXTH", 0x03, "RW", []Value{{"ZERO", 0}}},
		}},
		"UART1FCN1": {0xd1, 0xff, []Field{
			{"TFRQ", 0x80, "R", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"TXNF", 0x40, "R", []Value{{"FULL", 0}, {"NOT_FULL", 1}}},
			{"TXHOLD", 0x20, "RW", []Value{{"CONTINUE", 0}, {"HOLD", 1}}},
			{"TIE", 0x10, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"RFRQ", 0x08, "R", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"RXTO", 0x06, "RW", []Value{{"DISABLED", 0}, {"TIMEOUT_2", 1}, {"TIMEOUT_4", 2}, {"TIMEOUT_16", 3}}},
			{"RIE", 0x01, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
		}},
		"UART1FCT": {0x00, 0xff, []Field{
			{"TXCNT", 0x70, "R", nil},
			{"RXCNT", 0x07, "R", nil},
		}},
		"UART1LIN": {0x00, 0xff, []Field{
			{"AUTOBDE", 0x80, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"BREAKDN", 0x40, "RW", []Value{{"NOT_SET", 0}, {"BREAK", 1}}},
			{"SYNCTO", 0x20, "RW", []Value{{"NOT_SET", 0}, {"TIMEOUT", 1}}},
			{"SYNCD", 0x10, "RW", []Value{{"NOT_SET", 0}, {"SYNC_DONE", 1}}},
			{"LINMDE", 0x08, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"BREAKDNIE", 0x04, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"SYNCTOIE", 0x02, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"SYNCDIE", 0x01, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
		}},
		"UART1PCF": {0x00, 0xff, []Field{
			{"RXSEL", 0x03, "R", []Value{{"CROSSBAR", 0}, {"CLU0", 1}, {"CLU1", 2}, {"CLU2", 3}}},
		}},
		"VDM0CN": {0x00, 0x00, []Field{
			{"VDMEN", 0x80, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"VDDSTAT", 0x40, "R", []Value{{"BELOW", 0}, {"ABOVE", 1}}},
		}},
		"WDTCN": {0x17, 0xff, []Field{
			{"WDTCN", 0xff, "RW", nil},
		}},
		"XBR0": {0x00, 0xff, []Field{
			{"SYSCKE", 0x80, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"CP1AE", 0x40, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"CP1E", 0x20, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"CP0AE", 0x10, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"CP0E", 0x08, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"SMB0E", 0x04, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"SPI0E", 0x02, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"URT0E", 0x01, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
		}},
		"XBR1": {0x00, 0xff, []Field{
			{"T2E", 0x40, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"T1E", 0x20, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"T0E", 0x10, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"ECIE", 0x08, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"PCA0ME", 0x07, "RW", []Value{{"DISABLED", 0}, {"CEX0", 1}, {"CEX0_TO_CEX1", 2}, {"CEX0_TO_CEX2", 3}, {"CEX0_TO_CEX3", 4}, {"CEX0_TO_CEX4", 5}, {"CEX0_TO_CEX5", 6}}},
		}},
		"XBR2": {0x00, 0xff, []Field{
			{"WEAKPUD", 0x80, "RW", []Value{{"PULL_UPS_ENABLED", 0}, {"PULL_UPS_DISABLED", 1}}},
			{"XBARE", 0x40, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"URT1CTSE", 0x04, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"URT1RTSE", 0x02, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
			{"URT1E", 0x01, "RW", []Value{{"DISABLED", 0}, {"ENABLED", 1}}},
		}},
		"XOSC0CN": {0x00, 0xff, []Field{
			{"XCLKVLD", 0x80, "R", []Value{{"NOT_SET", 0}, {"SET", 1}}},
			{"XOSCMD", 0x70, "RW", []Value{{"DISABLED", 0}, {"CMOS", 2}, {"CMOS_DIV_2", 3}, {"RC", 4}, {"CRYSTAL", 6}, {"CRYSTAL_DIV_2", 7}}},
			{"XFCN", 0x07, "RW", []Value{{"MODE0", 0}, {"MODE1", 1}, {"MODE2", 2}, {"MODE3", 3}, {"MODE4", 4}, {"MODE5", 5}, {"MODE6", 6}, {"MODE7", 7}}},
		}},
	}
}
