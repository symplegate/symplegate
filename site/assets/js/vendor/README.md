# Vendored scripts

The site loads these scripts from itself, so the build fetches nothing and a reader's browser asks no other host (spec 012, Generator). Each file is the one of its npm package, taken from the tarball after its `integrity` matched the registry.

| File | Package | Version | SHA-256 of the file | License |
| --- | --- | --- | --- | --- |
| `flexsearch.bundle.min.js` | `flexsearch`, `dist/flexsearch.bundle.min.js` | 0.8.143 | `433e941a8a573ebb9931fc16fc75266ab6b93f569ac2fb4f3dc66882e0416f4c` | Apache-2.0, [../../../licenses/flexsearch.txt](../../../licenses/flexsearch.txt) |
| `mermaid.min.js` | `mermaid`, `dist/mermaid.min.js` | 13.0.0 | `bf855332d909c8a5ec994c173e012110dea009ff1fc5d562cd736a76d4971bc5` | MIT, [../../../licenses/mermaid.txt](../../../licenses/mermaid.txt) and its [third-party notices](../../../licenses/mermaid-third-party-notices.txt) |

Hextra names the FlexSearch version it is built for in `layouts/_partials/scripts/search.html`; keep the two equal. To update a script, take the file from the package of the new version, check its integrity against the registry, and change the version and the checksum here.
