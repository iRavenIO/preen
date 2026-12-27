package store

import (
	"reflect"
	"slices"
	"sync"
	"time"

	"github.com/iRavenIO/preen/core/agentlog"
)

// The state of the reading has megabytes and is copied and compared at every
// tick of the watch, every few seconds. Both are done on the values: writing
// them as JSON for it took a fifth of a processor, all the time.

var (
	timeType  = reflect.TypeFor[time.Time]()
	givenType = reflect.TypeFor[[]agentlog.Given]()
	// plainTypes keeps the answers of isPlain.
	plainTypes sync.Map
)

// deepCopy is a copy of v that shares no map, slice or pointer with it. As in
// the file, a field that is not exported stays out. A time is a value.
func deepCopy(v reflect.Value) reflect.Value {
	if isPlain(v.Type()) {
		return v
	}
	switch v.Kind() {
	case reflect.Pointer:
		if v.IsNil() {
			return v
		}
		c := reflect.New(v.Type().Elem())
		c.Elem().Set(deepCopy(v.Elem()))
		return c
	case reflect.Slice:
		if v.IsNil() {
			return v
		}
		c := reflect.MakeSlice(v.Type(), v.Len(), v.Len())
		if isPlain(v.Type().Elem()) {
			reflect.Copy(c, v)
			return c
		}
		for i := range v.Len() {
			c.Index(i).Set(deepCopy(v.Index(i)))
		}
		return c
	case reflect.Map:
		if v.IsNil() {
			return v
		}
		c := reflect.MakeMapWithSize(v.Type(), v.Len())
		for it := v.MapRange(); it.Next(); {
			c.SetMapIndex(it.Key(), deepCopy(it.Value()))
		}
		return c
	case reflect.Struct:
		c := reflect.New(v.Type()).Elem()
		for i := range v.NumField() {
			if v.Type().Field(i).IsExported() {
				c.Field(i).Set(deepCopy(v.Field(i)))
			}
		}
		return c
	}
	panic("store: the state has a " + v.Kind().String() + ", which deepCopy does not know")
}

// alike says that two values are written alike: a missing list or map is an
// empty one, and a time is compared as a moment.
func alike(a, b reflect.Value) bool {
	if a.Type() == timeType {
		return a.Interface().(time.Time).Equal(b.Interface().(time.Time))
	}
	switch a.Kind() {
	case reflect.Pointer:
		if a.IsNil() || b.IsNil() {
			return a.IsNil() == b.IsNil()
		}
		return a.Pointer() == b.Pointer() || alike(a.Elem(), b.Elem())
	case reflect.Slice:
		if a.Len() != b.Len() {
			return false
		}
		if a.Pointer() == b.Pointer() {
			return true
		}
		// The parts given are nearly all of the state.
		if a.Type() == givenType {
			return slices.Equal(a.Interface().([]agentlog.Given), b.Interface().([]agentlog.Given))
		}
		for i := range a.Len() {
			if !alike(a.Index(i), b.Index(i)) {
				return false
			}
		}
		return true
	case reflect.Map:
		if a.Len() != b.Len() {
			return false
		}
		for it := a.MapRange(); it.Next(); {
			if w := b.MapIndex(it.Key()); !w.IsValid() || !alike(it.Value(), w) {
				return false
			}
		}
		return true
	case reflect.Struct:
		for i := range a.NumField() {
			if a.Type().Field(i).IsExported() && !alike(a.Field(i), b.Field(i)) {
				return false
			}
		}
		return true
	}
	return a.Equal(b)
}

// isPlain says that a value of t can be copied as it is.
func isPlain(t reflect.Type) bool {
	if known, ok := plainTypes.Load(t); ok {
		return known.(bool)
	}
	plain := looksPlain(t)
	plainTypes.Store(t, plain)
	return plain
}

func looksPlain(t reflect.Type) bool {
	if t == timeType {
		return true
	}
	switch t.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Map, reflect.Interface, reflect.Func, reflect.Chan, reflect.UnsafePointer:
		return false
	case reflect.Array:
		return isPlain(t.Elem())
	case reflect.Struct:
		for i := range t.NumField() {
			if f := t.Field(i); !f.IsExported() || !isPlain(f.Type) {
				return false
			}
		}
	}
	return true
}
