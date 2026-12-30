package ir

import (
	"fmt"
	"strings"
)

type structParam struct {
	tag    string
	fields []field
}

func incompleteFields(fields []field) bool { return len(fields) == 1 && fields[0].name == "" }
func (s structParam) matches(t structParam) bool {
	return anonymousRecords(nil).matches(s, t)
}

// Keep source argument positions until pointer propagation finishes.
// Then compact array identities to match the runtime argument list.
func resolveStructMembers(i *Inst, targets map[string]string) error {
	if i.Op == OpCall {
		n := 0
		for _, base := range i.Bases {
			if !strings.HasPrefix(base, "&") {
				i.Bases[n] = base
				n++
			}
		}
		clear(i.Bases[n:])
	}
	if (i.Op == OpLoad || i.Op == OpStore || i.Op == OpAddr) && strings.HasPrefix(i.Name, "$") {
		if param, path, ok := strings.Cut(i.Name, ":"); ok {
			base, found := strings.CutPrefix(targets[param], "&")
			if !found {
				return fmt.Errorf("unresolved struct pointer target %s", param)
			}
			i.Name = base + path
		}
	}
	return nil
}
