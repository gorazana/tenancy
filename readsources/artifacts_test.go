package readsources

import (
	"context"
	"testing"

	corecontracts "github.com/gorazana/core/contracts"
	kernelscope "github.com/gorazana/core/kernel/scope"
	"github.com/gorazana/core/kernel/subject"
	"github.com/gorazana/core/readsource"
	tenancycontracts "github.com/gorazana/tenancy/contracts"
)

func deniedArtifactChecker(context.Context, string, ...subject.Ref) (bool, error) {
	return false, nil
}
func TestArtifactRejectsRevokedSourceAuthority(t *testing.T) {
	s := &CurrentProfile{Allows: deniedArtifactChecker}
	ctx := tenancycontracts.WithStore(kernelscope.With(context.Background(), kernelscope.Scope{Tenant: 1, Actor: kernelscope.Actor{Kind: kernelscope.User, ID: 2}}), "test")
	who := corecontracts.ReadActor{UserID: 2}
	identity, err := readsource.NewArtifactIdentity(ctx, who, s.Schema(), []string{"current"}, []string{"name"})
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := readsource.SealArtifact(s.Schema(), 1, artifactProof{Identity: identity})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AuthorizeArtifact(ctx, who, receipt); err == nil {
		t.Fatal("revoked provider authority accepted")
	}
	if _, _, err := s.ResolveArtifact(ctx, who, []string{"current"}, []string{"name"}); err == nil {
		t.Fatal("unauthorized capture accepted")
	}
}
