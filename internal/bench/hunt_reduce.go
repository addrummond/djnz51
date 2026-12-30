package bench

// reduceGenes removes independently sequenced statements and simplifies
// constants. The predicate must re-evaluate the oracle and retain the same
// failure and input. It must reject diagnostics and exhausted execution.
func reduceGenes(g Genes, preserves func(Genes) bool) Genes {
	if !preserves(g) {
		return g
	}
	for i := range g.Steps {
		trial := g
		trial.Steps[i] = 0
		if preserves(trial) {
			g = trial
		}
	}
	for _, value := range []byte{0, 1, 127, 128, 255} {
		for field := range 3 {
			trial := g
			switch field {
			case 0:
				trial.Shape = value
			case 1:
				trial.Salt = value
			case 2:
				trial.Mask = value
			}
			// Only move towards a smaller scalar representation.
			old := []byte{g.Shape, g.Salt, g.Mask}[field]
			if value < old && preserves(trial) {
				g = trial
			}
		}
	}
	return g
}
