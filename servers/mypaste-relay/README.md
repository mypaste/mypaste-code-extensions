# mypaste-relay

The storage-forwarding relay for MyPaste's cross-device sync (D-1028). It is a
server the user runs on a LAN host, NAS or public server; the desktop host never
starts it. It holds no device private keys and never interprets ciphertext.

This is a server, not an installable MyPaste extension package.

```sh
go test ./...
```

The module path stays
`github.com/zhanghuid/mypaste-code-extensions/servers/mypaste-relay`
because that is where the sources live. A publish to the legacy
`mypaste/mypaste-relay` mirror rewrites it to `github.com/mypaste/mypaste-relay`
there; the source of truth is this directory.

MIT. See the repository [LICENSE](../../LICENSE).
