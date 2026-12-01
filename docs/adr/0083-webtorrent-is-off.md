# ADR-0083: WebTorrent is off

**Status:** accepted
**Date:** 2026-11-30
**Related:** [ADR-0001](0001-egress-control-wireguard-netns.md), [ADR-0014](0014-download-engine.md), [ADR-0065](0065-socks5-from-the-web.md), [ADR-0067](0067-udp-trackers-through-the-proxy.md)

## The problem

Dependabot reported a critical flaw in `github.com/pion/dtls/v3` before
3.1.13: a handshake's signature scheme was not consistently checked against
the certificate's key, so a peer could be impersonated. The module comes with
`anacrolix/torrent`, for WebTorrent.

Following it showed that WebTorrent was on: it is the library's default, and
the engine never turned it off. A torrent or magnet that names a `ws://` or
`wss://` tracker had its tracker asked, and could then be given WebRTC peers.
The announce goes through the guard. The peers do not: pion opens its own UDP
sockets, which `DialForPeerConns`, the guarded dialer, a SOCKS5 proxy and the
in-process kill switch never see. Only a network namespace contains them. So
the vulnerable code could be reached, and behind a SOCKS5 proxy WebRTC could
show a peer the host's own address. The announce was seen in a test; the
peers' sockets were established by reading the library, not by capturing
traffic.

## Decisions

1. **`pion/dtls/v3` is 3.1.13,** the first fixed version.
2. **WebTorrent is off, in every mode.** Its trackers are the only way to its
   peers, so none is asked, from a .torrent or a magnet, and the DTLS code is
   not reached. It stays off when traffic is direct too: the kill switch is
   held by the same dialer.

## Consequences

- Browser-only WebTorrent peers are not used. Ordinary peers and HTTP and UDP
  trackers are unaffected; a torrent whose only trackers are WebSocket ones
  relies on DHT and peer exchange where those are on.
- The module is still compiled in, because the library imports it, so its
  advisories still matter.
