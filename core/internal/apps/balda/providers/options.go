package providers

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/baldaworks/runtime/v2/agentconfig"
)

// ACPOption is an explicit selection in replay order. Value must be a string
// for select or a bool for boolean. Inheritance is represented by omission.
type ACPOption struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Value any    `json:"value"`
}

func validateOptions(driver string, options []ACPOption) error {
	if len(options) == 0 {
		return nil
	}
	descriptor, ok := agentconfig.BuiltinDriverRegistry().Lookup(driver)
	if !ok || descriptor.Class != agentconfig.DriverClassACP || len(options) > 128 {
		return ErrInvalid
	}
	valid := func(s string) bool {
		return s != "" && len(s) <= 1024 && utf8.ValidString(s) && strings.TrimSpace(s) == s && !strings.ContainsAny(s, "\x00\r\n")
	}
	seen := make(map[string]bool, len(options))
	for _, o := range options {
		if !valid(o.ID) || seen[o.ID] {
			return fmt.Errorf("%w: invalid or duplicate ACP option", ErrInvalid)
		}
		seen[o.ID] = true
		switch v := o.Value.(type) {
		case string:
			if o.Kind != "select" || !valid(v) {
				return ErrInvalid
			}
		case bool:
			if o.Kind != "boolean" {
				return ErrInvalid
			}
		default:
			return ErrInvalid
		}
	}
	return nil
}

func (r Revision) remote() bool {
	return r.FormatVersion == StorageFormatVersionSSH || r.FormatVersion == StorageFormatVersionSSHOptions || r.FormatVersion == StorageFormatVersionSSHBinary || r.FormatVersion == StorageFormatVersionSSHNPX
}

func (r *Revision) setOptions(options []ACPOption) {
	if len(options) == 0 {
		return
	}
	r.Definition.Options = slices.Clone(options)
	if r.remote() {
		r.FormatVersion = StorageFormatVersionSSHOptions
	} else {
		r.FormatVersion = StorageFormatVersionOptions
	}
}
