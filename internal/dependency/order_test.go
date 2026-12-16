package dependency

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/CLBRITTON2/perusal/internal/diff"
)

func TestReadingOrder(t *testing.T) {
	t.Run("aFileComesBeforeTheFileThatCallsWhatItDefines", aFileComesBeforeTheFileThatCallsWhatItDefines)
	t.Run("aHeaderComesBeforeItsBodyAndTheBodyBeforeItsCaller", aHeaderComesBeforeItsBodyAndTheBodyBeforeItsCaller)
	t.Run("tiedFilesKeepPathOrder", tiedFilesKeepPathOrder)
	t.Run("filesInACycleKeepPathOrderWhereTheFirstWouldGo", filesInACycleKeepPathOrderWhereTheFirstWouldGo)
	t.Run("testFilesGoLastInPathOrder", testFilesGoLastInPathOrder)
	t.Run("filesInOtherLanguagesKeepPathOrder", filesInOtherLanguagesKeepPathOrder)
	t.Run("aDeletedFileHasNoEdges", aDeletedFileHasNoEdges)
	t.Run("aNameOnAnUnchangedLineIsNoUse", aNameOnAnUnchangedLineIsNoUse)
}

func aFileComesBeforeTheFileThatCallsWhatItDefines(t *testing.T) {
	caller := FileWithEveryLineAdded("b.go", "package b\n\nfunc Run() { z.Build() }\n")
	defining := FileWithEveryLineAdded("a/z.go", "package z\n\nfunc Build() {}\n")

	order, orderErr := ReadingOrder([]File{defining, caller})
	require.NoError(t, orderErr)
	require.Equal(t, []int{0, 1}, order)

	reversed, reversedErr := ReadingOrder([]File{caller, defining})
	require.NoError(t, reversedErr)
	require.Equal(t, []int{1, 0}, reversed)
}

func aHeaderComesBeforeItsBodyAndTheBodyBeforeItsCaller(t *testing.T) {
	caller := FileWithEveryLineAdded("a.c", "void run(void) { x_init(1); }\n")
	body := FileWithEveryLineAdded("x.c", "#include \"x.h\"\nint x_init(int n) {\n    return n;\n}\n")
	header := FileWithEveryLineAdded("x.h", "int x_init(int n);\n")

	order, orderErr := ReadingOrder([]File{caller, body, header})
	require.NoError(t, orderErr)
	require.Equal(t, []int{2, 1, 0}, order)
}

func tiedFilesKeepPathOrder(t *testing.T) {
	first := FileWithEveryLineAdded("a.go", "package p\n\nfunc A() {}\n")
	second := FileWithEveryLineAdded("b.go", "package p\n\nfunc B() { C() }\n")
	third := FileWithEveryLineAdded("c.go", "package p\n\nfunc C() {}\n")

	order, orderErr := ReadingOrder([]File{first, second, third})
	require.NoError(t, orderErr)
	require.Equal(t, []int{0, 2, 1}, order)
}

func filesInACycleKeepPathOrderWhereTheFirstWouldGo(t *testing.T) {
	cycleFirst := FileWithEveryLineAdded("b.go", "package p\n\nfunc B() { D() }\n")
	defining := FileWithEveryLineAdded("c.go", "package p\n\nfunc C() {}\n")
	cycleSecond := FileWithEveryLineAdded("d.go", "package p\n\nfunc D() { B(); C() }\n")
	unrelated := FileWithEveryLineAdded("a.go", "package p\n\nfunc A() {}\n")

	order, orderErr := ReadingOrder([]File{unrelated, cycleFirst, defining, cycleSecond})
	require.NoError(t, orderErr)
	require.Equal(t, []int{0, 2, 1, 3}, order)
}

func testFilesGoLastInPathOrder(t *testing.T) {
	goTest := FileWithEveryLineAdded("a_test.go", "package p\n\nfunc TestA() { A() }\n")
	defining := FileWithEveryLineAdded("b.go", "package p\n\nfunc A() {}\n")
	csharpTest := FileWithEveryLineAdded("App.Tests/ZTest.cs", "class ZTest {}\n")
	cTest := FileWithEveryLineAdded("tests/x_test.c", "int main(void) { return 0; }\n")
	caller := FileWithEveryLineAdded("c.go", "package p\n\nfunc C() { A() }\n")

	order, orderErr := ReadingOrder([]File{goTest, csharpTest, defining, caller, cTest})
	require.NoError(t, orderErr)
	require.Equal(t, []int{2, 3, 0, 1, 4}, order)
}

func filesInOtherLanguagesKeepPathOrder(t *testing.T) {
	readme := FileWithEveryLineAdded("README.md", "Run Build first.\n")
	script := FileWithEveryLineAdded("build.py", "def Build():\n    pass\n")
	config := FileWithEveryLineAdded("config.json", "{\"Build\": true}\n")

	order, orderErr := ReadingOrder([]File{readme, script, config})
	require.NoError(t, orderErr)
	require.Equal(t, []int{0, 1, 2}, order)
}

func aDeletedFileHasNoEdges(t *testing.T) {
	caller := FileWithEveryLineAdded("a.go", "package p\n\nfunc A() { Gone() }\n")
	deleted := FileFromDiff("b.go", diff.FileDiff{Change: diff.FileDeleted, Hunks: []diff.Hunk{{
		Header: "@@ -1,3 +0,0 @@",
		Rows: []diff.Row{
			{Old: diff.Line{Kind: diff.LineRemoved, Number: 1, Text: "func Gone() {}"},
				New: diff.Line{Kind: diff.LineBlank}},
		},
	}}})

	order, orderErr := ReadingOrder([]File{caller, deleted})
	require.NoError(t, orderErr)
	require.Equal(t, []int{0, 1}, order)
}

func aNameOnAnUnchangedLineIsNoUse(t *testing.T) {
	caller := File{Path: "a.go", Lines: []string{"package p", "", "func A() { B() }", "func A2() {}"},
		Added: map[int]bool{4: true}}
	defining := FileWithEveryLineAdded("b.go", "package p\n\nfunc B() {}\n")

	order, orderErr := ReadingOrder([]File{caller, defining})
	require.NoError(t, orderErr)
	require.Equal(t, []int{0, 1}, order)
}
