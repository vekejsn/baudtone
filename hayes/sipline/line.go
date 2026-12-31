// Package sipline connects a Hayes command port to a BaudTone SIP endpoint.
package sipline

import (
	"context"
	"errors"
	"strings"

	"github.com/emiago/sipgo"

	"baudtone"
	"baudtone/hayes"
	"baudtone/sip"
	"baudtone/stream"
)

// Line uses Server (host or host:port) to expand telephone numbers to SIP
// URIs. Explicit sip:user@host destinations do not require a default server.
type Line struct {
	Phone  *sip.Phone
	Modem  baudtone.Config
	Server string
}

func call(c *stream.Conn, err error) (*hayes.Call, error) {
	if err != nil {
		var reply *sipgo.ErrDialogResponse
		if errors.As(err, &reply) && (reply.Res.StatusCode == 486 || reply.Res.StatusCode == 600) {
			return nil, hayes.ErrBusy
		}
		return nil, err
	}
	s := c.Stats()
	return &hayes.Call{ReadWriteCloser: c, Rate: max(s.TxBitRate, s.RxBitRate)}, nil
}

func (l Line) Dial(ctx context.Context, dest string) (*hayes.Call, error) {
	if strings.HasPrefix(strings.ToLower(dest), "sip:") {
		dest = "sip:" + dest[4:]
	} else {
		if l.Server == "" {
			return nil, hayes.ErrNoDialTone
		}
		number := strings.NewReplacer(" ", "", "-", "", "(", "", ")", "").Replace(dest)
		if number == "" || strings.Trim(number, "0123456789+*#") != "" {
			return nil, baudtone.ErrConfig
		}
		dest = "sip:" + strings.ReplaceAll(number, "#", "%23") + "@" + l.Server
	}
	return call(l.Phone.Dial(ctx, dest, l.Modem))
}

type offer struct {
	*sip.Incoming
	cfg baudtone.Config
}

func (l Line) WaitRing(ctx context.Context) (hayes.Offer, error) {
	in, err := l.Phone.WaitRing(ctx)
	if err != nil {
		return nil, err
	}
	return offer{in, l.Modem}, nil
}
func (o offer) Answer(ctx context.Context) (*hayes.Call, error) {
	return call(o.Incoming.Answer(ctx, o.cfg))
}
