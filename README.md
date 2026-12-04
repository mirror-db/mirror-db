# mirror-db

Multi-registry OCI and package mirror on Cloudflare Workers, with a Vue SPA for client configuration tools.

## Frontend development

The SPA uses source-only Acrux packages linked from a sibling checkout:

```text
github.com/
  mirror-db/mirror-db/
  geektr-cloud/arcux/
```

Run `pnpm install` in both checkouts. The local `link:` dependencies in `package.json` intentionally require this layout; they are not standalone npm releases.

```sh
pnpm dev
pnpm test
pnpm type-check
pnpm build
```

The SPA owns `/`, `/about` and `/guide/debian`. Other unknown paths remain real 404 responses, and paths such as `/debian` belong to their mirrors.

## Debian source generator

`/guide/debian` reuses the APT preset registry, query parser and deb822 renderer from `server/conf/apt/` directly in the browser. It does not call `/conf/apt`. The HTTP handler injects the real inline-key loader; the browser module supplies its own loader so Worker and OpenPGP key code stay outside the client bundle.
