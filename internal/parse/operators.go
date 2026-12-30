package parse

// Higher binding powers bind more tightly. The middle operand of ?:
// includes commas, unlike a function argument or assignment RHS.
const (
	CommaBP = iota + 1
	AssignBP
	selectBP
	orBP
	AndBP
)

func Binding(op string) int {
	switch op {
	case ",":
		return CommaBP
	case "?":
		return selectBP
	case "||":
		return orBP
	case "&&":
		return AndBP
	}
	if assignmentOp(op) {
		return AssignBP
	}
	if n := Precedence(op); n != 0 {
		return n + AndBP
	}
	return 0
}

// Precedence returns the rank of an arithmetic or comparison operator.
// Logical and assignment operators are handled by Binding.
func Precedence(op string) int { return precedence[op] }

var precedence = map[string]int{
	"|": 1, "^": 2, "&": 3,
	"==": 4, "!=": 4,
	"<": 5, ">": 5, "<=": 5, ">=": 5,
	"<<": 6, ">>": 6,
	"+": 7, "-": 7,
	"*": 8, "/": 8, "%": 8,
}

const UnaryPrecedence = 9

func compoundOp(s string) bool {
	switch s {
	case "+=", "-=", "*=", "/=", "%=", "&=", "|=", "^=", "<<=", ">>=":
		return true
	}
	return false
}

func assignmentOp(op string) bool { return op == "=" || compoundOp(op) }
