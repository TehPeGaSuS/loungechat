package core

import (
	"testing"

	"gopkg.in/irc.v4"
)

func TestWhoisFormat(t *testing.T) {
	cases := map[string]string{
		":s 311 me PeGaSuS KRNLPNC suporte.PTirc.org * :..-. linktree":              "(KRNLPNC@suporte.PTirc.org): ..-. linktree",
		":s 379 me PeGaSuS :is using modes +iorstwxzIW os":                          "is using modes +iorstwxzIW os",
		":s 378 me PeGaSuS :is connecting from KRNLPNC@2a01::b00b 2a01::b00b":       "is connecting from KRNLPNC@2a01::b00b 2a01::b00b",
		":s 307 me PeGaSuS :is identified for this nick":                            "is identified for this nick",
		":s 319 me PeGaSuS :~@#test &@#lisboa +#idleGame ":                          "~@#test &@#lisboa +#idleGame",
		":s 312 me PeGaSuS omega.ptirc.org :Omega Server (ω)":                       "omega.ptirc.org (Omega Server (ω))",
		":s 313 me PeGaSuS :is an IRC Operator (James) [netadmin-x-override]":       "is an IRC Operator (James) [netadmin-x-override]",
		":s 671 me PeGaSuS :is using a Secure Connection [TLSv1.3/X25519MLKEM768]":  "is using a Secure Connection [TLSv1.3/X25519MLKEM768]",
		":s 276 me PeGaSuS :has client certificate fingerprint a1e2":                "has client certificate fingerprint a1e2",
		":s 320 me PeGaSuS :is in security-groups: known-users,James,tls-users":     "is in security-groups: known-users,James,tls-users",
		":s 320 me PeGaSuS :is using an IP with a reputation score of 10000":        "is using an IP with a reputation score of 10000",
		":s 344 me PeGaSuS DE :is connecting from Germany":                          "is connecting from Germany (DE)",
		":s 569 me PeGaSuS 24940 :is connecting from AS24940 [Hetzner Online GmbH]": "is connecting from AS24940 [Hetzner Online GmbH] (24940)",
		":s 330 me PeGaSuS James :is logged in as":                                  "is logged in as James",
		":s 318 me PeGaSuS :End of /WHOIS list.":                                    "End of /WHOIS list.",
	}
	if got := humanDur(3842e9); got != "01 hour 04 minutes 02 seconds" {
		t.Errorf("idle: %q", got)
	}
	if got := humanDur(90061e9); got != "1 day, 01 hour 01 minute 01 second" {
		t.Errorf("idle: %q", got)
	}
	whoisText(irc.MustParseMessage(":s 350 me x :y")) // must not panic
	for line, want := range cases {
		m := irc.MustParseMessage(line)
		got := whoisText(m)
		if got != want {
			t.Errorf("%s\n got  %q\n want %q", line, got, want)
		}
	}
}
