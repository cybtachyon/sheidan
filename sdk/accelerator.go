package sdk

import (
	"fmt"
	"strings"

	"github.com/grafana/sobek"
)

// Accelerator is a named Go function bound into Sobek runtimes via
// vm.Set. Name is the global JS name TS code calls; Register binds
// the implementation. The shape matches the Register functions in
// docs/architecture.md, so a plugin's pkg/accel.Register can be
// adapted to an Accelerator without changing its signature.
type Accelerator struct {
	// Name is the global JS binding name, e.g. "ParseAndScoreSmartJSON".
	Name string
	// Register binds the Go implementation into vm. host is the
	// pool's HostAPI.
	Register func(vm *sobek.Runtime, host HostAPI) error
}

// Validate reports whether the Accelerator is well-formed.
func (a Accelerator) Validate() error {
	if strings.TrimSpace(a.Name) == "" {
		return fmt.Errorf("sdk: accelerator name must not be empty")
	}
	if a.Register == nil {
		return fmt.Errorf("sdk: accelerator %q has no Register function", a.Name)
	}
	return nil
}

// BindAccelerator binds fn under name in vm with vm.Set so TS code
// calls it by that name. It records nothing; Pool construction
// records accelerator names for AcceleratorNames when accelerators
// are supplied via Options.Accelerators.
func BindAccelerator(vm *sobek.Runtime, name string, fn any) error {
	if strings.TrimSpace(name) == "" {
		return fmt.Errorf("sdk: accelerator name must not be empty")
	}
	if err := vm.Set(name, fn); err != nil {
		return fmt.Errorf("sdk: bind accelerator %q: %w", name, err)
	}
	return nil
}
