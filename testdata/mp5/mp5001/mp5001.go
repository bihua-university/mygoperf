// Package mp5001 tests MP5001 (passes/reflectbinarysize).
package mp5001

import (
	ht "html/template" // want `importing "html/template".*\(MP5001\)$`
	"reflect"
	"text/template" // want `importing "text/template".*\(MP5001\)$`

	"github.com/egoist/mygo/ui"
)

type localObj struct{}

func (localObj) Method(int)          {}
func (localObj) MethodByName(string) {}

func useTemplates() {
	_, _ = template.New("a").Parse("hi")
	_, _ = ht.New("b").Parse("hi")
}

func useReflect(x any) {
	t := reflect.TypeOf(x)
	v := reflect.ValueOf(x)
	_ = t.Method(0)               // want `reflect\.Type\.Method.*\(MP5001\)$`
	_, _ = t.MethodByName("Name") // want `reflect\.Type\.MethodByName.*\(MP5001\)$`
	_ = v.Method(0)               // want `reflect\.Value\.Method.*\(MP5001\)$`
	_ = v.MethodByName("Name")    // want `reflect\.Value\.MethodByName.*\(MP5001\)$`

	// Negatives: non-Method reflection and user-defined Method/MethodByName.
	_ = t.Kind()
	_ = v.IsValid()
	_ = reflect.DeepEqual(x, x)
	var obj localObj
	obj.Method(0)
	obj.MethodByName("Name")
}

func view() {
	ui.Text("hello")
	useTemplates()
	useReflect("hello")
}

func main() { ui.View(view) }
