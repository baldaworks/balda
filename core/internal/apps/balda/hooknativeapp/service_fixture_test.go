package hooknativeapp_test

import (
	"context"
	"errors"

	"github.com/baldaworks/balda/core/internal/apps/balda/hookcmd"
)

type store struct{ record hookcmd.Record }

func (s store) Load(context.Context) (hookcmd.Record, error) { return s.record, nil }
func (s store) Save(context.Context, hookcmd.Record, int64) (hookcmd.Record, error) {
	return hookcmd.Record{}, errors.New("unused")
}
