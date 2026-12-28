package scheduledjobs

import (
	"context"
)

type fakeOwnerKVStore struct {
	value any
	ok    bool
	err   error
}

func (s *fakeOwnerKVStore) GetJSON(_ context.Context, _ string) (any, bool, error) {
	if s.err != nil {
		return nil, false, s.err
	}
	return s.value, s.ok, nil
}

func (s *fakeOwnerKVStore) SetJSON(_ context.Context, _ string, value any) error {
	if s.err != nil {
		return s.err
	}
	s.value = value
	s.ok = true
	return nil
}
