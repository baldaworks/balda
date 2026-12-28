package slackagent

import (
	"strconv"
	"strings"
)

func leftPad(value, width int) string {
	text := strings.Repeat("0", width) + strconv.Itoa(value)
	return text[len(text)-width:]
}
