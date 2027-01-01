package domain

import "strings"

// publicMailDomains are providers anyone can sign up to.
var publicMailDomains = map[string]bool{
	"gmail.com": true, "googlemail.com": true, "outlook.com": true, "hotmail.com": true, "live.com": true,
	"msn.com": true, "yahoo.com": true, "ymail.com": true, "icloud.com": true, "me.com": true, "mac.com": true,
	"aol.com": true, "proton.me": true, "protonmail.com": true, "pm.me": true, "gmx.com": true, "gmx.net": true,
	"mail.com": true, "yandex.com": true, "yandex.ru": true, "zoho.com": true, "fastmail.com": true,
}

// PublicMailDomain reports a provider anyone can sign up to (gmail.com, outlook.com and the like):
// its users have nothing in common but the provider. A mailbox never trusts such a domain as a
// form sender, and it is never a company's.
func PublicMailDomain(d string) bool { return publicMailDomains[strings.ToLower(d)] }
