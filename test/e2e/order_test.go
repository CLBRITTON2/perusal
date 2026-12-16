//go:build windows

package e2e_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/CLBRITTON2/perusal/test/e2e/testutil"
)

func TestReadingOrder(t *testing.T) {
	t.Run("changesPaneListsDefinitionsBeforeTheirUsesAndTestsLast",
		changesPaneListsDefinitionsBeforeTheirUsesAndTestsLast)
	t.Run("filesOutsideGoCAndCSharpKeepPathOrder", filesOutsideGoCAndCSharpKeepPathOrder)
	t.Run("spaceStagesTheFileUnderTheCursorInTheOrderedList", spaceStagesTheFileUnderTheCursorInTheOrderedList)
	t.Run("anExpandedCommitListsItsFilesInTheSameOrder", anExpandedCommitListsItsFilesInTheSameOrder)
	t.Run("aStashListsItsFilesInTheSameOrder", aStashListsItsFilesInTheSameOrder)
	t.Run("anEditToAModifiedFileReordersTheChanges", anEditToAModifiedFileReordersTheChanges)
}

func changesPaneListsDefinitionsBeforeTheirUsesAndTestsLast(t *testing.T) {
	repository := repositoryWithDependentChanges(t)
	perusal := testutil.StartPerusal(t, repository, 160, 40)
	perusal.WaitForText(t, "?? x.h")

	screen := perusal.WaitForListedPaths(t, readingOrder())

	t.Log(screen)
}

func filesOutsideGoCAndCSharpKeepPathOrder(t *testing.T) {
	repository := testutil.RepositoryWithUnstagedChange(t)
	testutil.WriteFile(t, filepath.Join(repository, "b.md"), "uses notes\n")
	testutil.WriteFile(t, filepath.Join(repository, "a.json"), "{\"b\": 1}\n")
	perusal := testutil.StartPerusal(t, repository, 160, 40)
	perusal.WaitForText(t, "?? b.md")

	screen := perusal.WaitForListedPaths(t, []string{"a.json", "b.md", "notes.txt"})

	t.Log(screen)
}

func spaceStagesTheFileUnderTheCursorInTheOrderedList(t *testing.T) {
	repository := repositoryWithDependentChanges(t)
	perusal := testutil.StartPerusal(t, repository, 160, 40)
	perusal.WaitForText(t, "?? x.h")
	perusal.WaitForListedPaths(t, readingOrder())
	firstOrderScreen := perusal.WaitForText(t, "class Zeta")
	t.Log(firstOrderScreen)
	require.Contains(t, firstOrderScreen, "│▌?? Z.cs")
	perusal.SendKeys(t, "j")
	perusal.WaitForText(t, "class Alpha")

	perusal.SendKeys(t, "\x20")

	screen := perusal.WaitForText(t, "A  A.cs")
	t.Log(screen)
	require.Contains(t, screen, "class Alpha")
	staged := testutil.GitOutput(t, repository, "diff", "--cached", "--name-only")
	require.Equal(t, "A.cs", staged)
	perusal.WaitForListedPaths(t, readingOrder())
}

func anExpandedCommitListsItsFilesInTheSameOrder(t *testing.T) {
	repository := repositoryWithDependentChanges(t)
	testutil.GitOutput(t, repository, "add", "--all")
	testutil.GitOutput(t, repository, "commit", "--message", "Add dependent files")
	commit := testutil.GitOutput(t, repository, "rev-parse", "--short", "HEAD")
	perusal := startPerusalOnTheLog(t, repository)
	perusal.WaitForText(t, "▸ "+commit)

	perusal.SendKeys(t, "\r")

	perusal.WaitForText(t, "▾ "+commit)
	screen := perusal.WaitForListedPaths(t, readingOrder())
	t.Log(screen)
}

func aStashListsItsFilesInTheSameOrder(t *testing.T) {
	repository := repositoryWithDependentChanges(t)
	testutil.GitOutput(t, repository, "add", "--all")
	testutil.GitOutput(t, repository, "stash", "push")
	perusal := testutil.StartPerusal(t, repository, 160, 40)
	perusal.WaitForText(t, "working tree clean")

	perusal.SendKeys(t, "S")

	perusal.WaitForText(t, "WIP on main")
	screen := perusal.WaitForListedPaths(t, readingOrder())
	t.Log(screen)
}

// git status shows both files modified before and after the edit, so only the diff tells that the order changed.
func anEditToAModifiedFileReordersTheChanges(t *testing.T) {
	repository := testutil.RepositoryWithUnstagedChange(t)
	testutil.WriteFile(t, filepath.Join(repository, "a.go"), "package main\n")
	testutil.WriteFile(t, filepath.Join(repository, "b.go"), "package main\n")
	testutil.GitOutput(t, repository, "add", "a.go", "b.go")
	testutil.GitOutput(t, repository, "commit", "--message", "Add sources")
	testutil.WriteFile(t, filepath.Join(repository, "a.go"), "package main\n\nfunc main() {\n\tFoo()\n}\n")
	testutil.WriteFile(t, filepath.Join(repository, "b.go"), "package main\n\nfunc Foo() {\n}\n")
	perusal := testutil.StartPerusal(t, repository, 160, 40)
	perusal.WaitForListedPaths(t, []string{"b.go", "a.go", "notes.txt"})

	testutil.WriteFile(t, filepath.Join(repository, "a.go"), "package main\n\nfunc Bar() {\n}\n")
	testutil.WriteFile(t, filepath.Join(repository, "b.go"), "package main\n\nfunc Foo() {\n\tBar()\n}\n")

	screen := perusal.WaitForListedPaths(t, []string{"a.go", "b.go", "notes.txt"})
	t.Log(screen)
}

// In path order, the definitions in c/y.go, x.h and Z.cs come after the files that use them.
func repositoryWithDependentChanges(t *testing.T) string {
	t.Helper()
	repository := testutil.RepositoryWithUnstagedChange(t)
	testutil.WriteFile(t, filepath.Join(repository, "go.mod"), "module demo\n\ngo 1.24\n")
	testutil.WriteFile(t, filepath.Join(repository, "b.go"), "package main\n\nfunc main() {\n}\n")
	testutil.WriteFile(t, filepath.Join(repository, "x.c"), "#include \"x.h\"\n\nint x_old(void) { return 0; }\n")
	testutil.GitOutput(t, repository, "add", "go.mod", "b.go", "x.c")
	testutil.GitOutput(t, repository, "commit", "--message", "Add sources")
	writeFileInFolder(t, filepath.Join(repository, "a", "z.go"), "package a\n\nfunc Zed() int {\n\treturn 1\n}\n")
	writeFileInFolder(t, filepath.Join(repository, "c", "y.go"), "package c\n\nfunc Why() int {\n\treturn 2\n}\n")
	testutil.WriteFile(t, filepath.Join(repository, "b.go"), "package main\n\nimport (\n\t\"demo/a\"\n\t\"demo/c\"\n)\n\n"+
		"func main() {\n\t_ = a.Zed() + c.Why()\n}\n")
	testutil.WriteFile(t, filepath.Join(repository, "b_test.go"), "package main\n\nimport \"testing\"\n\n"+
		"func TestMain(t *testing.T) {\n\tmain()\n}\n")
	testutil.WriteFile(t, filepath.Join(repository, "x.h"), "#ifndef X_H\n#define X_H\nint x_count(int n);\n#endif\n")
	testutil.WriteFile(t, filepath.Join(repository, "x.c"), "#include \"x.h\"\n\nint x_old(void) { return 0; }\n\n"+
		"int x_count(int n)\n{\n    return n + 1;\n}\n")
	testutil.WriteFile(t, filepath.Join(repository, "a.c"), "#include \"x.h\"\n\nint run(void)\n{\n"+
		"    return x_count(2);\n}\n")
	testutil.WriteFile(t, filepath.Join(repository, "Z.cs"), "class Zeta\n{\n    public int Compute(int a) { return a; }\n}\n")
	testutil.WriteFile(t, filepath.Join(repository, "A.cs"), "class Alpha\n{\n    void Run() { new Zeta().Compute(1); }\n}\n")
	return repository
}

func readingOrder() []string {
	return []string{"Z.cs", "A.cs", "a/z.go", "c/y.go", "b.go", "notes.txt", "x.h", "x.c", "a.c", "b_test.go"}
}

func writeFileInFolder(t *testing.T, path string, content string) {
	t.Helper()
	err := os.MkdirAll(filepath.Dir(path), 0o700)
	require.NoError(t, err)
	testutil.WriteFile(t, path, content)
}
