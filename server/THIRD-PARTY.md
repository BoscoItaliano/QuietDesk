# Third-party notices for QuietDesk Server

The service uses the following Go modules. The versioned module sources contain the license texts and copyright notices.

| Module | Pinned version | License |
| --- | --- | --- |
| [golang.org/x/crypto](https://go.googlesource.com/crypto/+/refs/tags/v0.55.0/LICENSE) | v0.55.0 | BSD-3-Clause |
| [golang.org/x/time](https://go.googlesource.com/time/+/refs/tags/v0.15.0/LICENSE) | v0.15.0 | BSD-3-Clause |
| [modernc.org/sqlite](https://pkg.go.dev/modernc.org/sqlite@v1.59.0?tab=licenses) | v1.59.0 | BSD-3-Clause. Upstream SQLite is in the public domain. |
| [github.com/dustin/go-humanize](https://github.com/dustin/go-humanize/blob/v1.0.1/LICENSE) | v1.0.1 | MIT |
| [github.com/google/uuid](https://github.com/google/uuid/blob/v1.6.0/LICENSE) | v1.6.0 | BSD-3-Clause |
| [github.com/mattn/go-isatty](https://github.com/mattn/go-isatty/blob/v0.0.24/LICENSE) | v0.0.24 | MIT |
| [github.com/ncruces/go-strftime](https://github.com/ncruces/go-strftime/blob/v1.0.0/LICENSE) | v1.0.0 | MIT |
| [github.com/remyoudompheng/bigfft](https://github.com/remyoudompheng/bigfft/blob/24d4a6f8daec/LICENSE) | v0.0.0-20230129092748-24d4a6f8daec | BSD-3-Clause |
| [golang.org/x/sys](https://go.googlesource.com/sys/+/refs/tags/v0.47.0/LICENSE) | v0.47.0 | BSD-3-Clause |
| [modernc.org/libc](https://pkg.go.dev/modernc.org/libc@v1.75.7?tab=licenses) | v1.75.7 | BSD-3-Clause |
| [modernc.org/mathutil](https://pkg.go.dev/modernc.org/mathutil@v1.7.1?tab=licenses) | v1.7.1 | BSD-3-Clause |
| [modernc.org/memory](https://pkg.go.dev/modernc.org/memory@v1.12.1?tab=licenses) | v1.12.1 | BSD-3-Clause |
| [github.com/beevik/etree](https://github.com/beevik/etree/blob/v1.8.1/LICENSE) | v1.8.1 | BSD-2-Clause |
| [github.com/crewjam/saml](https://github.com/crewjam/saml/blob/v0.6.3/LICENSE) | v0.6.3 | BSD-2-Clause |
| [github.com/jonboulle/clockwork](https://github.com/jonboulle/clockwork/blob/v0.5.0/LICENSE) | v0.5.0 | Apache-2.0 |
| [github.com/russellhaering/goxmldsig](https://github.com/russellhaering/goxmldsig/blob/v1.6.1/LICENSE) | v1.6.1 | Apache-2.0 |
| [github.com/golang-jwt/jwt/v5](https://github.com/golang-jwt/jwt/blob/v5.3.1/LICENSE) | v5.3.1 | MIT |
| [github.com/go-ldap/ldap/v3](https://github.com/go-ldap/ldap/blob/v3.4.14/LICENSE) | v3.4.14 | MIT |
| [github.com/go-asn1-ber/asn1-ber](https://github.com/go-asn1-ber/asn1-ber/blob/v1.5.8/LICENSE) | v1.5.8 | MIT |
| [github.com/Azure/go-ntlmssp](https://github.com/Azure/go-ntlmssp/blob/v0.1.1/LICENSE) | v0.1.1 | MIT |
| [github.com/glauth/ldap](https://github.com/glauth/ldap/blob/34c5f9b3cbf1/LICENSE) (test fixture) | 34c5f9b3cbf1 | BSD-3-Clause |
| [github.com/scim2/filter-parser/v2](https://github.com/scim2/filter-parser/blob/v2.3.1/LICENSE) | v2.3.1 | MIT |
| [github.com/q-uint/parser](https://github.com/q-uint/parser/blob/v0.3.1/LICENSE) | v0.3.1 | Apache-2.0 |
| [rsc.io/qr](https://pkg.go.dev/rsc.io/qr@v0.2.0?tab=licenses) | v0.2.0 | BSD-3-Clause |

The account service also uses the Go standard library. Its license and compiled-in third-party notices ship with the corresponding [Go source](https://go.dev/src/go/).

The account container uses the [Alpine Linux 3.23 image and packages](https://alpinelinux.org/) under their respective licenses. Compose runs [Headscale v0.29.8](https://github.com/juanfont/headscale/blob/v0.29.8/LICENSE) as a separate container under BSD-3-Clause.

The Docker integration check uses [NGINX 1.30.7](https://nginx.org/) under BSD-2-Clause for its temporary HTTPS proxy.
