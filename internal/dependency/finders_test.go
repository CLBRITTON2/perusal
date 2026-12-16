package dependency

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGoDefinitions(t *testing.T) {
	t.Run("funcsMethodsTypesConstsAndVarsAreDefined", funcsMethodsTypesConstsAndVarsAreDefined)
	t.Run("aDeclarationCountsWhenAnAddedLineFallsInItsSpan", aDeclarationCountsWhenAnAddedLineFallsInItsSpan)
	t.Run("aGoParseErrorLeavesNoNames", aGoParseErrorLeavesNoNames)
	t.Run("commentsAndStringsAreNoUses", commentsAndStringsAreNoUses)
}

func funcsMethodsTypesConstsAndVarsAreDefined(t *testing.T) {
	file := FileWithEveryLineAdded("z.go", "package z\n\ntype Thing struct{ N int }\n\n"+
		"func NewThing() *Thing { return &Thing{} }\n\nfunc (t *Thing) Double() int { return t.N * 2 }\n\n"+
		"const (\n\tLimit = 3\n\tFloor = 1\n)\n\nvar Default, Backup = NewThing(), NewThing()\n")

	analysis, err := analyze(file)
	require.NoError(t, err)
	defined := sortedNames(analysis.bodies)
	require.Equal(t, []string{"Backup", "Default", "Double", "Floor", "Limit", "NewThing", "Thing"}, defined)
}

func aDeclarationCountsWhenAnAddedLineFallsInItsSpan(t *testing.T) {
	file := File{Path: "z.go", Lines: []string{"package z", "", "func Build() {", "\treturn", "}", "",
		"const (", "\tLimit = 3", "\tFloor = 1", ")"}, Added: map[int]bool{4: true, 9: true}}

	analysis, err := analyze(file)
	require.NoError(t, err)
	defined := sortedNames(analysis.bodies)
	require.Equal(t, []string{"Build", "Floor"}, defined)
}

func aGoParseErrorLeavesNoNames(t *testing.T) {
	file := FileWithEveryLineAdded("z.go", "package z\n\nfunc Build( {\n\tUse()\n}\n")

	analysis, err := analyze(file)
	require.NoError(t, err)
	require.Empty(t, analysis.bodies)
	require.Empty(t, analysis.uses)
}

func commentsAndStringsAreNoUses(t *testing.T) {
	file := FileWithEveryLineAdded("z.go", "package z\n\n// Hidden is mentioned here.\n"+
		"func Build() string { return \"Quoted\" + Called() }\n")

	analysis, err := analyze(file)
	require.NoError(t, err)
	require.True(t, analysis.uses["Called"])
	require.False(t, analysis.uses["Hidden"])
	require.False(t, analysis.uses["Quoted"])
	require.False(t, analysis.uses["Build"])
}

func TestCDefinitions(t *testing.T) {
	t.Run("aFunctionFollowedByItsBodyIsDefined", aFunctionFollowedByItsBodyIsDefined)
	t.Run("aPrototypeIsOnlyDeclared", aPrototypeIsOnlyDeclared)
	t.Run("aCallStatementIsNoPrototype", aCallStatementIsNoPrototype)
	t.Run("definesStructsEnumsUnionsAndTypedefsAreDefined", definesStructsEnumsUnionsAndTypedefsAreDefined)
}

func aFunctionFollowedByItsBodyIsDefined(t *testing.T) {
	file := FileWithEveryLineAdded("x.c", "static int\nadd(int a,\n    int b)\n{\n    if (check(a)) { return 1; }\n"+
		"    return a + b;\n}\n")

	analysis, err := analyze(file)
	require.NoError(t, err)
	defined := sortedNames(analysis.bodies)
	require.Equal(t, []string{"add"}, defined)
	require.True(t, analysis.uses["check"])
}

func aPrototypeIsOnlyDeclared(t *testing.T) {
	file := FileWithEveryLineAdded("x.h", "#include <stdio.h>\nextern \"C\" {\nZITI_FUNC int x_init(const char *name);\n"+
		"static const char *x_name(struct point *p);\n}\n")

	analysis, err := analyze(file)
	require.NoError(t, err)
	declared := sortedNames(analysis.declarations)
	require.Equal(t, []string{"x_init", "x_name"}, declared)
	require.Empty(t, analysis.bodies)
}

func aCallStatementIsNoPrototype(t *testing.T) {
	file := FileWithEveryLineAdded("a.c", "void run(void) {\n    x_init(NULL);\n    total = x_count(2);\n"+
		"    return x_done();\n}\n")

	analysis, err := analyze(file)
	require.NoError(t, err)
	defined := sortedNames(analysis.bodies)
	require.Equal(t, []string{"run"}, defined)
	require.Empty(t, analysis.declarations)
	require.True(t, analysis.uses["x_init"])
}

func definesStructsEnumsUnionsAndTypedefsAreDefined(t *testing.T) {
	file := FileWithEveryLineAdded("x.h", "#define MAX_SIZE 10\n#  define SQUARE(x) ((x)*(x))\n"+
		"typedef struct node { int v; } node_t;\ntypedef unsigned long counter;\nstruct point { int x; };\n"+
		"enum color { RED };\nunion value { int i; };\ntypedef void (*callback_fn)(int code);\n")

	analysis, err := analyze(file)
	require.NoError(t, err)
	defined := sortedNames(analysis.bodies)
	require.Equal(t, []string{"MAX_SIZE", "SQUARE", "callback_fn", "color", "counter", "node", "node_t", "point",
		"value"}, defined)
}

func TestCSharpDefinitions(t *testing.T) {
	t.Run("typesMethodsAndPropertiesAreDefined", typesMethodsAndPropertiesAreDefined)
	t.Run("callsAndConstructorsAreNoMethods", callsAndConstructorsAreNoMethods)
}

func typesMethodsAndPropertiesAreDefined(t *testing.T) {
	file := FileWithEveryLineAdded("Z.cs", "namespace Demo\n{\n    public class Zeta\n    {\n"+
		"        public int Count { get; set; }\n        public string Label { init => label = value; }\n"+
		"        private static List<string> Compute(int a) { return Helper(a); }\n"+
		"        public Task<int> RunAsync() => Compute(1);\n        void Plain() { }\n    }\n"+
		"    public record Point(int X);\n    interface IShape { void Draw(); }\n    enum Color { Red }\n"+
		"    struct Size { }\n}\n")

	analysis, err := analyze(file)
	require.NoError(t, err)
	defined := sortedNames(analysis.bodies)
	require.Equal(t, []string{"Color", "Compute", "Count", "IShape", "Label", "Plain", "Point", "RunAsync", "Size",
		"Zeta"}, defined)
	require.True(t, analysis.uses["Helper"])
}

func callsAndConstructorsAreNoMethods(t *testing.T) {
	file := FileWithEveryLineAdded("A.cs", "class A\n{\n    public A(int a) { }\n    void Run()\n    {\n"+
		"        if (Check(1)) { }\n        var made = new Maker(2) { Size = 1 };\n        Zeta.Compute(3);\n    }\n}\n")

	analysis, err := analyze(file)
	require.NoError(t, err)
	defined := sortedNames(analysis.bodies)
	require.Equal(t, []string{"A", "Run"}, defined)
	require.True(t, analysis.uses["Compute"])
}

func sortedNames(names map[string]bool) []string {
	sorted := []string{}
	for name := range names {
		sorted = append(sorted, name)
	}
	slices.Sort(sorted)
	return sorted
}
