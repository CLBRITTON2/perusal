package dependency

import (
	"regexp"

	"github.com/alecthomas/chroma/v2"
)

// chroma's C lexer gives a directive's # its own token and the rest of the line another.
var defineDirective = regexp.MustCompile(`^\s*define\s+([A-Za-z_]\w*)`)

// cDefinitions works on chroma's tokens, which tag a call and a function definition the same (NameFunction).
func cDefinitions(file source) ([]definition, error) {
	definitions := []definition{}
	for _, lexed := range file.tokens {
		if lexed.kind != chroma.CommentPreproc {
			continue
		}
		if match := defineDirective.FindStringSubmatchIndex(lexed.text); match != nil {
			at := position{line: lexed.at.line, column: lexed.at.column + match[2]}
			definitions = append(definitions, definition{name: lexed.text[match[2]:match[3]], at: at,
				lines: lineRange{first: at.line, last: at.line}})
		}
	}
	code := codeTokens(file.tokens)
	for index, lexed := range code {
		switch {
		case isKeyword(lexed, "typedef"):
			if name := typedefNameIndex(code, index); name >= 0 {
				definitions = append(definitions, nameDefinition(code[name]))
			}
		case isKeyword(lexed, "struct", "enum", "union") && index+2 < len(code) && isName(code[index+1]) &&
			isPunctuation(code[index+2], "{"):
			definitions = append(definitions, nameDefinition(code[index+1]))
		case isName(lexed) && index+1 < len(code) && isPunctuation(code[index+1], "("):
			closing := closingIndex(code, index+1)
			if closing < 0 || closing+1 >= len(code) {
				continue
			}
			switch {
			case isPunctuation(code[closing+1], "{"):
				definitions = append(definitions, nameDefinition(lexed))
			case isPunctuation(code[closing+1], ";") && startsStatement(code, index):
				prototype := nameDefinition(lexed)
				prototype.declarationOnly = true
				definitions = append(definitions, prototype)
			}
		}
	}
	return definitions, nil
}

// typedefNameIndex is the index of the last name before the typedef's ;, or of the name inside (* ) for a function
// pointer type, or -1 when the file ends first.
func typedefNameIndex(code []token, typedef int) int {
	name := -1
	braces := 0
	parentheses := 0
	for index := typedef + 1; index < len(code); index++ {
		lexed := code[index]
		switch {
		case isPunctuation(lexed, "{"):
			braces++
		case isPunctuation(lexed, "}"):
			braces--
		case braces > 0:
		case isPunctuation(lexed, ";"):
			return name
		case isPunctuation(lexed, "(") && index+2 < len(code) && isPunctuation(code[index+1], "*") &&
			isIdentifier(code[index+2]):
			return index + 2
		case isPunctuation(lexed, "("):
			parentheses++
		case isPunctuation(lexed, ")"):
			parentheses--
		case parentheses == 0 && isIdentifier(lexed):
			name = index
		}
	}
	return -1
}

// startsStatement reports whether only a return type and storage words come between the previous statement and the
// name at index, which a prototype has and a call statement such as foo(x); does not.
func startsStatement(code []token, index int) bool {
	typeTokens := 0
	for before := index - 1; before >= 0; before-- {
		lexed := code[before]
		switch {
		case isPunctuation(lexed, ";") || isPunctuation(lexed, "{") || isPunctuation(lexed, "}"):
			return typeTokens > 0
		case isIdentifier(lexed) || isPunctuation(lexed, "*") ||
			isKeyword(lexed, "static", "extern", "inline", "const", "volatile", "struct", "enum", "union", "signed",
				"unsigned"):
			typeTokens++
		default:
			return false
		}
	}
	return typeTokens > 0
}
