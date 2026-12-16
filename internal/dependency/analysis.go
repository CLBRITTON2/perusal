package dependency

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
)

// fileAnalysis holds the names a file's added lines define, with a body or only declared, and the names they use.
type fileAnalysis struct {
	bodies       map[string]bool
	declarations map[string]bool
	uses         map[string]bool
}

type position struct {
	line   int
	column int
}

type lineRange struct {
	first int
	last  int
}

// A definition counts when an added line falls in lines. DeclarationOnly marks a C prototype.
type definition struct {
	name            string
	at              position
	lines           lineRange
	declarationOnly bool
}

// token is a lexed token that is not whitespace, at its 1-based line and byte column.
type token struct {
	kind            chroma.TokenType
	text            string
	at              position
	touchesPrevious bool
}

type source struct {
	content string
	tokens  []token
}

type language struct {
	lexer           chroma.Lexer
	findDefinitions func(source) ([]definition, error)
}

var languages = map[string]language{
	".go": {lexer: lexers.Get("go"), findDefinitions: goDefinitions},
	".c":  {lexer: lexers.Get("c"), findDefinitions: cDefinitions},
	".h":  {lexer: lexers.Get("c"), findDefinitions: cDefinitions},
	".cs": {lexer: lexers.Get("c#"), findDefinitions: csharpDefinitions},
}

// analyze leaves a file in another language, or one whose definitions cannot be found, with no names.
func analyze(file File) (fileAnalysis, error) {
	analysis := fileAnalysis{bodies: map[string]bool{}, declarations: map[string]bool{}, uses: map[string]bool{}}
	fileLanguage, supported := languages[path.Ext(file.Path)]
	if !supported || len(file.Lines) == 0 {
		return analysis, nil
	}
	content := strings.Join(file.Lines, "\n")
	tokens, err := lex(fileLanguage.lexer, content)
	if err != nil {
		return analysis, fmt.Errorf("analyze %s: %w", file.Path, err)
	}
	definitions, err := fileLanguage.findDefinitions(source{content: content, tokens: tokens})
	if errors.Is(err, errUnparsable) {
		return analysis, nil
	}
	if err != nil {
		return analysis, fmt.Errorf("analyze %s: %w", file.Path, err)
	}
	definitionTokens := map[position]bool{}
	for _, defined := range definitions {
		definitionTokens[defined.at] = true
		if !addsLineIn(file, defined.lines) {
			continue
		}
		if defined.declarationOnly {
			analysis.declarations[defined.name] = true
		} else {
			analysis.bodies[defined.name] = true
		}
	}
	for name := range analysis.bodies {
		delete(analysis.declarations, name)
	}
	for _, lexed := range tokens {
		if isIdentifier(lexed) && file.Added[lexed.at.line] && !definitionTokens[lexed.at] {
			analysis.uses[lexed.text] = true
		}
	}
	return analysis, nil
}

func addsLineIn(file File, lines lineRange) bool {
	for line := lines.first; line <= lines.last; line++ {
		if file.Added[line] {
			return true
		}
	}
	return false
}

// lex keeps comments and strings as their own tokens, so they never read as identifiers.
func lex(lexer chroma.Lexer, content string) ([]token, error) {
	iterator, err := lexer.Tokenise(&chroma.TokeniseOptions{State: "root", EnsureLF: false}, content)
	if err != nil {
		return nil, fmt.Errorf("tokenise: %w", err)
	}
	tokens := []token{}
	at := position{line: 1, column: 1}
	previousEnd := position{}
	for _, lexed := range iterator.Tokens() {
		if strings.TrimSpace(lexed.Value) != "" {
			tokens = append(tokens, token{kind: lexed.Type, text: lexed.Value, at: at, touchesPrevious: at == previousEnd})
		}
		lines := strings.Split(lexed.Value, "\n")
		if len(lines) > 1 {
			at = position{line: at.line + len(lines) - 1, column: 1}
		}
		at.column += len(lines[len(lines)-1])
		previousEnd = at
	}
	return tokens, nil
}

// isIdentifier counts chroma's type keywords too, since its C lexer tags a typedef name ending in _t as one.
func isIdentifier(lexed token) bool {
	return lexed.kind.InCategory(chroma.Name) || lexed.kind == chroma.KeywordType
}

func isName(lexed token) bool {
	return lexed.kind.InCategory(chroma.Name)
}

func isKeyword(lexed token, words ...string) bool {
	return lexed.kind.InCategory(chroma.Keyword) && slices.Contains(words, lexed.text)
}

func isPunctuation(lexed token, text string) bool {
	return (lexed.kind.InCategory(chroma.Punctuation) || lexed.kind.InCategory(chroma.Operator)) && lexed.text == text
}

// codeTokens drops comments and preprocessor lines, which chroma tags as comments.
func codeTokens(tokens []token) []token {
	code := []token{}
	for _, lexed := range tokens {
		if !lexed.kind.InCategory(chroma.Comment) {
			code = append(code, lexed)
		}
	}
	return code
}

// closingIndex is the index of the ) or } that closes the opener at open, or -1 when the file ends first.
func closingIndex(code []token, open int) int {
	opener := code[open].text
	closer := map[string]string{"(": ")", "{": "}"}[opener]
	depth := 0
	for index := open; index < len(code); index++ {
		switch {
		case isPunctuation(code[index], opener):
			depth++
		case isPunctuation(code[index], closer):
			depth--
			if depth == 0 {
				return index
			}
		}
	}
	return -1
}

func nameDefinition(lexed token) definition {
	return definition{name: lexed.text, at: lexed.at, lines: lineRange{first: lexed.at.line, last: lexed.at.line}}
}
