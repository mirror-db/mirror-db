# mirror-db

Multi-registry OCI and package mirror on Cloudflare Workers, with a Vue SPA for client configuration tools.

## Frontend development

Acrux Vue UI is consumed as editable source through the shadcn-vue registry. The application imports the public group barrels under `@/components/acrux-ui/*`; `@geektr.cloud/acrux-core` remains an npm dependency for non-UI helpers and shared types. `components.json` configures the `@acrux` namespace and the standard `src/components/acrux-ui/` + `src/components/ui/` layout.

To update every installed Acrux group, run:

```sh
pnpx shadcn-vue@latest add @acrux/base @acrux/display @acrux/fields @acrux/page @acrux/actions --overwrite --yes
```

The command overwrites registry-managed files. Review `git diff` and preserve intentional local changes before committing. No adjacent Acrux checkout or local package link is required.

```sh
pnpm dev
pnpm test
pnpm type-check
pnpm build
```

The SPA owns `/`, `/about` and `/guide/debian`. Other unknown paths remain real 404 responses, and paths such as `/debian` belong to their mirrors.

## Debian source generator

`/guide/debian` reuses the APT preset registry, query parser and deb822 renderer from `server/conf/apt/` directly in the browser. It does not call `/conf/apt`. The HTTP handler injects the real inline-key loader; the browser module supplies its own loader so Worker and OpenPGP key code stay outside the client bundle.
