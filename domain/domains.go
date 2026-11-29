package domain

import "slices"

// CanonicalHost is the tenant's host for links built outside a request: its
// primary domain. When no domain is flagged primary (rows written before
// primary domains existed and not yet backfilled), it falls back to the first
// normalized host in lexical order, the rule used before. Unnormalizable
// hosts are ignored; ok is false when the tenant has no usable domain.
func CanonicalHost(domains []Domain) (host string, ok bool) {
	hosts := []string{}
	for _, registered := range domains {
		normalized, err := NormalizeHost(registered.Host)
		if err != nil {
			continue
		}
		if registered.Primary {
			return normalized, true
		}
		hosts = append(hosts, normalized)
	}
	if len(hosts) == 0 {
		return "", false
	}
	return slices.Min(hosts), true
}

// CheckRemoveDomain refuses removing an unknown host and the primary domain
// while other domains remain. The last domain may always be removed.
func CheckRemoveDomain(domains []Domain, host string) error {
	index := slices.IndexFunc(domains, func(d Domain) bool { return d.Host == host })
	if index < 0 {
		return ErrNotFound
	}
	if domains[index].Primary && len(domains) > 1 {
		return ErrPrimaryDomain
	}
	return nil
}

// CheckMakePrimary accepts only a host the tenant already owns.
func CheckMakePrimary(domains []Domain, host string) error {
	if !slices.ContainsFunc(domains, func(d Domain) bool { return d.Host == host }) {
		return ErrNotFound
	}
	return nil
}

// PrimaryHost is the host flagged primary, or "" when none is.
func PrimaryHost(domains []Domain) string {
	for _, d := range domains {
		if d.Primary {
			return d.Host
		}
	}
	return ""
}
