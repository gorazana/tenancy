package readsources

import (
	"context"
	corecontracts "github.com/gorazana/core/contracts"
	"github.com/gorazana/core/readsource"
)

var _ corecontracts.ArtifactSource = (*CurrentProfile)(nil)

type artifactProof struct {
	Identity readsource.ArtifactIdentity `json:"identity"`
}

func (s *CurrentProfile) ResolveArtifact(ctx context.Context, actor corecontracts.ReadActor, refs, fields []string) ([]corecontracts.ReadRecord, corecontracts.ReadArtifactAccess, error) {
	identity, err := readsource.NewArtifactIdentity(ctx, actor, s.Schema(), refs, fields)
	if err != nil {
		return nil, corecontracts.ReadArtifactAccess{}, err
	}
	rows, err := s.Resolve(ctx, actor, refs, fields)
	if err != nil {
		return nil, corecontracts.ReadArtifactAccess{}, err
	}
	receipt, err := readsource.SealArtifact(s.Schema(), 1, artifactProof{Identity: identity})
	return rows, receipt, err
}
func (s *CurrentProfile) AuthorizeArtifact(ctx context.Context, actor corecontracts.ReadActor, receipt corecontracts.ReadArtifactAccess) error {
	var proof artifactProof
	if err := readsource.DecodeArtifact(receipt, s.Schema(), 1, &proof); err != nil {
		return err
	}
	if err := proof.Identity.Validate(ctx, actor, s.Schema()); err != nil {
		return err
	}
	// All exposed fields share this provider's source permission; Resolve also
	// rechecks every record's existence in the trusted current tenant.
	_, err := s.Resolve(ctx, actor, proof.Identity.Refs, proof.Identity.Fields)
	return err
}
