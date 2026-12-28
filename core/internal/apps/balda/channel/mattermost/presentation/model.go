package presentation

import (
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/baldaworks/balda/core/internal/apps/balda/modelfmt"
)

const (
	maxModelEntryIDRunes    = 64
	maxModelEntryLabelRunes = 96
	maxModelOutputRunes     = 12000
)

// RenderModel renders a validated structured /model response as Mattermost Markdown.
func RenderModel(body modelfmt.Response) (string, error) {
	if err := modelfmt.Validate(body); err != nil {
		return "", err
	}
	model := modelfmt.ModelFor(body)
	if model.Change != nil {
		lines := []string{
			"**Model " + escapeModelMarkdown(model.Change.OutcomeLabel) + "**",
			"- **Effective model:** " + escapeModelMarkdown(model.Change.EffectiveModel),
		}
		if model.Change.ContextNote != "" {
			lines = append(lines, "- **Context:** "+escapeModelMarkdown(model.Change.ContextNote))
		}
		return finishModelLines(lines, "Mattermost")
	}
	lines := []string{
		"**Model**",
		"- **Requested:** " + escapeModelMarkdown(boundModelState(model.Requested, maxModelEntryIDRunes)),
		"- **Active:** " + escapeModelMarkdown(boundModelState(model.Active, maxModelEntryIDRunes)),
	}
	if len(model.Available) == 0 {
		lines = append(lines, "- **Available models:** no available models")
		return finishModelLines(lines, "Mattermost")
	}
	lines = append(lines, "- **Available models:**")
	return renderModelListing(lines, model.Available, "Mattermost")
}

func renderModelListing(header []string, available []modelfmt.Entry, transport string) (string, error) {
	baseRunes, baseBytes := 0, 0
	for _, line := range header {
		baseRunes += utf8.RuneCountInString(line)
		baseBytes += len(line)
	}
	separators := len(header) + len(available) - 1
	baseRunes += separators
	baseBytes += separators
	states := make([]modelEntryState, len(available))
	totalRunes, totalBytes := baseRunes, baseBytes
	for i, entry := range available {
		state := newModelEntryState(entry)
		totalRunes += state.lineRunes
		totalBytes += state.lineBytes
		states[i] = state
	}
	for totalRunes > maxModelOutputRunes || totalBytes > maxModelOutputRunes {
		idx := -1
		bestScore := -1
		for i := range states {
			if !states[i].canShrink() {
				continue
			}
			score := states[i].lineRunes
			if states[i].lineBytes > score {
				score = states[i].lineBytes
			}
			if score > bestScore {
				bestScore = score
				idx = i
			}
		}
		if idx < 0 {
			return "", errors.New("model presentation exceeds " + transport + " bound")
		}
		beforeRunes, beforeBytes := states[idx].lineRunes, states[idx].lineBytes
		states[idx].shrink()
		totalRunes += states[idx].lineRunes - beforeRunes
		totalBytes += states[idx].lineBytes - beforeBytes
	}
	lines := make([]string, 0, len(header)+len(states))
	lines = append(lines, header...)
	for i := range states {
		lines = append(lines, states[i].line)
	}
	return finishModelLines(lines, transport)
}

type modelEntryState struct {
	entry                 modelfmt.Entry
	idBudget, minID       int
	labelBudget, minLabel int
	line                  string
	lineRunes, lineBytes  int
}

func newModelEntryState(entry modelfmt.Entry) modelEntryState {
	idRunes := utf8.RuneCountInString(entry.ID)
	maxID := maxModelEntryIDRunes
	if idRunes < maxID {
		maxID = idRunes
	}
	minID := 1
	if maxID < minID {
		minID = maxID
	}
	labelRunes := utf8.RuneCountInString(entry.Label)
	maxLabel, minLabel := 0, 0
	if entry.Label != "" {
		maxLabel = maxModelEntryLabelRunes
		if labelRunes < maxLabel {
			maxLabel = labelRunes
		}
		minLabel = 1
		if maxLabel < minLabel {
			minLabel = maxLabel
		}
	}
	state := modelEntryState{
		entry: entry, idBudget: maxID, minID: minID,
		labelBudget: maxLabel, minLabel: minLabel,
	}
	state.render()
	return state
}

func (s *modelEntryState) render() {
	s.line = "  - " + renderModelEntry(s.entry, s.idBudget, s.labelBudget)
	s.lineRunes = utf8.RuneCountInString(s.line)
	s.lineBytes = len(s.line)
}

func (s *modelEntryState) canShrink() bool {
	return s.idBudget > s.minID || s.labelBudget > s.minLabel
}

func (s *modelEntryState) shrink() {
	shrinkLabel := s.labelBudget > s.minLabel && (s.idBudget <= s.minID || s.labelBudget > s.idBudget)
	switch {
	case shrinkLabel:
		s.labelBudget--
	case s.idBudget > s.minID:
		s.idBudget--
	default:
		s.labelBudget--
	}
	s.render()
}

func renderModelEntry(entry modelfmt.Entry, idBudget, labelBudget int) string {
	var builder strings.Builder
	builder.WriteString(escapeModelMarkdown(boundModelText(entry.ID, idBudget)))
	if entry.Label != "" {
		escapedLabel := escapeModelMarkdown(boundModelText(entry.Label, labelBudget))
		if escapedLabel != "" {
			builder.WriteString(" (")
			builder.WriteString(escapedLabel)
			builder.WriteString(")")
		}
	}
	if len(entry.Markers) > 0 {
		builder.WriteString(" [")
		builder.WriteString(escapeModelMarkdown(strings.Join(entry.Markers, ", ")))
		builder.WriteString("]")
	}
	return builder.String()
}

func finishModelLines(lines []string, transport string) (string, error) {
	text := strings.Join(lines, "\n")
	if strings.TrimSpace(text) == "" {
		return "", errors.New("empty model presentation")
	}
	if utf8.RuneCountInString(text) > maxModelOutputRunes || len(text) > maxModelOutputRunes {
		return "", errors.New("model presentation exceeds " + transport + " bound")
	}
	return text, nil
}

func boundModelState(value string, limit int) string {
	if idx := strings.LastIndex(value, " ("); idx > 0 && strings.HasSuffix(value, ")") {
		return boundModelText(value[:idx], limit) + value[idx:]
	}
	return boundModelText(value, limit)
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
