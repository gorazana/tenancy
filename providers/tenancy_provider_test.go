package providers

import (
	"errors"
	"io"
	"strings"
	"testing"

	foundationmock "github.com/goravel/framework/mocks/foundation"
)

// ADR-23 R59.8.1: no security.* dependency; security.accounts is resolved at
// call time only when bound.
func TestIdentityRequirementsAreProviderNeutral(t *testing.T) {
	relationship := (&TenancyProvider{}).Relationship()
	for _, name := range relationship.Dependencies {
		if strings.HasPrefix(name, "access.") || strings.HasPrefix(name, "security.") {
			t.Errorf("provider depends on %s", name)
		}
	}
}

func TestBoundAccountsIsNilWhileUnbound(t *testing.T) {
	app := foundationmock.NewApplication(t)
	app.EXPECT().Bindings().Return([]any{"tenancy.manage"}).Once()
	if accounts := boundAccounts(app); accounts != nil {
		t.Fatalf("unbound accounts resolved: %T", accounts)
	}
}

func TestMakeServiceRejectsMismatchedBinding(t *testing.T) {
	for _, tc := range []struct {
		name   string
		value  any
		actual string
	}{
		{name: "wrong type", value: "synthetic-secret-must-not-appear", actual: "string"},
		{name: "nil value", value: nil, actual: "<nil>"},
		{name: "typed nil value", value: (*strings.Reader)(nil), actual: "*strings.Reader"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := foundationmock.NewApplication(t)
			app.On("Make", "synthetic.reader").Return(tc.value, nil).Once()

			// The old unchecked assertion panics here rather than returning an error.
			got, err := makeService[io.Reader](app, "synthetic.reader")
			if got != nil {
				t.Fatal("expected zero value on mismatched binding")
			}
			var mismatch *BindingTypeError
			if !errors.As(err, &mismatch) {
				t.Fatalf("expected BindingTypeError, got %T", err)
			}
			if mismatch.Binding != "synthetic.reader" || mismatch.Expected != "io.Reader" || mismatch.Actual != tc.actual {
				t.Fatalf("unexpected composition diagnostics: %#v", mismatch)
			}
			if strings.Contains(err.Error(), "synthetic-secret") {
				t.Fatal("composition error disclosed the bound value")
			}
		})
	}
}

func TestMakeServicePreservesAbsentBindingError(t *testing.T) {
	app := foundationmock.NewApplication(t)
	missing := errors.New("synthetic binding not registered")
	app.On("Make", "synthetic.absent").Return(nil, missing).Once()

	got, err := makeService[io.Reader](app, "synthetic.absent")
	if got != nil || !errors.Is(err, missing) {
		t.Fatalf("expected zero value and original container error, got %v, %v", got, err)
	}
}

func TestMakeServiceReturnsCompatibleBinding(t *testing.T) {
	app := foundationmock.NewApplication(t)
	reader := strings.NewReader("synthetic content")
	app.On("Make", "synthetic.reader").Return(reader, nil).Once()

	got, err := makeService[io.Reader](app, "synthetic.reader")
	if err != nil || got != reader {
		t.Fatalf("expected original compatible service, got %v, %v", got, err)
	}
}
