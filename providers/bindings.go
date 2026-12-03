package providers

import (
	"fmt"
	"reflect"

	"github.com/goravel/framework/contracts/foundation"
)

const (
	ManagerBinding            = "tenancy.manager"
	ControllerBinding         = "tenancy.controller"
	AdministrationBinding     = "tenancy.administration"
	LandlordControllerBinding = "tenancy.landlord_controller"
	ManageBinding             = "tenancy.manage"
	TransferBinding           = "tenancy.transfer"
	ResolveBinding            = "tenancy.resolve"
	DatabasesBinding          = "tenancy.databases"
	PermissionsBinding        = "tenancy.permissions"
)

// BindingTypeError reports a composition mismatch without exposing the bound value.
type BindingTypeError struct {
	Binding  string
	Expected string
	Actual   string
}

func (e *BindingTypeError) Error() string {
	return fmt.Sprintf("tenancy binding %q: expected %s, got %s", e.Binding, e.Expected, e.Actual)
}

func makeService[T any](app foundation.Application, key string) (T, error) {
	var zero T
	value, err := app.Make(key)
	if err != nil {
		return zero, err
	}
	service, ok := value.(T)
	if ok {
		reflected := reflect.ValueOf(service)
		switch reflected.Kind() {
		case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
			ok = !reflected.IsNil()
		}
	}
	if !ok {
		return zero, &BindingTypeError{Binding: key, Expected: reflect.TypeFor[T]().String(), Actual: fmt.Sprintf("%T", value)}
	}
	return service, nil
}
