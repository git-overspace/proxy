package rules

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"git.overspace/proxy/utils"
)

// ParseValue разбирает строковое значение правила.
func ParseValue(value string) (Rule, error) {
	if value == "DIRECT" {
		return Rule{Decision: Direct}, nil
	} else if value == "RESET" {
		return Rule{Decision: Reset}, nil
	} else if code, ok := strings.CutPrefix(value, "HTTP/"); ok {
		code, err := strconv.Atoi(code)
		if err != nil || code < 400 || code > 599 {
			return Rule{}, errors.New("HTTP/<code> rule requires a status from 400 to 599")
		}
		return Rule{Decision: Error, Payload: code}, nil
	} else if address, ok := strings.CutPrefix(value, "PROXY="); ok && address != "" {
		u, err := utils.ValidateProxyURL(address)
		if err != nil {
			return Rule{}, fmt.Errorf("invalid proxy URL: %w", err)
		}
		return Rule{Decision: Upstream, Payload: u}, nil
	}
	return Rule{}, errors.New("unknown rule")
}

// FormatValue возвращает каноническую строку разобранного значения для повторного вызова ParseValue.
func FormatValue(rule Rule) string {
	switch rule.Decision {
	case Direct:
		return "DIRECT"
	case Reset:
		return "RESET"
	case Error:
		return "HTTP/" + strconv.Itoa(rule.Error())
	case Upstream:
		return "PROXY=" + rule.Upstream().String()
	}
	return ""
}
