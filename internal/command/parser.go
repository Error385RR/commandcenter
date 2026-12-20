package command

import (
	"errors"
	"strings"
	"unicode"
)

func Tokenizer(inputstring string) ([]string, error) {
	var inQuotes bool = false
	// var endOfToken bool = false
	tokens := []string{}
	var character strings.Builder
	for _, runeValue := range inputstring {

		if runeValue == '"' {
			inQuotes = !inQuotes
			continue
		}
		if unicode.IsSpace(runeValue) && !inQuotes {
			if character.Len() > 0 {
				tokens = append(tokens, character.String())
				character.Reset()
			}
			continue
		} else {

			character.WriteRune(runeValue)
		}
	}
	if inQuotes == true {
		return tokens, errors.New("argument incomplete")
	}
	if character.Len() > 0 {
		tokens = append(tokens, character.String())
	}
	return tokens, nil
}

func Parser(input string) (Command, error) {
	tokens, err := Tokenizer(input)
	var command Command
	if err != nil {
		return Command{}, err
	} else {
		if len(tokens) < 2 {
			return Command{}, errors.New("incomplete command")
		}

		command.Domain = tokens[0]
		command.Operation = tokens[1]
		command.Options = make(map[string]string)

		for index := 2; index < len(tokens); index++ {
			token := tokens[index]
			if !strings.HasPrefix(token, "--") {
				return command, errors.New("unexpected argument")
			} else {
				token := strings.TrimPrefix(token, "--")
				if token == "" {
					return command, errors.New("empty option name")
				}
				if _, exists := command.Options[token]; exists {
					return command, errors.New("duplicate option")
				}
				if index+1 < len(tokens) {
					value := tokens[index+1]
					if strings.HasPrefix(value, "--") {
						return command, errors.New("missing option value")
					}
					command.Options[token] = value
					if token == "device" {
						command.TargetDevice = value
					}
					index++
				} else {
					return command, errors.New("missing option value")
				}
			}
		}

		isValid, err := CommandVerifier(command)
		if !isValid {
			return command, err
		}
		isValidCommand, err := ValidateCommand(command)

		if !isValidCommand {
			return command, err
		}
		return command, nil

	}

}
