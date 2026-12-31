// Command mygoperf runs the MyGo native UI static performance analyzer suite
// (MP1000–MP5001) using golang.org/x/tools/go/analysis/multichecker.
//
// Usage:
//
//	mygoperf ./...
//	go vet -vettool=$(which mygoperf) ./...
package main

import (
	"golang.org/x/tools/go/analysis/multichecker"

	"github.com/bihua-university/mygoperf"
)

func main() {
	multichecker.Main(mygoperf.Suite...)
}
