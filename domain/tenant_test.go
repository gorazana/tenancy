package domain

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"strings"
	"testing"
	"time"
)

func TestNormalizeHostUsesExactHostOnly(t *testing.T) {
	for input, want := range map[string]string{"Tenant.Example.COM:8443": "tenant.example.com", "tenant.example.com.": "tenant.example.com", "localhost:3000": "localhost", "127.0.0.1:3000": "127.0.0.1", "[::1]:3000": "::1", "bücher.example": "xn--bcher-kva.example"} {
		got, err := NormalizeHost(input)
		if err != nil || got != want {
			t.Errorf("NormalizeHost(%q) = %q,%v; want %q", input, got, err, want)
		}
	}
	for _, input := range []string{"https://tenant.example.com", "*.example.com", "user@example.com", "tenant.example.com/path", "tenant.example.com:abc", "tenant.example.com:0", "tenant.example.com:99999", "tenant_example.com", "a..example.com", "tenant.example.com\r\nX-Tenant:other"} {
		if _, err := NormalizeHost(input); err == nil {
			t.Errorf("accepted invalid host %q", input)
		}
	}
}
func TestTenantJSONDoesNotRevealMoveInternals(t *testing.T) {
	data, err := json.Marshal(Tenant{ID: 1, PendingConnection: "private-target", CleanupConnection: "retired-source"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "private-target") || strings.Contains(string(data), "retired-source") {
		t.Fatal(string(data))
	}
}

func TestNormalizeSlugRejectsPathAndSeparatorAmbiguity(t *testing.T) {
	if got, err := NormalizeSlug(" Primary-Tenant "); err != nil || got != "primary-tenant" {
		t.Fatalf("slug = %q,%v", got, err)
	}
	for _, value := range []string{"", "-tenant", "tenant-", "tenant/name", "tenant_name", strings.Repeat("a", 64)} {
		if _, err := NormalizeSlug(value); err == nil {
			t.Errorf("accepted invalid slug %q", value)
		}
	}
}

func TestSlugFromName(t *testing.T) {
	for name, want := range map[string]string{"St. Mary’s Academy": "st-mary-s-academy", "École Élémentaire  Nord": "ecole-elementaire-nord", "  ---  ": "", "Year 7 & 8": "year-7-8"} {
		if got := SlugFromName(name); got != want {
			t.Errorf("SlugFromName(%q) = %q, want %q", name, got, want)
		}
		if got := SlugFromName(name); got != "" {
			if _, err := NormalizeSlug(got); err != nil {
				t.Errorf("derived slug %q is invalid", got)
			}
		}
	}
	if long := SlugFromName(strings.Repeat("abc ", 40)); len(long) > 63 || strings.HasSuffix(long, "-") {
		t.Fatalf("long slug = %q", long)
	}
}

func TestProfileNormalizeAndLogoType(t *testing.T) {
	p, errs := Profile{Email: " office@tenant.example ", Website: "tenant.example", Phone: "+44 (0)20 7946-0000", City: "  Leeds "}.Normalize()
	if len(errs) != 0 || p.Website != "https://tenant.example" || p.City != "Leeds" || p.Email != "office@tenant.example" {
		t.Fatalf("normalize = %#v %v", p, errs)
	}
	if _, errs = (Profile{Email: "not mail", Website: "javascript:alert(1)", Phone: "call me"}).Normalize(); errs["email"] == "" || errs["website"] == "" || errs["phone"] == "" {
		t.Fatalf("invalid profile accepted: %v", errs)
	}
	encode := func(width, height int) []byte {
		var out bytes.Buffer
		if err := png.Encode(&out, image.NewGray(image.Rect(0, 0, width, height))); err != nil {
			t.Fatal(err)
		}
		return out.Bytes()
	}
	if ext, _, ok := LogoType(encode(4, 3)); !ok || ext != "png" {
		t.Fatal("png not recognised")
	}
	// SEC-017: magic bytes alone, or a picture larger than MaxLogoSide, fail.
	if _, _, ok := LogoType([]byte("\x89PNG\r\n\x1a\nrest")); ok {
		t.Fatal("png signature without a valid header accepted")
	}
	if _, _, ok := LogoType(encode(MaxLogoSide+1, 1)); ok {
		t.Fatal("oversized png accepted")
	}
	webp := func(width, height int) []byte {
		bits := uint32(width-1) | uint32(height-1)<<14
		header := []byte("RIFF\x00\x00\x00\x00WEBPVP8L\x00\x00\x00\x00\x2f")
		return append(header, byte(bits), byte(bits>>8), byte(bits>>16), byte(bits>>24), 0, 0, 0, 0, 0)
	}
	// WebP cannot be re-encoded without a decoder, so it is refused rather
	// than stored with whatever it embeds.
	if _, _, ok := LogoType(webp(64, 32)); ok {
		t.Fatal("webp accepted as a logo")
	}
	if _, _, ok := LogoType([]byte("<svg onload=alert(1)>")); ok {
		t.Fatal("svg accepted as a logo")
	}
}

func TestProfileHostLogoURLCarriesTheProfileVersion(t *testing.T) {
	changed := time.Unix(1700000000, 0)
	if got := (Profile{UpdatedAt: &changed}).HostLogoURL(); got != "/tenant-logo?v=1700000000" {
		t.Fatalf("HostLogoURL = %q", got)
	}
	if got := (Profile{}).LogoVersion(); got != "0" {
		t.Fatalf("LogoVersion without a change time = %q", got)
	}
}
