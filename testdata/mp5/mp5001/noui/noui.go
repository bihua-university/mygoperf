// Package noui tests MP5001 (passes/reflectbinarysize).
package noui

import (
	"reflect"
	"text/template"
)

func Helper(x any) {
	_, _ = template.New("ok").Parse("ok")
	_ = reflect.ValueOf(x).MethodByName("String")
	_ = reflect.TypeOf(x).Method(0)
}
