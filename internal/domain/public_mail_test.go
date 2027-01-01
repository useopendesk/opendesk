package domain

import "testing"

func TestPublicMailDomain(t *testing.T) {
	for _, d := range []string{"gmail.com", "Gmail.com", "web.de", "yahoo.co.uk", "t-online.de", "freemail.hu", "qq.com"} {
		if !PublicMailDomain(d) {
			t.Errorf("%s is open to anyone, so it is never a company's", d)
		}
	}
	for _, d := range []string{"", "opendesk.sh", "mail.acme.com", "notgmail.com", "gmail.com.acme.io"} {
		if PublicMailDomain(d) {
			t.Errorf("%s was taken for a public provider", d)
		}
	}
}
