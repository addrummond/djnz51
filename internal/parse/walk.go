package parse

// Node is a structural element of a translation unit. Leaf tokens such as
// names and punctuation belong to their enclosing node.
type Node interface {
	children(walker)
}

// Inspect visits a tree in depth-first preorder. Returning false skips
// the children of that node. All branches are visited, including unevaluated
// operands, type names and unselected generic associations. The order is
// structural and does not prescribe C evaluation order.
func Inspect(root Node, visit func(Node) bool) {
	if root != nil && visit(root) {
		root.children(walker(visit))
	}
}

type walker func(Node) bool

// Check for a missing optional child before conversion to an interface.
func child[T interface {
	Node
	comparable
}](w walker, n T) {
	var zero T
	if n != zero && w(n) {
		n.children(w)
	}
}

func (n *Unit) children(w walker) {
	for _, d := range n.Declarations {
		child(w, d)
	}
}

func (n *Declaration) children(w walker) {
	if n.Assertion != nil {
		child(w, n.Assertion)
		return
	}
	child(w, &n.Specifiers)
	for i := range n.Declarators {
		child(w, &n.Declarators[i])
	}
	child(w, n.Body)
}

func (n *InitDeclarator) children(w walker) {
	child(w, n.Declarator)
	child(w, n.Width)
	child(w, n.Init)
}

func (n *Declarator) children(w walker) {
	w.attributes(n.Attributes)
	for i := range n.Ops {
		child(w, &n.Ops[i])
	}
}

func (n *Operator) children(w walker) {
	child(w, n.Bound)
	for _, param := range n.Params {
		child(w, param)
	}
	w.attributes(n.Attributes)
}

func (n *TypeName) children(w walker) {
	child(w, &n.Specifiers)
	child(w, n.Abstract)
}

func (n *Specifiers) children(w walker) {
	var attr, align int
	for _, spec := range n.Sequence {
		switch spec.Kind {
		case AttributeSpecifier:
			child(w, &n.Attributes[attr])
			attr++
		case AlignmentSpecifier:
			child(w, &n.Alignments[align])
			align++
		}
		if n := spec.Operand; n != nil {
			child(w, n.Atomic)
			child(w, n.BitWidth)
			child(w, n.Typeof)
			child(w, n.Underlying)
			for _, m := range n.Members {
				child(w, m)
			}
			for i := range n.Enumerators {
				child(w, &n.Enumerators[i])
			}
		}
	}
}

func (n *Operand) children(w walker) {
	child(w, n.Type)
	child(w, n.Expr)
}

func (n *Enumerator) children(w walker) {
	w.attributes(n.Attributes)
	child(w, n.Value)
}

func (w walker) attributes(attrs []Attribute) {
	for i := range attrs {
		child(w, &attrs[i])
	}
}

func (n *Attribute) children(w walker) {
	for _, arg := range n.Args {
		child(w, arg)
	}
}

func (n *Stmt) children(w walker) {
	w.attributes(n.Attributes)
	for _, s := range n.Items {
		child(w, s)
	}
	if n.Metadata != nil {
		for _, v := range n.Metadata.Values {
			child(w, v)
		}
	}
	w.clause(&n.Init)
	if n.Kind != StmtDo {
		w.clause(&n.Condition)
	}
	w.clause(&n.Step)
	w.clause(&n.Value)
	child(w, n.Body)
	child(w, n.Otherwise)
	if n.Kind == StmtDo {
		w.clause(&n.Condition)
	}
}

func (w walker) clause(c *Clause) {
	if c.Empty || c.Expr != nil || c.Decl != nil || c.Assembly != nil || c.Message != "" {
		child(w, c)
	}
}

func (n *Clause) children(w walker) {
	child(w, n.Decl)
	child(w, n.Expr)
	child(w, n.Assembly)
}

func (n *Assembly) children(w walker) {
	for _, operand := range n.Outputs {
		child(w, operand.Value)
	}
	for _, operand := range n.Inputs {
		child(w, operand.Value)
	}
}

func (n *Expr) children(w walker) {
	child(w, n.TypeName)
	child(w, n.Left)
	child(w, n.Middle)
	child(w, n.Right)
	for _, arg := range n.Args {
		child(w, arg)
	}
	for i := range n.Arms {
		child(w, &n.Arms[i])
	}
	w.path(n.Path)
	child(w, n.Init)
}

func (n *Association) children(w walker) {
	child(w, n.TypeName)
	child(w, n.Value)
}

func (w walker) path(path []Designator) {
	for i := range path {
		child(w, &path[i])
	}
}

func (n *Designator) children(w walker) { child(w, n.Index) }

func (n *Initializer) children(w walker) {
	child(w, n.Expr)
	for i := range n.Items {
		child(w, &n.Items[i])
	}
}

func (n *InitializerItem) children(w walker) {
	w.path(n.Path)
	child(w, n.Value)
}
