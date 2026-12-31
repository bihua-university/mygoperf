// Package blankui tests MP5001 (passes/reflectbinarysize).
package blankui

import (
	"reflect"
	_ "text/template"

	_ "github.com/egoist/mygo/ui"
)

func UseMethodValue(x any) any {
	return reflect.ValueOf(x).MethodByName // want `referencing reflect\.Value\.MethodByName.*\(MP5001\)$`
}
