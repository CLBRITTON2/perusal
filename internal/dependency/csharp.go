package dependency

import (
	"github.com/alecthomas/chroma/v2"
)

// csharpDefinitions works on chroma's tokens, which tag a type's name (NameClass) but not a method's or property's.
func csharpDefinitions(file source) ([]definition, error) {
	definitions := []definition{}
	code := codeTokens(file.tokens)
	for index, lexed := range code {
		switch {
		case isKeyword(lexed, "class", "struct", "record", "interface", "enum") && index+1 < len(code) &&
			isName(code[index+1]):
			definitions = append(definitions, nameDefinition(code[index+1]))
		case isName(lexed) && index+2 < len(code) && isPunctuation(code[index+1], "{") &&
			isKeyword(code[index+2], "get", "set", "init"):
			definitions = append(definitions, nameDefinition(lexed))
		case isName(lexed) && index > 0 && isCSharpType(code[index-1]) && index+1 < len(code) &&
			isPunctuation(code[index+1], "("):
			closing := closingIndex(code, index+1)
			if closing >= 0 && startsMethodBody(code, closing+1) {
				definitions = append(definitions, nameDefinition(lexed))
			}
		}
	}
	return definitions, nil
}

// isCSharpType reports whether lexed can end a return type: a name, a type keyword, void, or the >, ] or ? that closes
// a generic, array or nullable type.
func isCSharpType(lexed token) bool {
	return isName(lexed) || lexed.kind == chroma.KeywordType || isKeyword(lexed, "void") ||
		isPunctuation(lexed, ">") || isPunctuation(lexed, "]") || isPunctuation(lexed, "?")
}

// startsMethodBody reports whether a { or an => starts at index. chroma lexes => as = then >.
func startsMethodBody(code []token, index int) bool {
	if index >= len(code) {
		return false
	}
	if isPunctuation(code[index], "{") {
		return true
	}
	return isPunctuation(code[index], "=") && index+1 < len(code) && isPunctuation(code[index+1], ">") &&
		code[index+1].touchesPrevious
}
