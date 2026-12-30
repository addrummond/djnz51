package mcs51

// The matching store dominates the read. The proof never crosses a
// backward edge, so only forward paths from start to end are relevant.
func markPath(live []bool, prev [][]int, start, end int) {
	work := []int{end}
	seen := make([]bool, end-start+1)
	for len(work) > 0 {
		pc := work[len(work)-1]
		work = work[:len(work)-1]
		if pc < start || pc > end || seen[pc-start] {
			continue
		}
		seen[pc-start] = true
		live[pc] = true
		if pc != start {
			work = append(work, prev[pc]...)
		}
	}
}
