package requests_test

import (
	"errors"
	contractshttp "github.com/goravel/framework/contracts/http"
	"github.com/gorazana/tenancy/http/requests"
	"testing"
)

type embeddedContext = contractshttp.Context

type landlordContext struct {
	embeddedContext
	request *landlordRequest
}

func (c landlordContext) Request() contractshttp.ContextRequest { return c.request }

type landlordRequest struct {
	contractshttp.ContextRequest
	fields map[string]string
}

func (r *landlordRequest) Input(key string, defaults ...string) string { return r.fields[key] }
func landlordInput(fields map[string]string) contractshttp.Context {
	return landlordContext{request: &landlordRequest{fields: fields}}
}
func TestLandlordOwnerValidationNeverFlashesPasswords(t *testing.T) {
	password := "secret-password"
	// PWD-01: the operator never chooses the owner's password; one sent
	// anyway is neither read nor flashed back.
	in, err := requests.ParseTenantOwner(landlordInput(map[string]string{"owner_name": "Ada", "owner_email": " ADA@EXAMPLE.TEST ", "owner_password": password, "owner_password_confirmation": "different"}))
	if err != nil || in != (requests.TenantOwner{Name: "Ada", Email: "ada@example.test"}) {
		t.Fatalf("owner input = %#v %v", in, err)
	}
	_, err = requests.ParseTenantOwner(landlordInput(map[string]string{"owner_name": "Ada", "owner_email": "not-an-address", "owner_password": password}))
	var validation *requests.LandlordValidationError
	if !errors.As(err, &validation) || validation.Fields["owner_email"] == "" {
		t.Fatalf("expected validation, got %v", err)
	}
	for key, value := range validation.Old {
		if key == "owner_password" || key == "owner_password_confirmation" || value == password {
			t.Fatal("password entered flash values")
		}
	}
	if _, found := validation.Fields["owner_password"]; found {
		t.Fatal("a password field is still validated")
	}
}
func TestLandlordLicenceDateRangeIsValidated(t *testing.T) {
	_, err := requests.ParseLandlordTenant(landlordInput(map[string]string{"name": "Alpha", "slug": "alpha", "license_status": "active", "license_starts_at": "2026-12-02", "license_ends_at": "2026-12-01"}))
	var validation *requests.LandlordValidationError
	if !errors.As(err, &validation) || validation.Fields["license_ends_at"] == "" {
		t.Fatalf("invalid range accepted: %v", err)
	}
}

func TestLandlordTierCodeComesFromRouteOnly(t *testing.T) {
	for _, code := range []string{"", "fixed"} {
		in, err := requests.ParseLandlordTier(landlordInput(map[string]string{"name": "Premium", "code": "forged"}), code)
		if err != nil || in.Code != code {
			t.Fatalf("tier = %+v, %v", in, err)
		}
	}
}

func TestLandlordDurationIgnoresSubmittedEnd(t *testing.T) {
	in, err := requests.ParseLandlordTenant(landlordInput(map[string]string{"name": "Alpha", "slug": "alpha", "license_status": "active", "license_starts_at": "2028-01-31", "license_ends_at": "forged", "license_duration_unit": "months", "license_duration_count": "1"}))
	if err != nil || in.LicenseEndsAt == nil || in.LicenseEndsAt.Format("2006-01-02") != "2028-02-29" {
		t.Fatalf("window = %+v, %v", in, err)
	}
	for _, count := range []string{"0", "-1", "2", "overflow"} {
		_, err := requests.ParseLandlordTenant(landlordInput(map[string]string{"name": "Alpha", "slug": "alpha", "license_status": "active", "license_starts_at": "2028-01-31", "license_duration_unit": "months", "license_duration_count": count}))
		if err == nil {
			t.Fatalf("accepted duration %q", count)
		}
	}
}
func TestLandlordConfirmationRequiresExplicitConsent(t *testing.T) {
	if requests.LandlordConfirmation(landlordInput(map[string]string{})) == nil {
		t.Fatal("missing archive or transfer confirmation accepted")
	}
	if err := requests.LandlordConfirmation(landlordInput(map[string]string{"confirm": "1"})); err != nil {
		t.Fatal(err)
	}
}
