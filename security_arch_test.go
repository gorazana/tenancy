package tenancymodule

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/goravel/framework/contracts/binding"
	"github.com/gorazana/core/module/manifest"
)

// ADR-23 R59.8.1: no non-optional security.* requirement and no
// security.identity or security.permissions entry.
func TestArchManifestHasNoMandatorySecurityRequirement(t *testing.T) {
	raw, err := os.ReadFile("module.json")
	if err != nil {
		t.Fatal(err)
	}
	metadata, err := manifest.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	for _, requirement := range metadata.Requires {
		if !strings.HasPrefix(requirement.Capability, "security.") {
			continue
		}
		if !requirement.Optional || requirement.Capability == "security.identity" || requirement.Capability == "security.permissions" {
			t.Errorf("forbidden security requirement: %+v", requirement)
		}
	}
}

// ADR-23 R59.8.1: no provider lists a security.* binding as a dependency.
func TestArchProvidersDependOnNoSecurityBinding(t *testing.T) {
	for _, provider := range Module().Providers() {
		related, ok := provider.(interface{ Relationship() binding.Relationship })
		if !ok {
			continue
		}
		for _, dependency := range related.Relationship().Dependencies {
			if strings.HasPrefix(dependency, "security.") {
				t.Errorf("%T depends on %s", provider, dependency)
			}
		}
	}
}

// sourceFiles lists the module's non-test Go files (the _testbench module and
// hidden directories excluded), relative to the module root.
func sourceFiles(t *testing.T) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if path != "." && (strings.HasPrefix(entry.Name(), "_") || strings.HasPrefix(entry.Name(), ".") || entry.Name() == "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(path)] = string(raw)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// ADR-23 R59.8.1: tenancy never resolves Identity or Permissions itself.
func TestArchNoIdentityOrPermissionsBinding(t *testing.T) {
	for path, source := range sourceFiles(t) {
		for _, name := range []string{"security.IdentityBinding", "security.PermissionsBinding"} {
			if strings.Contains(source, name) {
				t.Errorf("%s references %s", path, name)
			}
		}
	}
}

// ADR-23 R59.8.2 point 5 and R59.10: only test support (testing/) puts the
// System actor in scope; core sets it for commands. This mirrors core's P-11,
// which tenancy's testbench gates do not run (no archtest.Package here).
func TestArchOnlyTestSupportConstructsSystem(t *testing.T) {
	construct := regexp.MustCompile(`Kind:\s*\w*\.?System\b|WithActor\([^)]*System`)
	for path, source := range sourceFiles(t) {
		if strings.HasPrefix(path, "testing/") {
			continue
		}
		if construct.MatchString(source) {
			t.Errorf("%s constructs the System actor", path)
		}
	}
}

// ADR-23 R59.8.4: no file under readsources/ substitutes the actor.
func TestArchReadSourcesNeverCallWithActor(t *testing.T) {
	entries, err := os.ReadDir("readsources")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		raw, err := os.ReadFile(filepath.Join("readsources", entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "WithActor(") {
			t.Errorf("readsources/%s calls scope.WithActor", entry.Name())
		}
	}
}

// ADR-23 R62.5, R62.6: no non-test file passes a link or its URL to a
// logger, corehttp.Audit, errs.With, old input or a flash other than
// FlashSecret: a grep rule over those call sites.
func TestArchLinksReachOnlyTheirOneTimeReveal(t *testing.T) {
	sink := regexp.MustCompile(`\.(Warningf|Infof|Errorf|Debugf|Printf|Warning|Info|Error|Line)\(|corehttp\.Audit\(|\.With\(|FlashNotice\(|FlashStatus\(|FlashForm\(|\bOld:|old\[`)
	secret := regexp.MustCompile(`\.URL\b|\blink\b|\bLink\b`)
	literal := regexp.MustCompile(`"(\\.|[^"\\])*"`)
	for path, source := range sourceFiles(t) {
		for number, line := range strings.Split(source, "\n") {
			at := sink.FindStringIndex(line)
			if at == nil || !secret.MatchString(literal.ReplaceAllString(line[at[0]:], `""`)) {
				continue
			}
			// tenant:create prints the link once, on its own line, when it
			// was not emailed (ADR-23 R62.3); that is its reveal.
			if path == "console/create.go" && strings.TrimSpace(line) == "ctx.Line(outcome.Link.URL)" {
				continue
			}
			t.Errorf("%s:%d passes a link to a log, audit, error or flash: %s", path, number+1, strings.TrimSpace(line))
		}
	}
}

// ADR-23 R62.6: the deleted names stay deleted.
func TestArchRemovedOwnerFlowsStayRemoved(t *testing.T) {
	gone := regexp.MustCompile(`func \(a \*Manage\) Create\(|\binviteSingleOwner\b|\bErrOwnerNotInvited\b|tenancy\.owner\.password_reset|tenancy\.owner\.invitation_requested|\bProvisionOwner\b|\bOwnerID\b`)
	for path, source := range sourceFiles(t) {
		if match := gone.FindString(source); match != "" {
			t.Errorf("%s still has %s", path, match)
		}
	}
	for _, catalogue := range []string{"resources/lang/en.json", "resources/lang/fr.json"} {
		raw, err := os.ReadFile(catalogue)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "event_owner_password_reset") {
			t.Errorf("%s keeps event_owner_password_reset", catalogue)
		}
	}
}
