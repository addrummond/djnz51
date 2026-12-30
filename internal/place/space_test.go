package place

import (
	"encoding/json"
	"testing"
)

func TestSpaceEncoding(t *testing.T) {
	names := []string{"", "BIT", "DATA", "IDATA", "SBIT", "SFR", "XDATA"}
	for i, name := range names {
		s, ok := ParseSpace(name)
		b, err := json.Marshal(s)
		var got Space
		if !ok || int(s) != i || err != nil || string(b) != "\""+name+"\"" || json.Unmarshal(b, &got) != nil || got != s {
			t.Fatalf("space %q, encoded %s, decoded %v: %v", name, b, got, err)
		}
	}
	var s Space
	if json.Unmarshal([]byte(`"ROM"`), &s) == nil {
		t.Fatal("accepted unknown space")
	}
}
