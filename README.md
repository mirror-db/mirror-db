# mirror-db

Multi-registry OCI and package mirror on Cloudflare Workers, with a Vue SPA for client configuration tools.

## Frontend development

Acrux UI is consumed as editable source through the shadcn-vue registry. `components.json` configures the `@acrux` namespace and the standard `src/components/acrux-ui/` + `src/components/ui/` layout. Refresh the installed groups with:

```sh
pnpm exec shadcn-vue add @acrux/base @acrux/display @acrux/page --overwrite --yes
```

The application imports their public barrels through `@/components/acrux-ui/*`; no adjacent Acrux checkout or local package link is required.

```sh
pnpm dev
pnpm test
pnpm type-check
pnpm build
```

The SPA owns `/`, `/about` and `/guide/debian`. Other unknown paths remain real 404 responses, and paths such as `/debian` belong to their mirrors.

## Debian source generator

`/guide/debian` reuses the APT preset registry, query parser and deb822 renderer from `server/conf/apt/` directly in the browser. It does not call `/conf/apt`. The HTTP handler injects the real inline-key loader; the browser module supplies its own loader so Worker and OpenPGP key code stay outside the client bundle.
