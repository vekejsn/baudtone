package main

import (
	"flag"
	"net"
	"os"
	"strconv"
	"strings"

	"baudtone/sip"
)

type sipFlags struct {
	bind, codec, username string
}

func addSIPFlags(fs *flag.FlagSet, bind string, fax bool) *sipFlags {
	f := new(sipFlags)
	fs.StringVar(&f.bind, "bind", bind, "local SIP UDP address (IP:port)")
	help := "ordered SIP codecs: pcma, pcmu"
	if !fax {
		help += ", g726-16/24/32/40, g722 (comma-separated)"
	}
	fs.StringVar(&f.codec, "codec", "pcma,pcmu", help)
	fs.StringVar(&f.username, "username", "", "outgoing digest username (password: BAUDTONE_SIP_PASSWORD)")
	return f
}

func (f *sipFlags) g711Only() bool {
	for _, name := range strings.Split(f.codec, ",") {
		switch strings.ToLower(strings.TrimSpace(name)) {
		case "pcma", "pcmu":
		default:
			return false
		}
	}
	return true
}

func (f *sipFlags) open() (*sip.Phone, error) {
	host, port, err := net.SplitHostPort(f.bind)
	if err != nil {
		return nil, err
	}
	n, err := strconv.Atoi(port)
	if err != nil {
		return nil, err
	}
	return sip.New(sip.Config{
		BindHost: host, BindPort: n, Codecs: strings.Split(f.codec, ","),
		Username: f.username, Password: os.Getenv("BAUDTONE_SIP_PASSWORD"),
	})
}
