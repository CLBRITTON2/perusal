// Package dependency orders changed files so a file comes before the files that use what it defines.
package dependency

import (
	"path"
	"slices"
	"strings"

	"github.com/CLBRITTON2/perusal/internal/diff"
)

// File is a changed file as the reading order sees it: its new content by line, and the 1-based numbers of the lines
// its diff adds. A deleted or binary file has no lines.
type File struct {
	Path  string
	Lines []string
	Added map[int]bool
}

// EmptyFile is a file with no lines to define or use a name, as a deleted or binary one.
func EmptyFile(filePath string) File {
	return File{Path: filePath, Lines: []string{}, Added: map[int]bool{}}
}

// FileFromDiff takes the new side of fileDiff. Lines no hunk shows stay empty, so only a whole file diff gives the
// definition finders the file as it is.
func FileFromDiff(filePath string, fileDiff diff.FileDiff) File {
	file := EmptyFile(filePath)
	if fileDiff.Binary {
		return file
	}
	for _, hunk := range fileDiff.Hunks {
		for _, row := range hunk.Rows {
			if row.New.Kind == diff.LineBlank {
				continue
			}
			for len(file.Lines) < row.New.Number {
				file.Lines = append(file.Lines, "")
			}
			file.Lines[row.New.Number-1] = row.New.Text
			if row.New.Kind == diff.LineAdded {
				file.Added[row.New.Number] = true
			}
		}
	}
	return file
}

// FileWithEveryLineAdded is an untracked file, which a diff shows as all added. Content holding a NUL byte is binary.
func FileWithEveryLineAdded(filePath string, content string) File {
	file := EmptyFile(filePath)
	if content == "" || strings.ContainsRune(content, 0) {
		return file
	}
	file.Lines = strings.Split(strings.TrimSuffix(content, "\n"), "\n")
	for number := range len(file.Lines) {
		file.Added[number+1] = true
	}
	return file
}

// ReadingOrder takes files in path order, and ties, the files of a cycle and the test files keep that order.
func ReadingOrder(files []File) ([]int, error) {
	tests := []int{}
	sources := []int{}
	for index, file := range files {
		if isTestFile(file.Path) {
			tests = append(tests, index)
		} else {
			sources = append(sources, index)
		}
	}
	analyses := map[int]fileAnalysis{}
	for _, index := range sources {
		analysis, err := analyze(files[index])
		if err != nil {
			return nil, err
		}
		analyses[index] = analysis
	}
	return slices.Concat(sortedByDependency(sources, dependencyEdges(sources, analyses)), tests), nil
}

func isTestFile(filePath string) bool {
	folders := strings.Split(path.Dir(filePath), "/")
	switch path.Ext(filePath) {
	case ".go":
		return strings.HasSuffix(filePath, "_test.go")
	case ".cs":
		return slices.ContainsFunc(folders, func(folder string) bool {
			return strings.HasSuffix(folder, "Tests") || strings.HasSuffix(folder, "Test")
		})
	case ".c", ".h":
		return slices.Contains(folders, "test") || slices.Contains(folders, "tests")
	}
	return false
}

// edgeSet maps each file to the files that must come after it.
type edgeSet map[int]map[int]bool

func (e edgeSet) add(before int, after int) {
	if before == after {
		return
	}
	if e[before] == nil {
		e[before] = map[int]bool{}
	}
	e[before][after] = true
}

func dependencyEdges(sources []int, analyses map[int]fileAnalysis) edgeSet {
	edges := edgeSet{}
	definers := map[string][]int{}
	for _, index := range sources {
		for name := range analyses[index].bodies {
			definers[name] = append(definers[name], index)
		}
		for name := range analyses[index].declarations {
			definers[name] = append(definers[name], index)
		}
	}
	for _, user := range sources {
		for name := range analyses[user].uses {
			for _, definer := range definers[name] {
				edges.add(definer, user)
			}
		}
	}
	for _, declarer := range sources {
		for name := range analyses[declarer].declarations {
			for _, definer := range definers[name] {
				if analyses[definer].bodies[name] {
					edges.add(declarer, definer)
				}
			}
		}
	}
	return edges
}

// sortedByDependency places the files of a cycle as one group where its first file would go.
func sortedByDependency(sources []int, edges edgeSet) []int {
	groups := stronglyConnectedGroups(sources, edges)
	groupOf := map[int]int{}
	for group, members := range groups {
		for _, member := range members {
			groupOf[member] = group
		}
	}
	groupEdges := edgeSet{}
	for group, members := range groups {
		for _, member := range members {
			for after := range edges[member] {
				groupEdges.add(group, groupOf[after])
			}
		}
	}
	waitingOn := make([]int, len(groups))
	for _, afters := range groupEdges {
		for after := range afters {
			waitingOn[after]++
		}
	}
	ready := []int{}
	for group := range groups {
		if waitingOn[group] == 0 {
			ready = append(ready, group)
		}
	}
	sorted := []int{}
	for len(ready) > 0 {
		next := 0
		for index, group := range ready {
			if groups[group][0] < groups[ready[next]][0] {
				next = index
			}
		}
		group := ready[next]
		ready = slices.Delete(ready, next, next+1)
		sorted = append(sorted, groups[group]...)
		for after := range groupEdges[group] {
			waitingOn[after]--
			if waitingOn[after] == 0 {
				ready = append(ready, after)
			}
		}
	}
	return sorted
}

// stronglyConnectedGroups is Tarjan's algorithm. Each group lists its files ascending.
func stronglyConnectedGroups(sources []int, edges edgeSet) [][]int {
	search := tarjanSearch{edges: edges, order: map[int]int{}, lowest: map[int]int{}, onStack: map[int]bool{},
		stack: []int{}, groups: [][]int{}}
	for _, source := range sources {
		if _, visited := search.order[source]; !visited {
			search.visit(source)
		}
	}
	return search.groups
}

type tarjanSearch struct {
	edges   edgeSet
	order   map[int]int
	lowest  map[int]int
	onStack map[int]bool
	stack   []int
	groups  [][]int
}

func (s *tarjanSearch) visit(file int) {
	s.order[file] = len(s.order)
	s.lowest[file] = s.order[file]
	s.stack = append(s.stack, file)
	s.onStack[file] = true
	for after := range s.edges[file] {
		if _, visited := s.order[after]; !visited {
			s.visit(after)
			s.lowest[file] = min(s.lowest[file], s.lowest[after])
		} else if s.onStack[after] {
			s.lowest[file] = min(s.lowest[file], s.order[after])
		}
	}
	if s.lowest[file] != s.order[file] {
		return
	}
	group := []int{}
	for {
		top := s.stack[len(s.stack)-1]
		s.stack = s.stack[:len(s.stack)-1]
		s.onStack[top] = false
		group = append(group, top)
		if top == file {
			break
		}
	}
	slices.Sort(group)
	s.groups = append(s.groups, group)
}
