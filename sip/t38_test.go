package sip

import (
	"strings"
	"testing"
)

func TestRelayOffer(t *testing.T) {
	const offer = "v=0\r\nc=IN IP4 192.0.2.1\r\nm=image 4100 UDPTL t38\r\n" +
		"c=IN IP4 192.0.2.2\r\na=T38FaxVersion:0\r\na=T38MaxBitRate:9600\r\n" +
		"a=T38FaxMaxDatagram:180\r\na=T38FaxRateManagement:transferredTCF\r\n" +
		"a=T38FaxUdpEC:t38UDPRedundancy\r\n"
	peer, p, err := parseRelay([]byte(offer))
	if err != nil || peer.String() != "192.0.2.2:4100" || p.Version != 0 || p.MaxDatagram != 180 || p.MaxBitRate != 9600 {
		t.Fatalf("%v %+v %v", peer, p, err)
	}
	for from, to := range map[string]string{
		"4100": "0", "UDPTL": "RTP/AVP", "180": "32", "transferredTCF": "localTCF",
		"t38UDPRedundancy": "t38UDPFEC", "192.0.2.2": "0.0.0.0",
	} {
		if _, _, err := parseRelay([]byte(strings.Replace(offer, from, to, 1))); err == nil {
			t.Errorf("accepted %q", to)
		}
	}
}
