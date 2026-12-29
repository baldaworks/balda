package sessionturnapp

import (
	"errors"
	"reflect"
	"strings"
	"time"

	adksession "google.golang.org/adk/v2/session"
)

var errBorrowTurnEvent = errors.New("event requires synchronous hand-off")

// Snapshot while the runner is inside yield: ADK metadata and tool responses
// may contain typed Go values, so JSON round-tripping changes their meaning.
// The budget counts inline Go value sizes and referenced payload, excluding
// allocator overhead. Reserve space before allocating slices or maps.
func snapshotTurnEvent(event *adksession.Event) (*adksession.Event, int, error) {
	out := new(adksession.Event)
	budget := snapshotBudget(maxQueuedBytes)
	v := reflect.ValueOf(event).Elem()
	if !budget.reserve(1, v.Type().Size()) {
		return nil, 0, errTurnBacklogFull
	}
	if err := budget.copy(reflect.ValueOf(out).Elem(), v, 0); err != nil {
		return nil, 0, err
	}
	return out, maxQueuedBytes - int(budget), nil
}

type snapshotBudget int

func (b *snapshotBudget) reserve(count int, size uintptr) bool {
	if size != 0 && uintptr(count) > uintptr(*b)/size {
		return false
	}
	*b -= snapshotBudget(uintptr(count) * size)
	return true
}

func (b *snapshotBudget) copy(dst, src reflect.Value, depth int) error {
	if src.IsZero() {
		return nil
	}
	if depth > 256 {
		return errBorrowTurnEvent
	}
	t := src.Type()
	switch src.Kind() {
	case reflect.Interface, reflect.Pointer:
		elem := src.Elem()
		if !b.reserve(1, elem.Type().Size()) {
			return errTurnBacklogFull
		}
		p := reflect.New(elem.Type())
		if err := b.copy(p.Elem(), elem, depth+1); err != nil {
			return err
		}
		if src.Kind() == reflect.Pointer {
			dst.Set(p)
		} else {
			dst.Set(p.Elem())
		}
	case reflect.Struct:
		if t == reflect.TypeFor[time.Time]() {
			dst.Set(src)
			return nil
		}
		for i := 0; i < src.NumField(); i++ {
			if !dst.Field(i).CanSet() {
				if !src.Field(i).IsZero() {
					return errBorrowTurnEvent
				}
				continue
			}
			if err := b.copy(dst.Field(i), src.Field(i), depth+1); err != nil {
				return err
			}
		}
	case reflect.Slice, reflect.Array:
		if src.Kind() == reflect.Slice {
			if !b.reserve(src.Len(), t.Elem().Size()) {
				return errTurnBacklogFull
			}
			dst.Set(reflect.MakeSlice(t, src.Len(), src.Len()))
		}
		if t.Elem().Size() == 0 {
			return nil
		}
		if t.Elem().Kind() == reflect.Uint8 {
			reflect.Copy(dst, src)
			return nil
		}
		for i := 0; i < src.Len(); i++ {
			if err := b.copy(dst.Index(i), src.Index(i), depth+1); err != nil {
				return err
			}
		}
	case reflect.Map:
		if t.Key().Kind() != reflect.String {
			return errBorrowTurnEvent
		}
		if !b.reserve(src.Len(), t.Key().Size()+t.Elem().Size()) {
			return errTurnBacklogFull
		}
		dst.Set(reflect.MakeMapWithSize(t, src.Len()))
		it := src.MapRange()
		for it.Next() {
			key, value := reflect.New(t.Key()).Elem(), reflect.New(t.Elem()).Elem()
			if err := b.copy(key, it.Key(), depth+1); err != nil {
				return err
			}
			if err := b.copy(value, it.Value(), depth+1); err != nil {
				return err
			}
			dst.SetMapIndex(key, value)
		}
	case reflect.String:
		if !b.reserve(src.Len(), 1) {
			return errTurnBacklogFull
		}
		dst.SetString(strings.Clone(src.String()))
	case reflect.Func, reflect.Chan, reflect.UnsafePointer:
		return errBorrowTurnEvent
	default:
		dst.Set(src)
	}
	return nil
}
