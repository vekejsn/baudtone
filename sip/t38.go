package sip

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"time"

	bt "baudtone"
	"baudtone/t38"
)

type relayCall struct {
	a      *audio
	conn   *net.UDPConn
	peer   netip.AddrPort
	params t38.Parameters
}

func (c *relayCall) Parameters() t38.Parameters { return c.params }
func (c *relayCall) Read(b []byte) (int, error) {
	for {
		n, src, err := c.conn.ReadFromUDPAddrPort(b)
		if err != nil {
			return 0, err
		}
		if src.Addr().Unmap() == c.peer.Addr() && src.Port() == c.peer.Port() {
			return n, nil
		}
	}
}
func (c *relayCall) Write(b []byte) (int, error) {
	if len(b) > c.params.MaxDatagram {
		return 0, t38.ErrPacket
	}
	return c.conn.WriteToUDPAddrPort(b, c.peer)
}
func (c *relayCall) Close() error {
	c.conn.Close()
	return c.a.Close()
}

func (c *relayCall) start(p *Phone) {
	c.a.watch(p)
	go func() { <-c.a.closed; c.conn.Close() }()
}

func (p *Phone) newRelay() (*relayCall, error) {
	addr := &net.UDPAddr{IP: net.ParseIP(p.cfg.BindHost)}
	conn, err := net.ListenUDP("udp", addr)
	if err != nil {
		return nil, err
	}
	return &relayCall{conn: conn, params: t38.Parameters{Version: 1, MaxDatagram: t38.MaxDatagram, MaxBitRate: 14400}}, nil
}

func (c *relayCall) sdp() []byte {
	addr := c.conn.LocalAddr().(*net.UDPAddr)
	family := "IP4"
	if addr.IP.To4() == nil {
		family = "IP6"
	}
	return []byte(fmt.Sprintf("v=0\r\no=- %d 1 IN %s %s\r\ns=Fax\r\nc=IN %s %s\r\nt=0 0\r\n"+
		"m=image %d udptl t38\r\na=T38FaxVersion:%d\r\na=T38MaxBitRate:%d\r\n"+
		"a=T38FaxRateManagement:transferredTCF\r\na=T38FaxMaxDatagram:%d\r\na=T38FaxUdpEC:t38UDPRedundancy\r\n",
		time.Now().UnixNano(), family, addr.IP, family, addr.IP, addr.Port, c.params.Version, c.params.MaxBitRate, t38.MaxDatagram))
}

// Accept a single image stream with transferred TCF and UDPTL redundancy.
func parseRelay(body []byte) (netip.AddrPort, t38.Parameters, error) {
	var ip netip.Addr
	var port int
	p := t38.Parameters{MaxDatagram: 400, MaxBitRate: 14400}
	invalid := func() (netip.AddrPort, t38.Parameters, error) { return netip.AddrPort{}, t38.Parameters{}, bt.ErrMode }
	for _, s := range strings.Split(strings.ToLower(string(body)), "\n") {
		key, v, _ := strings.Cut(strings.TrimSpace(s), "=")
		switch key {
		case "m":
			f := strings.Fields(v)
			if port != 0 || len(f) != 4 || f[0] != "image" || f[2] != "udptl" || f[3] != "t38" {
				return invalid()
			}
			port, _ = strconv.Atoi(f[1])
			if port < 1 || port > 65535 {
				return invalid()
			}
		case "c":
			f := strings.Fields(v)
			if len(f) != 3 || f[0] != "in" {
				return invalid()
			}
			ip, _ = netip.ParseAddr(f[2])
			ip = ip.Unmap()
			if !ip.IsValid() || ip.IsUnspecified() || ip.IsMulticast() || ip.Is4() && f[1] != "ip4" || ip.Is6() && f[1] != "ip6" {
				return invalid()
			}
		case "a":
			name, value, _ := strings.Cut(v, ":")
			switch name {
			case "t38faxversion":
				n, err := strconv.Atoi(value)
				if err != nil || n < 0 {
					return invalid()
				}
				p.Version = min(n, 1)
			case "t38maxbitrate", "t38faxmaxbitrate":
				n, err := strconv.Atoi(value)
				if err != nil || n < 2400 {
					return invalid()
				}
				p.MaxBitRate = min(n, 14400) / 2400 * 2400
			case "t38faxmaxdatagram":
				n, err := strconv.Atoi(value)
				if err != nil || n < 48 {
					return invalid()
				}
				p.MaxDatagram = min(n, t38.MaxDatagram)
			case "t38faxratemanagement":
				if value != "transferredtcf" {
					return invalid()
				}
			case "t38faxudpec":
				if value != "t38udpredundancy" {
					return invalid()
				}
			}
		}
	}
	if port == 0 || !ip.IsValid() {
		return invalid()
	}
	return netip.AddrPortFrom(ip, uint16(port)), p, nil
}

// OffersT38 reports a usable initial image/UDPTL offer.
func (i *Incoming) OffersT38() bool {
	_, _, err := parseRelay(i.dialog.InviteRequest.Body())
	return err == nil
}

// DialT38 starts an image-only SIP session, without a preceding voice call.
func (p *Phone) DialT38(ctx context.Context, uri string) (t38.Transport, error) {
	target, err := p.target(uri)
	if err != nil {
		return nil, err
	}
	c, err := p.newRelay()
	if err != nil {
		return nil, err
	}
	d, err := p.invite(ctx, target, false, c.sdp())
	if err != nil {
		c.conn.Close()
		return nil, err
	}
	c.a = newAudio(d)
	c.peer, c.params, err = parseRelay(d.InviteResponse.Body())
	if err != nil {
		c.Close()
		return nil, err
	}
	c.start(p)
	return c, nil
}

// AcceptT38 waits for a call and answers a direct image/UDPTL offer.
// Close the returned transport when the fax session ends.
func (p *Phone) AcceptT38(ctx context.Context) (t38.Transport, error) {
	i, err := p.WaitRing(ctx)
	if err != nil {
		return nil, err
	}
	return i.AnswerT38(ctx)
}

// AnswerT38 accepts the current image offer or rejects incompatible media.
func (i *Incoming) AnswerT38(ctx context.Context) (t38.Transport, error) {
	if err := i.claim(ctx); err != nil {
		return nil, err
	}
	peer, params, err := parseRelay(i.dialog.InviteRequest.Body())
	if err != nil {
		return nil, i.decline(488, "Not Acceptable Here", err)
	}
	c, err := i.phone.newRelay()
	if err != nil {
		return nil, i.decline(500, "Media unavailable", err)
	}
	c.peer, c.params, c.a = peer, params, i.audio
	if err = i.dialog.RespondSDP(c.sdp()); err != nil {
		c.conn.Close()
		close(i.audio.closed)
		return nil, err
	}
	c.start(i.phone)
	return c, nil
}
