/*
Copyright 2026 Adegoke Adewoye. All rights reserved.
*/

package platform

import (
	"errors"
	"strings"
)

// SplitCommandLine splits a start command the way a shell splits words: on spaces, with 'single' and "double" quotes
// and a backslash keeping a space in one word. It runs no shell: $, *, and ; stay as they are.
func SplitCommandLine(line string) ([]string, error) {
	var words []string
	var word strings.Builder
	inWord, quote, escaped := false, rune(0), false
	for _, r := range line {
		switch {
		case escaped:
			word.WriteRune(r)
			escaped = false
		case quote == '\'':
			if r == '\'' {
				quote = 0
			} else {
				word.WriteRune(r)
			}
		case r == '\\':
			escaped, inWord = true, true
		case quote == '"':
			if r == '"' {
				quote = 0
			} else {
				word.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote, inWord = r, true
		case r == ' ' || r == '\t' || r == '\n' || r == '\r':
			if inWord {
				words = append(words, word.String())
				word.Reset()
				inWord = false
			}
		default:
			word.WriteRune(r)
			inWord = true
		}
	}
	if quote != 0 {
		return nil, errors.New("a quote in the command is not closed")
	}
	if escaped {
		return nil, errors.New("the command ends with a backslash")
	}
	if inWord {
		words = append(words, word.String())
	}
	return words, nil
}

// JoinCommandLine is the line SplitCommandLine reads back as these words.
func JoinCommandLine(words []string) string {
	quoted := make([]string, 0, len(words))
	for _, word := range words {
		if word != "" && !strings.ContainsAny(word, " \t\n\r'\"\\") {
			quoted = append(quoted, word)
			continue
		}
		quoted = append(quoted, "'"+strings.ReplaceAll(word, "'", `'\''`)+"'")
	}
	return strings.Join(quoted, " ")
}

// ImagePullSecretName is the Secret in geass-system that holds the registry login of a service's own image.
func ImagePullSecretName(app string) string { return app + "-image-pull" }
