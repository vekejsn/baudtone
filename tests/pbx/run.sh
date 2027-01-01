#!/bin/sh
set -eu
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
CGO_ENABLED=0 GOOS=linux go test -c -tags pbx -o "$work/pbx.test" ./sip
run() {
    docker run --rm --network none --tmpfs /tmp --entrypoint sh \
        -v "$work/pbx.test:/pbx.test:ro" -v "$PWD/tests/pbx:/fixtures:ro" \
        -e BAUDTONE_PBX="$1" "$2" -ec '
        case "$BAUDTONE_PBX" in
            asterisk)
                cp /fixtures/*.conf /etc/asterisk/
                /usr/sbin/asterisk -f >/tmp/pbx.log 2>&1 & ;;
            freeswitch)
                mkdir -p /etc/freeswitch
                cp /fixtures/freeswitch.xml /etc/freeswitch/
                freeswitch -ncwait -nonat >/tmp/pbx.log 2>&1 || { tail -20 /tmp/pbx.log; exit 1; } ;;
        esac
        # Wait for the loopback UDP listener, including slow CI starts.
        for i in $(seq 1 100); do
            grep -q "0100007F:13C4 " /proc/net/udp && break
            sleep 0.1
        done
        grep -q "0100007F:13C4 " /proc/net/udp || { tail -20 /tmp/pbx.log; exit 1; }
        /pbx.test -test.run "^TestPBX$" -test.v -test.timeout 40s || { tail -20 /tmp/pbx.log; exit 1; }
    '
}
case "${1:-both}" in
    both|asterisk) run asterisk andrius/asterisk@sha256:9f613e30be131ccc5fa461c827ebbf7ec709be79afb293600be58c4e8e95a6e8 ;;
esac
case "${1:-both}" in
    both|freeswitch) run freeswitch safarov/freeswitch@sha256:b31c743f4c911a19687c61e3214968f2a24f93f9d3d667cc26284192e158ffc6 ;;
esac
