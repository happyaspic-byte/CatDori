# Third-party notices

CatDori distributes a Go executable with a bundled web dashboard. The
release build collects the exact versions and complete license texts from
the Go dependency graph for all targets and the Vite dashboard build. Keep
`THIRD_PARTY_NOTICES.txt` with redistributed binaries. The same file is
embedded in the release dashboard. Run `make package` to regenerate it.
These notices describe third-party rights. They grant no additional rights
to other code.

## Go dependencies

The authoritative versions are in `go.mod` and `go.sum`. Module license
files, additional notices, patent grants where supplied and the Go runtime
license are collected by `scripts/build.mjs`. Some modules are used only on
specific operating systems.

| Component | Terms |
| --- | --- |
| Go runtime, standard library and golang.org/x packages | BSD-3-Clause |
| github.com/can1357/oh-my-pi/sdk/go/omp-rpc | MIT |
| github.com/dustin/go-humanize, github.com/mattn/go-isatty, github.com/ncruces/go-strftime, github.com/robfig/cron/v3 | MIT |
| github.com/gofrs/flock, github.com/google/uuid, github.com/remyoudompheng/bigfft, github.com/spf13/pflag | BSD-3-Clause |
| github.com/gorilla/websocket | BSD-2-Clause |
| github.com/inconshreveable/mousetrap, github.com/spf13/cobra | Apache-2.0 |
| modernc.org/libc, modernc.org/mathutil, modernc.org/memory, modernc.org/sqlite | BSD-3-Clause and included upstream notices, including musl, public-domain SQLite and MIT-licensed sqlite-vec |

## Embedded browser assets

`web/package-lock.json` pins the dashboard dependencies. Vite includes their
notices in `licenses.txt` and the packaging script includes that file in the
combined bundle. React, React DOM, scheduler, @types/react and csstype
are MIT licensed. Lucide uses ISC and includes MIT-licensed Feather
derivatives. Inter and Noto Sans KR font software are licensed under
SIL Open Font License 1.1.

## External tools and design references

- [Oh My Pi](https://github.com/can1357/oh-my-pi) is installed separately.
  CatDori imports its official Go RPC SDK. The SDK's MIT license follows.
- [OMP Superkit](https://github.com/dbc-hbin/omp-superkit) is optional,
  distributed separately and MIT licensed at the revision analyzed.
- [Cataly](https://github.com/vntrevx/Cataly) was analyzed at its MIT-licensed
  revision. Earlier releases through 0.2.10 had different terms.
- [Dori Superagent](https://github.com/sisyphuslabs/dori-superagent) has a
  Sustainable Use License restricting use and redistribution. CatDori uses
  an independent implementation and distributes none of its code, prompts,
  tests or assets.

See the [analysis notes](docs/analysis/) for source revisions and file
references. Installing a separate program may entail additional terms.

## Oh My Pi Go RPC SDK license

MIT License

Copyright (c) 2025 Mario Zechner
Copyright (c) 2025-2026 Can Bölük
Copyright (c) 2026 Stencil Labs, Inc.

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
