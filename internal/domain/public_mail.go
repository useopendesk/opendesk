package domain

import "strings"

// publicMailDomains are providers anyone can sign up to.
var publicMailDomains = map[string]bool{
	"gmail.com": true, "googlemail.com": true, "outlook.com": true, "hotmail.com": true, "live.com": true,
	"msn.com": true, "yahoo.com": true, "ymail.com": true, "icloud.com": true, "me.com": true, "mac.com": true,
	"aol.com": true, "proton.me": true, "protonmail.com": true, "pm.me": true, "gmx.com": true, "gmx.net": true,
	"mail.com": true, "yandex.com": true, "yandex.ru": true, "zoho.com": true, "fastmail.com": true,
	"zohomail.com": true, "yandex.by": true, "yandex.kz": true, "mail.ru": true, "bk.ru": true, "inbox.ru": true, "list.ru": true, "rambler.ru": true, "ukr.net": true,
	"hey.com": true, "hushmail.com": true, "tutanota.com": true, "tuta.com": true, "tuta.io": true, "duck.com": true, "email.com": true, "usa.com": true,
	"outlook.de": true, "outlook.fr": true, "outlook.es": true, "outlook.it": true, "hotmail.co.uk": true, "hotmail.de": true, "hotmail.es": true, "hotmail.fr": true, "hotmail.it": true,
	"live.co.uk": true, "live.de": true, "live.fr": true, "live.it": true, "live.nl": true,
	"yahoo.ca": true, "yahoo.co.in": true, "yahoo.co.jp": true, "yahoo.co.uk": true, "yahoo.com.ar": true, "yahoo.com.au": true, "yahoo.com.br": true, "yahoo.com.mx": true,
	"yahoo.de": true, "yahoo.es": true, "yahoo.fr": true, "yahoo.in": true, "yahoo.it": true, "rocketmail.com": true, "aol.de": true, "aol.co.uk": true,
	"gmx.at": true, "gmx.ch": true, "gmx.de": true, "web.de": true, "t-online.de": true, "freenet.de": true, "arcor.de": true, "bluewin.ch": true,
	"orange.fr": true, "wanadoo.fr": true, "free.fr": true, "laposte.net": true, "sfr.fr": true, "neuf.fr": true, "libero.it": true, "virgilio.it": true, "tiscali.it": true, "alice.it": true,
	"btinternet.com": true, "ntlworld.com": true, "ziggo.nl": true, "kpnmail.nl": true, "home.nl": true, "telenet.be": true, "skynet.be": true,
	"seznam.cz": true, "centrum.cz": true, "email.cz": true, "azet.sk": true, "wp.pl": true, "o2.pl": true, "onet.pl": true, "interia.pl": true, "op.pl": true, "freemail.hu": true, "citromail.hu": true, "abv.bg": true,
	"comcast.net": true, "verizon.net": true, "att.net": true, "sbcglobal.net": true, "bellsouth.net": true, "cox.net": true, "charter.net": true,
	"uol.com.br": true, "bol.com.br": true, "terra.com.br": true, "bigpond.com": true, "optusnet.com.au": true, "walla.co.il": true, "walla.com": true,
	"qq.com": true, "foxmail.com": true, "163.com": true, "126.com": true, "sina.com": true, "yeah.net": true, "naver.com": true, "hanmail.net": true, "daum.net": true, "rediffmail.com": true,
}

// PublicMailDomain reports a provider anyone can sign up to (gmail.com, outlook.com and the like):
// its users have nothing in common but the provider. A mailbox never trusts such a domain as a
// form sender, and it is never a company's.
func PublicMailDomain(d string) bool { return publicMailDomains[strings.ToLower(d)] }
