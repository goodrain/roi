# Embedded fio binaries

ROI embeds both executables and selects by the remote node's architecture.
These are fio 3.42 static Linux binaries with the official musl header fix.

- Base source: [fio-3.42](https://github.com/axboe/fio/tree/ab77643023f5d7e3c1b71a7576a564f368bf577a)
- Applied upstream fix: [a84eece62edd46c1f4c8047f1052ac6181fc8b3e](https://github.com/axboe/fio/commit/a84eece62edd46c1f4c8047f1052ac6181fc8b3e)
- Verified build and corresponding source archive: [GitHub Actions run 34456660165](https://github.com/zzzhangqi/fio/actions/runs/34456660165), artifact `fio-linux-static`
- fio license: [COPYING](COPYING). Preserve fio's license and corresponding source with redistribution.

| File | SHA256 |
| --- | --- |
| `fio-amd64` | `ec5fa6edc5c2eda2c1c7942aa6b4100362ecb771278e8b1d7e15949599c0b9e3` |
| `fio-arm64` | `21c5d2c41b9e8f800b0d7a446deef6fcff758bad18ae71b419772cda52870902` |

`embed.go` verifies these digests before use. Update binaries, digests and this
provenance record together when deliberately upgrading fio. Tests inspect ELF
architecture and reject dynamic loaders or imported shared libraries.
