package sensors

import (
	"encoding/json"
	"strings"
)

// repairSensorsJSON returns valid JSON for the two defects lm-sensors is known
// for, and any other text unchanged. Up to 3.6.0 it leaves a stray comma when a
// chip has no features or an input cannot be read, and every version prints
// "nan" for a value that is not a number. Either one would otherwise cost the
// readings of every chip.
func repairSensorsJSON(output string) string {
	if json.Valid([]byte(output)) {
		return output
	}
	var repaired strings.Builder
	last := byte(0)
	pendingComma := false
	for i := 0; i < len(output); {
		char := output[i]
		switch char {
		case ' ', '\t', '\r', '\n':
			i++
			continue
		case ',':
			pendingComma = last != 0 && last != '{' && last != '['
			i++
			continue
		}
		if pendingComma && char != '}' && char != ']' {
			repaired.WriteByte(',')
		}
		pendingComma = false

		end := i + 1
		switch char {
		case '{', '}', '[', ']', ':':
		case '"':
			for end < len(output) && output[end] != '"' {
				if output[end] == '\\' {
					end++
				}
				end++
			}
			end = min(end+1, len(output))
		default:
			for end < len(output) && !strings.ContainsRune(" \t\r\n,:{}[]\"", rune(output[end])) {
				end++
			}
		}
		token := output[i:end]
		switch strings.ToLower(strings.TrimLeft(token, "+-")) {
		case "nan", "inf":
			token = "null"
		}
		repaired.WriteString(token)
		last = token[len(token)-1]
		i = end
	}
	if result := repaired.String(); json.Valid([]byte(result)) {
		return result
	}
	return output
}
