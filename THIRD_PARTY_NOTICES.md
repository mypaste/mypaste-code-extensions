# Third-party notices

This repository vendors no third-party source in its own tree. Two third-party
JavaScript libraries reach an extension archive through the build, from the
versions pinned in `package.json` and `bun.lock`: Prettier — `scripts/vendor_prettier.py`
copies it into `com.mypaste.code-edit`'s runtime as `engines/prettier/`, and
`scripts/build-surfaces.mjs` bundles its standalone build with the babel and
estree plugins into `com.mypaste.json`'s page (`preview.html`) — and sqlriver,
which the same build bundles into `com.mypaste.sql`'s page. Two Go modules are
linked into `com.mypaste.music`'s binary, from the versions pinned in its
`go.mod` and `go.sum`: go-quickjs and go-intl.

## Prettier

- Version: 3.6.2 (pinned in `devDependencies.prettier`)
- Project: https://github.com/prettier/prettier
- License: MIT
- Files copied: `standalone.mjs`, `LICENSE`, and the parser plugins each
  package names — `plugins/postcss.mjs`, `plugins/yaml.mjs` for code-edit;
  `plugins/babel.mjs`, `plugins/estree.mjs` for json. Code-edit's archive also
  carries a generated `VERSION` file naming the version and project address.
- Purpose: CSS and YAML formatting inside code-edit's private runtime, and JSON
  formatting inside the JSON package's page. Both avoid depending on a
  formatter installed on the user's machine; code-edit still needs Node to run
  its vendored build, while json's build is compiled into the page and runs
  with no Node at all.

The MIT license text travels with code-edit as `engines/prettier/LICENSE`, and
is embedded in the head of json's `preview.html` as an HTML comment because the
page is the whole archive. The same text is reproduced here.

```text
Copyright © James Long and contributors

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
```

## sqlriver

- Version: 2.0.0 (`dependencies.sqlriver`, `^2.0.0`)
- Project: https://github.com/vinsidious/sqlriver
- License: MIT
- Files bundled: the published ESM entry and its included modules, minified by
  esbuild into `com.mypaste.sql`'s `preview.html`.
- Purpose: parsing the SQL workspace's buffer into an AST and laying it out
  under Simon Holywell's SQL Style Guide. The page keeps its own tokenizer for
  syntax highlighting and compression; sqlriver supplies the grammar, the
  recovery-mode scan and the formatter, and runs inside the page with no
  process and no network access.

The MIT license text is embedded in the head of sql's `preview.html` as an
HTML comment because the page is the whole archive. The same text is
reproduced here.

```text
MIT License

Copyright (c) 2026 Vince Coppola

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
```

## go-quickjs and go-intl

- Versions: `github.com/go-quickjs/go-quickjs` v0.46.0 and
  `github.com/go-quickjs/go-intl` v0.9.0 (pinned in
  `plugins/com.mypaste.music/src/go.mod` and `go.sum`)
- Projects: https://github.com/go-quickjs/go-quickjs and
  https://github.com/go-quickjs/go-intl
- Licenses: MIT (go-quickjs); Unicode License V3 (go-intl)
- Files bundled: statically linked into the `music` binaries for darwin arm64
  and amd64; no source is copied into the repository or the archive.
- Purpose: running YesPlayMusic source plugins. Each plugin's `search`,
  `stream` and `lyrics` exports execute in a QuickJS instance created per call,
  with a deadline and a request cap; go-intl supplies the internationalisation
  data that engine expects. The plugin can reach only the destinations it
  declares for that call, through the host's `network.managed` proxy.

The MIT license text for go-quickjs:

```text
MIT License

Copyright (c) 2026 The go-quickjs Authors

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
```

The Unicode License V3 text for go-intl:

```text
UNICODE LICENSE V3

COPYRIGHT AND PERMISSION NOTICE

Copyright © 2026 The go-intl Authors

NOTICE TO USER: Carefully read the following legal agreement. BY
DOWNLOADING, INSTALLING, COPYING OR OTHERWISE USING DATA FILES, AND/OR
SOFTWARE, YOU UNEQUIVOCALLY ACCEPT, AND AGREE TO BE BOUND BY, ALL OF THE
TERMS AND CONDITIONS OF THIS AGREEMENT. IF YOU DO NOT AGREE, DO NOT
DOWNLOAD, INSTALL, COPY, DISTRIBUTE OR USE THE DATA FILES OR SOFTWARE.

Permission is hereby granted, free of charge, to any person obtaining a
copy of data files and any associated documentation (the "Data Files") or
software and any associated documentation (the "Software") to deal in the
Data Files or Software without restriction, including without limitation
the rights to use, copy, modify, merge, publish, distribute, and/or sell
copies of the Data Files or Software, and to permit persons to whom the
Data Files or Software are furnished to do so, provided that either (a)
this copyright and permission notice appear with all copies of the Data
Files or Software, or (b) this copyright and permission notice appear in
associated Documentation.

THE DATA FILES AND SOFTWARE ARE PROVIDED "AS IS", WITHOUT WARRANTY OF ANY
KIND, EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF
MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT OF
THIRD PARTY RIGHTS.

IN NO EVENT SHALL THE COPYRIGHT HOLDER OR HOLDERS INCLUDED IN THIS NOTICE
BE LIABLE FOR ANY CLAIM, OR ANY SPECIAL INDIRECT OR CONSEQUENTIAL DAMAGES,
OR ANY DAMAGES WHATSOEVER RESULTING FROM LOSS OF USE, DATA OR PROFITS,
WHETHER IN AN ACTION OF CONTRACT, NEGLIGENCE OR OTHER TORTIOUS ACTION,
ARISING OUT OF OR IN CONNECTION WITH THE USE OR PERFORMANCE OF THE DATA
FILES OR SOFTWARE.

Except as contained in this notice, the name of a copyright holder shall
not be used in advertising or otherwise to promote the sale, use or other
dealings in these Data Files or Software without prior written
authorization of the copyright holder.
```
