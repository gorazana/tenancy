package usecases

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"

	"github.com/gorazana/tenancy/domain"
)

type messageProvisioner struct {
	fakeProvisioner
	err error
}

func (p *messageProvisioner) Probe(ctx context.Context, database domain.Database) (string, error) {
	if p.err != nil {
		return "", p.err
	}
	return p.fakeProvisioner.Probe(ctx, database)
}

func TestDatabaseHealthMessagesUseEverydayWordsAndKeepRecoveryIdentifiers(t *testing.T) {
	for _, tc := range []struct {
		name, severity, recovery string
		owner                    uint
		err                      error
		repointed                bool
	}{
		{name: "unreachable", owner: 9, severity: "danger", err: errors.New("connection refused"), recovery: "connection refused"},
		{name: "missing server", owner: 9, severity: "danger", err: domain.ErrServerMissing, recovery: "TENANT_SERVER"},
		{name: "repointed server", owner: 9, severity: "danger", repointed: true, recovery: "original connection settings"},
		{name: "unused database", severity: "warning", recovery: "artisan tenant:databases --prune"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			registry := &fakeRegistry{databases: []domain.Database{{ID: "sample-database", Connection: "tdb_sample", Server: "main"}}}
			tenants := &fakeTenants{tenants: map[uint]*domain.Tenant{}}
			if tc.owner != 0 {
				tenants.tenants[tc.owner] = &domain.Tenant{ID: tc.owner, Connection: "tdb_sample"}
			}
			provisioner := &messageProvisioner{fakeProvisioner: fakeProvisioner{repointed: tc.repointed}, err: tc.err}
			databases := NewDatabases(registry, provisioner, tenants, tenants, tenants, nil, "shared")
			problems, err := databases.Health(context.Background(), true)
			if err != nil || len(problems) != 1 {
				t.Fatalf("health = %+v, %v", problems, err)
			}
			problem := problems[0]
			if problem.Tenant != tc.owner || problem.Severity != tc.severity || !strings.Contains(problem.Message, tc.recovery) {
				t.Fatalf("ownership, severity or recovery instruction changed: %+v", problem)
			}
			prose := strings.NewReplacer("TENANT_SERVER", "", "artisan tenant:databases --prune", "").Replace(problem.Message)
			if regexp.MustCompile(`(?i)\btenants?\b`).MatchString(prose) {
				t.Fatalf("operator alert exposes developer vocabulary: %q", problem.Message)
			}
		})
	}
}
