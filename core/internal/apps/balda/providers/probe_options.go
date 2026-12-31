package providers

import (
	"encoding/json"
	"slices"
	"strings"

	acpagent "github.com/metalagman/go-adk-acpagent/v3"
)

type ProbeChoice struct {
	Group, GroupID, Value, Name, Description string
}

type ProbeField struct {
	ID, Name, Category, Description, Kind string
	Current                               any
	Choices                               []ProbeChoice
	Explicit                              bool
}

type ProbeView struct {
	Handle     string
	Revision   uint64
	ExpiresAt  int64
	Fields     []ProbeField
	Conflicts  []string
	LegacyMode string
}

type wireChoice struct {
	Group, Name, Value, Description string
	Options                         []wireChoice
}

func parseFields(s acpagent.ConfigSnapshot) ([]ProbeField, error) {
	if len(s.Options) > 128 {
		return nil, ErrUnavailable
	}
	var fields []ProbeField
	size := 0
	seen := map[string]bool{}
	for _, raw := range s.Options {
		size += len(raw)
		var w struct {
			ID, Name, Category, Description, Type string
			Current                               any `json:"currentValue"`
			Options                               []wireChoice
		}
		if size > 2<<20 || json.Unmarshal(raw, &w) != nil || w.ID == "" || strings.TrimSpace(w.ID) != w.ID || len(w.ID) > 1024 || seen[w.ID] {
			return nil, ErrUnavailable
		}
		seen[w.ID] = true
		f := ProbeField{ID: w.ID, Name: w.Name, Category: w.Category, Description: w.Description, Kind: w.Type}
		if f.Name == "" {
			f.Name = f.ID
		}
		switch w.Type {
		case "select":
			value, ok := w.Current.(string)
			if !ok {
				return nil, ErrUnavailable
			}
			f.Current = value
			values := map[string]bool{}
			for _, item := range w.Options {
				choices := []wireChoice{item}
				group := ""
				if item.Options != nil {
					choices = item.Options
					group = item.Name
				}
				for _, choice := range choices {
					if choice.Value == "" || values[choice.Value] || len(f.Choices) >= 8192 {
						return nil, ErrUnavailable
					}
					values[choice.Value] = true
					f.Choices = append(f.Choices, ProbeChoice{Group: group, GroupID: item.Group, Value: choice.Value, Name: choice.Name, Description: choice.Description})
				}
			}
		case "boolean":
			v, ok := w.Current.(bool)
			if !ok {
				return nil, ErrUnavailable
			}
			f.Current = v
		default:
			f.Kind = "unsupported"
		}
		fields = append(fields, f)
	}
	return fields, nil
}

func available(fields []ProbeField, o ACPOption, confirmed bool) bool {
	for _, f := range fields {
		if f.ID != o.ID || f.Kind != o.Kind || confirmed && f.Current != o.Value {
			continue
		}
		if f.Kind == "boolean" {
			_, ok := o.Value.(bool)
			return ok
		}
		return f.Kind == "select" && slices.ContainsFunc(f.Choices, func(c ProbeChoice) bool { return c.Value == o.Value })
	}
	return false
}

// SessionOptions returns a fresh recipe for each exact revision, including pool members.
func (c Compiled) SessionOptions() map[string][]acpagent.SessionConfigValue {
	if len(c.options) == 0 {
		return nil
	}
	out := make(map[string][]acpagent.SessionConfigValue, len(c.options))
	for id, opts := range c.options {
		for _, o := range opts {
			out[id] = append(out[id], optionValue(o))
		}
	}
	return out
}

func optionValue(o ACPOption) acpagent.SessionConfigValue {
	if v, ok := o.Value.(bool); ok {
		return acpagent.BooleanSessionConfigValue(o.ID, v)
	}
	return acpagent.SelectSessionConfigValue(o.ID, o.Value.(string))
}

func (p *probe) view() (ProbeView, error) {
	s := p.session.Snapshot()
	fields, err := parseFields(s)
	if err != nil {
		return ProbeView{}, err
	}
	v := ProbeView{Handle: p.id, Revision: p.offset + s.Revision, ExpiresAt: p.expiry().Unix(), Fields: fields}
	if len(s.LegacyModes) > 0 {
		var modes struct {
			Current string `json:"currentModeId"`
		}
		if json.Unmarshal(s.LegacyModes, &modes) == nil {
			v.LegacyMode = modes.Current
		}
	}
	for _, o := range p.selected {
		if !available(fields, o, true) {
			v.Conflicts = append(v.Conflicts, o.ID)
		}
		for i := range fields {
			if fields[i].ID == o.ID {
				fields[i].Explicit = true
			}
		}
	}
	return v, nil
}
