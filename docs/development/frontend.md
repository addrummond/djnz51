# From C syntax to IR

Use this guide to locate a change before writing a regression test.
A parse tree records the spelling and structure of the C program. The
checker resolves types and constraints. Lowering produces the intermediate
representation (IR) consumed by the [optimizer](optimizer.md).

| If the problem is in… | Trace it through… |
| --- | --- |
| A declaration or prototype | [Declarator binding](#reading-declarators-inside-out) and [scope](#scope-and-control-flow) |
| An expression that parses but computes the wrong value | [Expression checking](#following-an-expression) and [assignment conversions](#locations-and-assignment-conversions) |
| An initializer, runtime bound or indirect call | [Initializers and callbacks](#initializers-bounds-and-callbacks) and [callback identity](#composite-expressions-and-callback-identity) |
| A compiler-provided routine | [Embedded C](#compiler-supplied-c) and [phase boundary tests](#checking-the-phase-boundary) |

## Preprocessing and parsing

[The preprocessor](../../internal/cpp/cpp.go) handles includes, macros and
conditional compilation. Each translation unit has private macro state.
File builds preprocess up to eight units concurrently with one timestamp,
then merge diagnostics and source information in input order. Units in
one build share a bounded cache of lexical macro definitions and header
path lookups, including misses. Each include still searches directories
in the order appropriate to its spelling and including file. Conflicting
macro spellings or physical locations remain ambiguous across units.
The preprocessor joins continued lines before recognizing
comments. The [lexer](../../internal/parse/lex.go) uses the same rule for
direct C input and reads the preprocessor's `#line` markers to preserve
file and line information. A splice keeps its byte offset until tokenization.
A token spanning the splice belongs to its starting line. The next token
can have a different line number even with no intervening whitespace.

The internal line markers carry a trailing `1` on include entry and
`2` on return. The lexer uses these flags to maintain the physical
source stack. An ordinary `#line` changes the token's reported `File`
and `Line` while leaving `Source` intact. Macro expansions use the
invocation's source file.

[Macro expansion](../../internal/cpp/stream.go) scans ordinary lines between
directives as one token stream. Each token carries a presumed line and the
macros suppressed during rescanning. Argument prescan uses the argument's
line for `__LINE__`. A replacement list inherits the invocation line.
Keep arguments unexpanded for stringification and token pasting.

[internal/parse](../../internal/parse) builds a syntax tree for each
preprocessed translation unit by recursive descent. The tree represents
C syntax without choosing an integer width, storage location or calling
convention. [Inspect](../../internal/parse/walk.go) walks the tree in structural
order. The [IR frontend](../../internal/ir/syntax.go) consumes these trees
and has no cursor into the input token stream.

[Declarations](../../internal/parse/declaration.go) introduce names in lexical
order. The parser tracks whether each visible name denotes a typedef. That
lets it distinguish a cast from a grouped expression, including when a
parameter or local variable hides a typedef.

## Phase contracts

[readUnit](../../internal/ir/link.go) parses each translation unit once.
The parser records source file and line transitions even at punctuation
that has no syntax node. The listing projection in IR can then omit
ambiguous file mappings when two files use the same line number.
Recovery uses the expected delimiter to synchronize and attaches errors
to the affected declarations and clauses. Keep diagnostic wording
independent of recovery decisions.

[checkUnits](../../internal/ir/link.go) reads immutable trees in source order.
Each address specialization pass gets a fixed set of full-address
parameters and builds a fresh [checked module](../../internal/ir/module.go).
The checker resolves names, selects operations, checks constraints and
records symbolic storage, initial data, entry effects and function bodies.
Constant evaluation may lower checked expressions into a private scratch
program with its own callback graph. A failed check returns diagnostics
without publishing a module.

The lowerer takes completed plans. It allocates storage and temporaries,
emits instructions and records callback flow. It has no source namespace.
Treat missing required operands as internal errors. Resolve new source
constraints in the checker. Reachability, callback propagation and
recursion analysis use the resulting linked IR.

## Compiler-supplied C

Keep runtime algorithms in C. Use `cpp.ProcessSource` to preprocess
each embedded source with a fresh macro environment. Firmware macros
and include paths stay local to the firmware translation units.

After lowering firmware, the compiler knows which precisions and
conversion pairs are needed. It preprocesses
[softfloat.h](../../internal/ir/runtime/softfloat.h) once per precision and
[convert.h](../../internal/ir/runtime/convert.h) once per conversion pair.
The expanded definitions form one private `<softfloat>` translation unit
for parsing, checking and source listings. Keep the helper names in sync
with [float lowering](../../internal/ir/float.go).

The [scheduler and output providers](../../internal/mcs51/runtime)
are separate translation units. Go supplies the thread count, buffer
capacity or timing parameter. C macros define the worker entry points
and specialize the providers.

## Reading declarators inside out

A declaration describes an expression that would produce the base type.
The [declarator parser](../../internal/parse/declarator.go) uses the same
binding rules as expressions. Postfix subscripts and calls bind more
tightly than prefix dereferences. Parentheses override that precedence.
The parser records operations starting at the name. The
[type builder](../../internal/ir/declarator.go) then applies the operations
in reverse to the base type.

For an [identifier-list definition](../../internal/ir/identifier_parameters.go),
the parser preserves both the list and the declaration groups. The checker
resolves each group once in declaration order and maps names to argument
positions. In `f(a,n) int n; int a[][n];`, the bound can therefore use
`n` even though it occupies the second argument slot. A promoted scalar
has a separate declared slot for the body. Entry code converts the incoming
value before evaluating the body.

| Declaration | Use of the name | Type built from `int` |
| --- | --- | --- |
| `int *a[3]` | Index, then dereference | Array of three pointers to int |
| `int (*a)[3]` | Dereference, then index | Pointer to an array of three ints |
| `int (*f[2])(long)` | Index, dereference, then call | Array of two pointers to functions taking long and returning int |

Each operator has an explicit pointer, array or function kind and owns
its qualifiers, bounds or parameter declarations.
Abstract declarators use the same construction with the name omitted.
The [source type](../../internal/ir/typed_expr.go) stays with the declaration,
member or checked expression. Each constructor refers to its element or
result. Function signatures keep the adjusted parameter types. Record types
refer to tags so resolving a pointer to a recursive record terminates.

Resolve new constructors around a typedef without changing the saved
subtree. Adjust an outer array or function parameter once when building
the signature. Apply array and function decay separately in value contexts.
For example, an argument declared as `int a[][3]` has type `int (*)[3]`,
whereas `&matrix` for `int matrix[2][3]` has type `int (*)[2][3]`.

[Projection](../../internal/ir/projection.go) derives storage and call
metadata from the resolved type. Use the C types for compatibility,
including comparison of parameters across translation units. A pointer
argument may travel as a displacement in a direct call and a full address
in a callback. Both calls have the same source signature.

Each named parameter retains one projected slot. Call checking and the
function body share it, while `params` records the ABI widths. Hidden
arguments have only an ABI slot. Flattened record members share their
element projection and retain their own offsets and inherited qualifiers.
Use `typeDeclaration` for type names such as the second argument to
`va_arg` so row shapes, pointer layers and atomic targets survive.

[Specifiers](../../internal/parse/specifier.go) record qualifiers, storage
classes, alignment, tag definitions, type names and their operands.
A type name can contain a complete abstract declarator. For example,
`sizeof(int (*)(long))` contains a pointer, a function and its parameter
declaration. The parser leaves widths and calling conventions to the target.

Keep each occurrence and its location in specifier order, including
repeated type operands. The [semantic validator](../../internal/ir/specifier.go)
diagnoses conflicts such as `_Atomic(int) int` in either order. Only the
type builder needs declarator syntax. Saved dimensions carry counts,
strides or checked bound calculations.

## Following an expression

Consider an expression that reads through a pointer and advances it.
The parser gives all four spellings the same structure.

```c
*p++
*(p)++
*(p++)
*((p)++)
```

```text
dereference
    postfix ++
        name p
```

In `(*p)++` the postfix update sits above the dereference. The distinction
determines which object must be modifiable, how far the update advances it
and which accesses can be volatile.

1. [Expression syntax](../../internal/parse/expression.go) groups operators
   by precedence and associativity. Parentheses affect grouping. Checking
   whether a name denotes a typedef helps distinguish casts from groups.
2. [Expression checking](../../internal/ir/expression_check.go) resolves names,
   assigns types, checks which expressions designate modifiable storage and
   selects arithmetic conversions. In the first tree the update produces the
   old pointer value. Dereferencing that value designates the pointee.
3. [Expression lowering](../../internal/ir/expression_lower.go) emits IR from
   checked nodes. An update computes its destination once. A pointer can
   travel as an offset relative to a known base until a full address is
   needed. The source type determines the stride in either representation.

Checked operations have their own identity. For example, `p->x` and
`(*p).x` use the same record indirection, and a compound assignment carries
the arithmetic operation chosen during checking. Pass that operation
and its source location separately. A member name or jump target is an
identifier in its own grammatical role.

### Locations and assignment conversions

[Location checking](../../internal/ir/location.go) records the storage slot,
qualifiers and restrictions on taking an address when the object is
resolved. A generic selection passes along the selected location. For
`&a[i++]`, retain the checked index so that `*(&a[i++])` can recover the
same location. The opposite order, `&*p`, yields a pointer value without
accessing the pointee.

[Member checking](../../internal/ir/member_expr.go) resolves a field path
against one record. A named object can supply scalarized fields directly.
A computed location must evaluate its base and indices. A temporary
record such as the result of a call can supply a field value, but taking
the address of that field is invalid.

[Assignment conversions](../../internal/ir/conversion.go) take a checked
source and the destination slot. Use the same conversion for ordinary
assignment, initialization, fixed parameters and function results.
Atomic operations apply it to the expected pointer and desired value.
Check pointer compatibility before choosing how to pass an argument.
For example, the byte-string extension permits a string literal to decay
to an unsigned byte pointer. A pointer to the entire array still has the
array's stride, and a pointer to a pointer requires another level of
indirection.

### Pointer slots and record members

A [pointer slot](../../internal/ir/pointer_slot.go) distinguishes the
qualifiers of the final pointee, each intermediate pointer and the slot
itself. In `const int *volatile *p`, `*p` is a volatile pointer and
`**p` is a const integer. Assignment and conditional expressions can
combine qualifiers at the immediate target only.

The [record layout](../../internal/ir/layout.go) retains immediate members,
including unnamed containers. A promoted name selects a unique path through
those members. Struct members advance the offset and union alternatives
start at the same offset. Member access, `offsetof` and initialization use
these positions. Keep the containers in the initializer tree so a designator
can replace one union alternative while preserving fields in a sibling
union. [Storage expansion](../../internal/ir/member_array.go) assigns
physical slots and generated names for lowering.

Check a member expression against its completed slot type. For example,
in `struct Node { struct Node *next; };` the field refers to an incomplete
tag during layout. By the time `p->next - nodes` is checked, the completed
type supplies the stride for pointer subtraction.

Direct member access through a specialized record parameter can use
a known base without passing an address. Mutating the parameter or
taking its address requires a private slot. Lowering requests a full
address through the [address plan](../../internal/ir/stored.go), which
also tracks forwarded parameters.

## Scope and control flow

[Private functions](../../internal/ir/private.go) use a per-source-file
name map within each translation unit. The parser tracks private names
when deciding whether a spelling still denotes a typedef. The checker
looks for a local or parameter first, then a private name, then an
ordinary file-scope declaration. Internal names use source ordinals
in declaration order so filesystem paths stay out of linked symbols.
For [shared inline definitions](../compiler.md#when-definitions-must-match),
compare the private callees before specialization or reachability pruning
can erase differences between copies.

[Statement syntax](../../internal/parse/statement.go) records blocks, labels,
loop clauses and nested statements. [Name resolution](../../internal/ir/statement_check.go)
checks local declarations in order, including typedefs, block tags,
static and extern declarations and references to earlier declarators.
It resolves label destinations and case values, checks assembly operands
and attaches region attributes and variadic operations to checked actions.
In a `for` loop it checks the update in the loop scope, outside any
declarations in the body.
[Lowering](../../internal/ir/statement_lower.go) emits the body first, directs
`continue` edges to the update and emits the back edge last.

An enumerator in a parameter bound belongs to the prototype or, for
a definition, the outer block of the function. Nested callback prototypes
have separate scopes. An inner bound can refer to an earlier parameter
of an enclosing function, as in `int f(int n, int (*g)(int a[n]))`.
[Parameter lookup](../../internal/ir/locals.go) uses the enclosing
signature unless a nearer declaration hides the name.

An array name enters scope after its declarator. The bound in
`int a[sizeof a];` can refer to an outer object. In `int a[] = {sizeof a[0]};`
the initializer sees the new array, whose element type is known. Its
outer extent remains incomplete until the end of the initializer, so
`sizeof a` there requires a diagnostic unless a preceding declaration
supplies a complete bound. The [initializer walk](../../internal/ir/aggregate.go)
retains checked operands across bound inference and write planning.

Within an expression, a declaration takes effect in source order even
in an unevaluated operand. For example,
`_Generic(0, int: sizeof(enum { N = 3 }), default: N)` makes `N` visible
in the default arm. The [selection checker](../../internal/ir/generic.go)
preserves earlier bindings when a later arm hides a name. The
[simulator test](../../internal/mcs51/association_scope_test.go) checks
which object is updated and counts the side effects.

A condition is an expression. The checker resolves the operands of
`a && b` and `a || b` before lowering. [lowerTest](../../internal/ir/expression_lower.go)
returns a slice of instruction indices. These are branches whose false
destination will be known once the enclosing statement has been emitted.
The syntax tree contains neither instruction indices nor jump targets.

## Initializers, bounds and callbacks

[Initializer syntax](../../internal/parse/initializer.go) records lists,
member designators, index expressions and nested braces. The
[layout visitor](../../internal/ir/aggregate.go) matches that tree against the
destination type. It plans writes for explicit values and omitted elements.
For example, `int a[3] = { [2] = n };` needs a read of `n` and zeroes for
the other two elements. [Local lowering](../../internal/ir/initialize.go)
emits the stores. Static arithmetic initializers use the target constant
evaluator.

The plan tracks the highest initialized subobject independently of
surviving writes. A designated empty row can determine the outer bound.
A write carries an omitted zero, a source value or a known byte. Decoded
bytes retain their originating string token and identify a terminating
zero separately from an embedded zero. Compact overridden writes before
checking surviving expressions. Only checked expressions reach local
lowering, which emits known bytes as integer constants. Static data uses
the bytes directly subject to [table range checks](../../internal/ir/table.go).

[Array bounds](../../internal/ir/bound.go) carry either a fixed count or a
checked expression. The [shape plan](../../internal/ir/vla.go) gives dynamic
dimensions names before lowering. In `int a[n++][2];` the declaration
evaluates `n++` once. Subsequent row accesses and `sizeof a` use the
captured shape. Parameter checking makes each adjusted parameter and its
row shape available to subsequent parameter bounds. Lowering evaluates
the bounds of a function definition on entry in declaration order.
Prototype bounds contribute no runtime effects.

[Typeof checking](../../internal/ir/typeof.go) uses the source type before array or function conversion. A saved dimension
tracks the element count as well as the byte stride. This lets
`typeof(a) b;` reuse the bounds of a VLA without repeating their expressions.
The checker attaches operand evaluations and new bound calculations to
the specifier. Lowering runs them once for the whole declaration, before
any initializer. An enclosing unevaluated expression discards that work.

[Generic selection](../../internal/ir/generic.go) uses the source type of
the controlling expression. Only the selected association contributes
runtime effects. Ordinary expression checking resolves function designators,
callback slots and indirect calls. [Callback lowering](../../internal/ir/callback_expr.go)
records target IDs and aliases for whole-program analysis.

## Checking the phase boundary

A successful parse establishes syntax. The frontend still has to check
the target's type and storage constraints. For example, parsing a function
pointer declarator does not establish that its calling convention is
supported. [Inline assembly](../../internal/parse/assembly.go) has its own
operand grammar. [Atomic operations](../../internal/ir/atomic_expr.go)
use ordinary call syntax and a checked plan that evaluates arguments
before entering the critical section.

The [parser corpus](../../internal/parse/corpus_test.go) exercises preprocessed
benchmarks and compiler fixtures with recovery disabled. The
[detached compilation test](../../internal/ir/detached_test.go) clears the
lexer input, checks two units repeatedly under both pointer models,
compares tree snapshots and destroys the syntax before lowering and
running the program. [Boundary tests](../../internal/ir/boundary_test.go)
check Go types and imports, including negative fixtures for synthesized
syntax, rewriting, parser entry points and syntax access during lowering.

Measure parsing through IR construction for strings of several sizes with
`go test ./internal/ir -run '^$' -bench FrontendStrings -benchmem`.

When extending the grammar, add a [parser test](../../internal/parse/parser_test.go)
and a [phase-specific test](../../internal/ir/expression_tree_test.go)
as well as a compiled regression. Check that name resolution produces
checked nodes without emitting instructions or registering callback targets.

The [equivalence tests](../../internal/mcs51/checked_equivalence_test.go)
vary the source expression and the destination context independently.
Compile each spelling as a separate linked program. For all 256 byte
inputs, compare each result with a Go calculation that also predicts
side effects. Include a rejection test when changing the pointer depth,
qualifiers or value category must change the answer.

## Composite expressions and callback identity

Check `a[b]` and `b[a]` using the pointer and integer operands of
`*(a+b)`. A row stride includes all dimensions below that pointer.
[Lowering](../../internal/ir/array.go) can combine checked indices into
one displacement for a known array. For example, `m[i][j]` and
`*(*(m+i)+j)` both use the same base and two indices. Each index is
evaluated once. A stored pointer between dimensions requires a load,
so this combination stops at the pointer slot.
[Static addresses](../../internal/ir/static_address.go)
walk the checked location with constant offsets to make relocations.

For an array of records, `a[i]` can start at the named array. In
`(&a[i])[j]`, the base is itself a computed address. Preserve the first
index and its side effects when applying the second. Test both
`(&a[i++])[j].x` and `(*(j + &a[i++])).x` with a negative displacement
that stays inside the array. Check the updated index and the selected
field independently.

For a matrix of function pointers, `&m[i][j]` points to an object,
`m[i][j]` supplies a selector when read and `*m[i][j]` designates a
function. Only the first uses the device's object pointer width.
Track possible targets by storage identity. Elements of one array share
a set, as do copies of a record member. Overlapping union views and
pointers to slots propagate writes in both directions.

[Target analysis](../../internal/ir/callback.go) propagates selectors
through reachable assignments, arguments and results until the sets
stabilize. An explicit function pointer cast preserves the selector.
Give the converted call its own dispatch key and filter targets by the
call signature before building recursion edges. A cast supplies no
argument adaptation. Unevaluated expressions create no calls.

Exercise new combinations in the [simulator matrix](../../internal/mcs51/frontend_types_test.go)
and [constraint tests](../../internal/ir/frontend_types_test.go). Set
`DJNZ51_TEST_CLANG=1` for the portable C11 comparisons.
