package contacts

import (
	"slices"
	"strconv"

	"github.com/useopendesk/opendesk/internal/domain"
	"github.com/useopendesk/opendesk/internal/helpdesk/hd"
	"github.com/useopendesk/opendesk/internal/httpx"
)

// A company's domains (contracts/api.md "Company domains"): domain is the primary, domains the
// whole list with the primary first.

// nextDomains is the company's whole list after the write, primary first; cur is the list it has.
// domains replaces the list. domain alone sets the primary: one of the extras swaps places with
// it, a new one replaces it and leaves the extras, and clearing it promotes the first extra.
func (b *companyWriteBody) nextDomains(cur []string) ([]string, error) {
	primary, err := cleanDomain(b.Domain.Value)
	if err != nil {
		return nil, err
	}
	next := slices.Clone(cur)
	switch {
	case b.Domains != nil:
		if next, err = cleanDomains(*b.Domains); err != nil {
			return nil, err
		}
		if b.Domain.Set && primary != first(next) {
			return nil, httpx.Validation("domain must be the first of domains, or leave one of them out")
		}
	case !b.Domain.Set:
		return cur, nil
	case primary == "":
		next = next[min(1, len(next)):]
	case slices.Contains(next, primary):
		i := slices.Index(next, primary)
		next[0], next[i] = next[i], next[0]
	case len(next) == 0:
		next = []string{primary}
	default:
		next[0] = primary
	}
	for _, d := range next {
		// One the company already has stays; only a newly set one is refused.
		if domain.PublicMailDomain(d) && !slices.Contains(cur, d) {
			return nil, httpx.Validation(d + " is a public email provider, so it can't be a company's domain")
		}
	}
	return next, nil
}

// cleanDomains is a list of domains as it is kept: each as cleanDomain keeps it, without blanks
// and repeats, in the order given.
func cleanDomains(list []string) ([]string, error) {
	out := []string{}
	for _, raw := range list {
		d, err := cleanDomain(raw)
		if err != nil {
			return nil, httpx.Validation("domains must be domain names like example.com, and " + strconv.Quote(hd.Truncate(raw, 100)) + " is not one")
		}
		if d != "" && !slices.Contains(out, d) {
			out = append(out, d)
		}
	}
	return out, nil
}

func first(list []string) string {
	if len(list) == 0 {
		return ""
	}
	return list[0]
}
