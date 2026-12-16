// Package kjson writes JSON the way the Kotlin server did (kotlinx.serialization with
// encodeDefaults = false): a field that still holds its declared default is left out.
//
// A field's default is declared in its tag: `kdef:"planned"`, `kdef:"0"`, `kdef:"null"`,
// `kdef:"[]"`. A field without kdef is always written, as in Kotlin for a property
// without a default value. Field order follows the struct, so answers keep their shape.
package kjson

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"
	"sync"
)

// Marshal encodes v, omitting fields that hold their kdef default.
func Marshal(v any) ([]byte, error) { return marshal(v, false) }

// MarshalAll writes every field, as kotlinx with encodeDefaults = true (the plan editor API).
func MarshalAll(v any) ([]byte, error) { return marshal(v, true) }

func marshal(v any, all bool) ([]byte, error) {
	var b bytes.Buffer
	if err := encode(&b, reflect.ValueOf(v), all); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// Raw is JSON written as is (already-encoded documents such as stored plans).
type Raw []byte

type field struct {
	index   int
	name    string
	hasDef  bool
	def     string
	inline  bool
}

var cache sync.Map // reflect.Type -> []field

func fields(t reflect.Type) []field {
	if f, ok := cache.Load(t); ok {
		return f.([]field)
	}
	var out []field
	for i := 0; i < t.NumField(); i++ {
		sf := t.Field(i)
		if !sf.IsExported() {
			continue
		}
		tag := sf.Tag.Get("json")
		if tag == "-" {
			continue
		}
		name := strings.Split(tag, ",")[0]
		if name == "" {
			name = sf.Name
		}
		def, has := sf.Tag.Lookup("kdef")
		out = append(out, field{index: i, name: name, hasDef: has, def: def, inline: sf.Tag.Get("kjson") == "inline"})
	}
	cache.Store(t, out)
	return out
}

var rawType = reflect.TypeOf(Raw(nil))

func encode(b *bytes.Buffer, v reflect.Value, all bool) error {
	if !v.IsValid() {
		b.WriteString("null")
		return nil
	}
	if v.Type() == rawType {
		if v.Len() == 0 {
			b.WriteString("null")
		} else {
			b.Write(v.Bytes())
		}
		return nil
	}
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if v.IsNil() {
			b.WriteString("null")
			return nil
		}
		return encode(b, v.Elem(), all)
	case reflect.Struct:
		b.WriteByte('{')
		first := true
		for _, f := range fields(v.Type()) {
			fv := v.Field(f.index)
			if !all && f.hasDef && isDefault(fv, f.def) {
				continue
			}
			if !first {
				b.WriteByte(',')
			}
			first = false
			name, _ := json.Marshal(f.name)
			b.Write(name)
			b.WriteByte(':')
			if err := encode(b, fv, all); err != nil {
				return err
			}
		}
		b.WriteByte('}')
		return nil
	case reflect.Slice, reflect.Array:
		if v.Kind() == reflect.Slice && v.Type().Elem().Kind() == reflect.Uint8 {
			break // []byte: base64 via encoding/json
		}
		b.WriteByte('[')
		for i := 0; i < v.Len(); i++ {
			if i > 0 {
				b.WriteByte(',')
			}
			if err := encode(b, v.Index(i), all); err != nil {
				return err
			}
		}
		b.WriteByte(']')
		return nil
	case reflect.Map:
		if v.IsNil() {
			b.WriteString("{}")
			return nil
		}
		keys := v.MapKeys()
		strs := make([]string, len(keys))
		for i, k := range keys {
			strs[i] = fmt.Sprint(k.Interface())
		}
		order := make([]int, len(keys))
		for i := range order {
			order[i] = i
		}
		// stable output for tests
		sortIdx(order, strs)
		b.WriteByte('{')
		for n, i := range order {
			if n > 0 {
				b.WriteByte(',')
			}
			name, _ := json.Marshal(strs[i])
			b.Write(name)
			b.WriteByte(':')
			if err := encode(b, v.MapIndex(keys[i]), all); err != nil {
				return err
			}
		}
		b.WriteByte('}')
		return nil
	case reflect.Float32, reflect.Float64:
		f := v.Float()
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return fmt.Errorf("kjson: unsupported float %v", f)
		}
		// Kotlin writes doubles with a fraction (0.0, 51.0); keep that so typed clients see doubles.
		bits := 64
		if v.Kind() == reflect.Float32 {
			bits = 32
		}
		s := strconv.FormatFloat(f, 'f', -1, bits)
		if math.Abs(f) >= 1e7 || (f != 0 && math.Abs(f) < 1e-3) {
			s = strconv.FormatFloat(f, 'E', -1, bits)
		}
		if !strings.ContainsAny(s, ".E") {
			s += ".0"
		}
		b.WriteString(s)
		return nil
	}
	out, err := json.Marshal(v.Interface())
	if err != nil {
		return err
	}
	b.Write(out)
	return nil
}

func sortIdx(order []int, keys []string) {
	for i := 1; i < len(order); i++ {
		for j := i; j > 0 && keys[order[j]] < keys[order[j-1]]; j-- {
			order[j], order[j-1] = order[j-1], order[j]
		}
	}
}

func isDefault(v reflect.Value, def string) bool {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if def == "null" {
			return v.IsNil()
		}
		if v.IsNil() {
			return false
		}
		return isDefault(v.Elem(), def)
	case reflect.Slice:
		if v.Type() == rawType {
			return def == "null" && v.Len() == 0
		}
		return def == "[]" && v.Len() == 0
	case reflect.Map:
		return def == "{}" && v.Len() == 0
	case reflect.String:
		return v.String() == def
	case reflect.Bool:
		return strconv.FormatBool(v.Bool()) == def
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n, err := strconv.ParseInt(def, 10, 64)
		return err == nil && v.Int() == n
	case reflect.Float32, reflect.Float64:
		f, err := strconv.ParseFloat(def, 64)
		return err == nil && v.Float() == f
	}
	return false
}
