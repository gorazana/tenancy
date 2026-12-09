package requests

import (
	contractshttp "github.com/goravel/framework/contracts/http"
	corehttp "github.com/gorazana/core/http"
	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/domain"
	"net/mail"
	"strconv"
	"strings"
	"time"
)

type LandlordValidationError struct {
	Fields map[string]string
	Old    map[string]any
}

func (*LandlordValidationError) Error() string { return "Review the highlighted fields." }

func ParseLandlordTenant(ctx contractshttp.Context) (contracts.TenantInput, error) {
	in := contracts.TenantInput{Name: strings.TrimSpace(ctx.Request().Input("name")), Slug: strings.TrimSpace(ctx.Request().Input("slug")), TierCode: strings.TrimSpace(ctx.Request().Input("tier_code")), LicenseStatus: ctx.Request().Input("license_status")}
	// An omitted identifier is derived from the name; it stays editable.
	if in.Slug == "" {
		in.Slug = domain.SlugFromName(in.Name)
	}
	unit, count := ctx.Request().Input("license_duration_unit"), ctx.Request().Input("license_duration_count")
	old := map[string]any{"name": in.Name, "slug": in.Slug, "tier_code": in.TierCode, "license_status": in.LicenseStatus, "license_starts_at": ctx.Request().Input("license_starts_at"), "license_ends_at": ctx.Request().Input("license_ends_at"), "license_duration_unit": unit, "license_duration_count": count}
	fields := map[string]string{}
	if in.Name == "" || len(in.Name) > 200 {
		fields["name"] = corehttp.Text(ctx, "tenancy.enter_a_tenant_name_of_up", nil)
	}
	if _, err := domain.NormalizeSlug(in.Slug); err != nil {
		fields["slug"] = corehttp.Text(ctx, "tenancy.use_up_to_63_lowercase_letters", nil)
	}
	switch in.LicenseStatus {
	case domain.LicenseActive, domain.LicenseTrial, domain.LicenseSuspended, domain.LicenseExpired:
	default:
		fields["license_status"] = corehttp.Text(ctx, "tenancy.choose_a_licence_status", nil)
	}
	for key, target := range map[string]**time.Time{"license_starts_at": &in.LicenseStartsAt, "license_ends_at": &in.LicenseEndsAt} {
		if key == "license_ends_at" && unit != "" && unit != "keep" {
			continue
		}
		if value := strings.TrimSpace(ctx.Request().Input(key)); value != "" {
			parsed, err := time.Parse("2006-01-02", value)
			if err != nil {
				fields[key] = corehttp.Text(ctx, "tenancy.enter_a_valid_date", nil)
			} else {
				*target = &parsed
			}
		}
	}
	if unit != "" && unit != "keep" && unit != "none" {
		n, err := strconv.Atoi(count)
		in.LicenseDuration = &domain.LicenceDuration{Unit: unit, Count: n}
		if in.LicenseStartsAt == nil {
			fields["license_starts_at"] = corehttp.Text(ctx, "tenancy.enter_a_valid_date", nil)
		} else if end, durationErr := in.LicenseDuration.End(*in.LicenseStartsAt); err != nil || durationErr != nil {
			fields["license_duration_count"] = corehttp.Text(ctx, "tenancy.enter_a_valid_duration", nil)
		} else {
			in.LicenseEndsAt = &end
		}
	}
	if in.LicenseStartsAt != nil && in.LicenseEndsAt != nil && !in.LicenseStartsAt.Before(*in.LicenseEndsAt) {
		fields["license_ends_at"] = corehttp.Text(ctx, "tenancy.the_end_date_must_be_after", nil)
	}
	if len(fields) > 0 {
		return in, &LandlordValidationError{fields, old}
	}
	return in, nil
}
func ParseLandlordTier(ctx contractshttp.Context, code string) (contracts.TierInput, error) {
	in := contracts.TierInput{Code: code, Name: strings.TrimSpace(ctx.Request().Input("name")), Description: strings.TrimSpace(ctx.Request().Input("description")), Active: ctx.Request().Input("active") == "1"}
	fields := map[string]string{}
	if normalized, err := domain.NormalizeSlug(in.Code); code != "" && (err != nil || normalized != in.Code) {
		fields["code"] = corehttp.Text(ctx, "tenancy.use_up_to_63_lowercase_letters", nil)
	}
	if in.Name == "" || len(in.Name) > 200 {
		fields["name"] = corehttp.Text(ctx, "tenancy.enter_a_tier_name_of_up", nil)
	}
	if len(in.Description) > 10000 {
		fields["description"] = corehttp.Text(ctx, "tenancy.use_up_to_10_000_characters", nil)
	}
	if len(fields) > 0 {
		return in, &LandlordValidationError{fields, map[string]any{"code": in.Code, "name": in.Name, "description": in.Description, "active": in.Active}}
	}
	return in, nil
}
func LandlordConfirmation(ctx contractshttp.Context, field ...string) error {
	key := "confirm"
	if len(field) > 0 {
		key = field[0]
	}
	if ctx.Request().Input("confirm") != "1" {
		return &LandlordValidationError{Fields: map[string]string{key: corehttp.Text(ctx, "tenancy.confirm_that_you_understand_this_change", nil)}}
	}
	return nil
}

// TenantOwner is the name and email of a tenant owner to invite.
type TenantOwner struct{ Name, Email string }

// ParseTenantOwner reads the owner's name and email. It reads no password:
// the identity provider sends its own invitation (ADR-23 R43), and a
// password field a client still sends is ignored, never echoed back.
func ParseTenantOwner(ctx contractshttp.Context) (TenantOwner, error) {
	in := TenantOwner{Name: strings.TrimSpace(ctx.Request().Input("owner_name")), Email: strings.ToLower(strings.TrimSpace(ctx.Request().Input("owner_email")))}
	fields := map[string]string{}
	if in.Name == "" || len([]rune(in.Name)) > 200 {
		fields["owner_name"] = corehttp.Text(ctx, "tenancy.enter_an_owner_name_of_up", nil)
	}
	address, err := mail.ParseAddress(in.Email)
	if err != nil || address.Address != in.Email || len(in.Email) > 254 {
		fields["owner_email"] = corehttp.Text(ctx, "tenancy.enter_a_valid_email_address", nil)
	}
	if len(fields) > 0 {
		return in, &LandlordValidationError{Fields: fields, Old: map[string]any{"owner_name": in.Name, "owner_email": in.Email}}
	}
	return in, nil
}
