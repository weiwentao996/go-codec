package codec

import (
	"errors"
	"reflect"
)

func unwrapEncodeValue(v interface{}) (reflect.Value, error) {
	return unwrapEncodeReflectValue(reflect.ValueOf(v))
}

func unwrapEncodeReflectValue(vv reflect.Value) (reflect.Value, error) {
	for {
		if !vv.IsValid() {
			return vv, errors.New("encode target is nil")
		}
		switch vv.Kind() {
		case reflect.Ptr, reflect.Interface:
			if vv.IsNil() {
				return reflect.Value{}, errors.New("encode target is nil")
			}
			vv = vv.Elem()
		default:
			return vv, nil
		}
	}
}

func unwrapDecodeValue(v interface{}) (reflect.Value, error) {
	return unwrapDecodeReflectValue(reflect.ValueOf(v))
}

func unwrapDecodeReflectValue(vv reflect.Value) (reflect.Value, error) {
	for {
		if !vv.IsValid() {
			return vv, errors.New("reflect struct err, decode fail")
		}
		switch vv.Kind() {
		case reflect.Ptr:
			if vv.IsNil() {
				if !vv.CanSet() {
					return reflect.Value{}, errors.New("reflect struct err, decode fail")
				}
				vv.Set(reflect.New(vv.Type().Elem()))
			}
			vv = vv.Elem()
		case reflect.Interface:
			if vv.IsNil() {
				return reflect.Value{}, errors.New("reflect struct err, decode fail")
			}
			vv = vv.Elem()
		default:
			return vv, nil
		}
	}
}

func derefFieldForEncode(v reflect.Value, ptrDepth int) (reflect.Value, bool) {
	for i := 0; i < ptrDepth; i++ {
		if v.IsNil() {
			return reflect.Value{}, true
		}
		v = v.Elem()
	}
	return v, false
}

func initAndDerefFieldForDecode(v reflect.Value, ptrDepth int) (reflect.Value, error) {
	for i := 0; i < ptrDepth; i++ {
		if v.IsNil() {
			if !v.CanSet() {
				return reflect.Value{}, errors.New("reflect struct err, decode fail")
			}
			v.Set(reflect.New(v.Type().Elem()))
		}
		v = v.Elem()
	}
	return v, nil
}
