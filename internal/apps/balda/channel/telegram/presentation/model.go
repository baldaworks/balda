package presentation

import (
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/baldaworks/balda/internal/apps/balda/modelfmt"
)

const (
	maxModelEntryIDRunes    = 64
	maxModelEntryLabelRunes = 96
	maxModelOutputRunes     = 4096
)

// RenderModel renders a validated structured /model response as Telegram Rich Markdown.
func RenderModel(body modelfmt.Response) (string, error) {
	if err := modelfmt.Validate(body); err != nil {
		return "", err
	}
	model := modelfmt.ModelFor(body)
	var lines []string
	if model.Change != nil {
		lines = append(lines, "**Model "+escapeModelMarkdown(model.Change.OutcomeLabel)+"**")
		lines = append(lines, "- **Effective model:** "+escapeModelMarkdown(model.Change.EffectiveModel))
		if model.Change.ContextNote != "" {
			lines = append(lines, "- **Context:** "+escapeModelMarkdown(model.Change.ContextNote))
		}
	} else {
		lines = append(lines,
			"**Model**",
			"- **Requested:** "+escapeModelMarkdown(model.Requested),
			"- **Active:** "+escapeModelMarkdown(model.Active),
		)
		if len(model.Available) == 0 {
			lines = append(lines, "- **Available models:** no available models")
		} else {
			lines = append(lines, "- **Available models:**")
			for _, entry := range model.Available {
				lines = append(lines, "  - "+renderModelEntry(entry))
			}
		}
	}
	text := strings.Join(lines, "\n")
	if strings.TrimSpace(text) == "" {
		return "", errors.New("empty model presentation")
	}
	if utf8.RuneCountInString(text) > maxModelOutputRunes || len(text) > maxModelOutputRunes {
		return "", errors.New("model presentation exceeds Telegram bound")
	}
	return text, nil
}

func renderModelEntry(entry modelfmt.Entry) string {
	var builder strings.Builder
	builder.WriteString(escapeModelMarkdown(boundModelText(entry.ID, maxModelEntryIDRunes)))
	if entry.Label != "" {
		builder.WriteString(" (")
		builder.WriteString(escapeModelMarkdown(boundModelText(entry.Label, maxModelEntryLabelRunes)))
		builder.WriteString(")")
	}
	if len(entry.Markers) > 0 {
		builder.WriteString(" [")
		builder.WriteString(escapeModelMarkdown(strings.Join(entry.Markers, ", ")))
		builder.WriteString("]")
	}
	return builder.String()
}

func boundModelText(value string, limit int) string {
	value = strings.TrimSpace(value)
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit]) + "…"
}

func escapeModelMarkdown(value string) string {
	value = strings.TrimSpace(value)
	value = neutralizeModelText(value)
	return strings.NewReplacer(
		"&", "&amp;", "<", "&lt;", ">", "&gt;",
		"\\", "\\\\", "_", "\\_", "*", "\\*", "[", "\\[", "]", "\\]",
		"~", "\\~", "`", "\\`", "#", "\\#", "+", "\\+", "=", "\\=", "|", "\\|",
	).Replace(value)
}

func neutralizeModelText(value string) string {
	value = strings.ReplaceAll(value, "@", "@\u200b")
	value = strings.ReplaceAll(value, "://", ":\u200b//")
	value = strings.ReplaceAll(value, "www.", "www.\u200b")
	return value
}
