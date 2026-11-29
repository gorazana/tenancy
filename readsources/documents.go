package readsources

import corecontracts "github.com/gorazana/core/contracts"

const OrganisationSubject = "organisation"

// DocumentProfiles is an explicit optional consumer extension. It does not
// rename organisation fields to person fields or broaden read permissions.
func (*CurrentProfile) DocumentProfiles() []corecontracts.DocumentProfile {
	return []corecontracts.DocumentProfile{{ID: "tenancy.organisation", Labels: labels("Profile documents", "Documents de profil"), TemplateSchemaID: OrganisationSubject, SourceSchemaID: SchemaID, SourceSchemaVersion: SchemaVersion,
		Kinds:                []string{corecontracts.DocumentKindIDCard, corecontracts.DocumentKindList, corecontracts.DocumentKindCertificate, corecontracts.DocumentKindLetter, corecontracts.DocumentKindReport, corecontracts.DocumentKindCustom},
		RequiredCapabilities: []string{corecontracts.DataCapabilityScalar, corecontracts.DataCapabilityMedia}}}
}

// DocumentPack registers a vocabulary only: no design, publication, live
// record or stored tenant value is fabricated by installing the provider.
func DocumentPack() corecontracts.DocumentTemplatePack {
	source := (&CurrentProfile{}).Schema()
	samples := map[string]string{"name": "Sample workspace", "contact": "Sample Contact", "motto": "A sample motto", "phone": "+00 000 000 000", "email": "contact@example.test", "website": "https://example.test", "address": "100 Example Street", "city": "Example City", "region": "Example Region", "postal_code": "00000", "country": "Example Country"}
	fields := make([]corecontracts.DocumentSubjectField, 0, len(source.Fields))
	for _, field := range source.Fields {
		typ := "text"
		if field.Type.Kind == corecontracts.DataMediaKind {
			typ = "image"
		} else if field.Type.Semantic == "common.email.v1" {
			typ = "email"
		}
		fields = append(fields, corecontracts.DocumentSubjectField{Key: field.Key, Labels: field.Labels, Type: typ, Sample: samples[field.Key]})
	}
	return corecontracts.DocumentTemplatePack{ID: "tenancy.organisation", Owner: "tenancy", Labels: labels("Profile fields", "Champs du profil"), Subjects: []corecontracts.DocumentSubject{{Key: OrganisationSubject, Labels: labels("Workspace profile", "Profil de l’espace"), Fields: fields}}}
}
