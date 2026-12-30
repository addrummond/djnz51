package probe

import (
	"fmt"
	"os"

	"github.com/addrummond/djnz51/internal/ihex"
	"github.com/addrummond/djnz51/internal/target"
)

// Image binds a validated Intel HEX image to its exact target before USB access.
type Image struct {
	profile target.Profile
	data    ihex.Image
	host    *target.Semihosting
}

func LoadImage(part, path string) (*Image, error) {
	p, err := target.Parse(part)
	if err != nil {
		return nil, err
	}
	if p.Name != part || (!p.EFM8SB1() && part != "efm8bb31f64g") {
		return nil, fmt.Errorf("specify an exact EFM8SB1 or EFM8BB31F64G part name with -target")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return parseImage(p, data)
}

func parseImage(p target.Profile, data []byte) (*Image, error) {
	image, err := ihex.Parse(data)
	if err != nil {
		return nil, err
	}
	if len(image) == 0 {
		return nil, fmt.Errorf("empty flash image")
	}
	if err = image.Validate([]ihex.Range{{Start: 0, End: uint32(p.FlashBytes - 1)}}); err != nil {
		return nil, err
	}
	return &Image{profile: p, data: image}, nil
}
