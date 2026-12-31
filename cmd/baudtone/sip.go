package main

import (
	"flag"
	"net"
	"os"
	"strconv"

	"baudtone/sip"
)

type sipFlags struct {
	bind, codec, username string
}

func addSIPFlags(fs *flag.FlagSet, bind string) *sipFlags {
	f := new(sipFlags)
	fs.StringVar(&f.bind, "bind", bind, "local SIP UDP address (IP:port)")
	fs.StringVar(&f.codec, "codec", "pcma", "pcma or pcmu")
	fs.StringVar(&f.username, "username", "", "outgoing digest username (password: BAUDTONE_SIP_PASSWORD)")
	return f
}

func (f *sipFlags) validCodec() bool {
	return f.codec == "pcma" || f.codec == "pcmu"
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
		BindHost: host, BindPort: n, MuLaw: f.codec == "pcmu",
		Username: f.username, Password: os.Getenv("BAUDTONE_SIP_PASSWORD"),
	})
}
