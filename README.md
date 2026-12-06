# mirror-db

Multi-registry OCI and package mirror on Cloudflare Workers, with a Vue SPA for client configuration tools.

## Frontend development

Acrux UI is consumed through its npm source package and the shadcn-vue registry. Shared components come from `@geektr.cloud/acrux-ui/*`; project extensions that are not yet published remain editable registry source under `src/components/acrux-ui/`. `components.json` configures the `@acrux` namespace and the standard `src/components/acrux-ui/` + `src/components/ui/` layout.

Refresh registry components selectively and merge local extensions instead of overwriting the whole group:

```sh
pnpx shadcn-vue add @acrux/base @acrux/display @acrux/page
```

The application uses only public npm barrels or the registry source layout; no adjacent Acrux checkout or local package link is required.

```sh
pnpm dev
pnpm test
pnpm type-check
pnpm build
```

The SPA owns `/`, `/about` and `/guide/debian`. Other unknown paths remain real 404 responses, and paths such as `/debian` belong to their mirrors.

## Debian source generator

`/guide/debian` reuses the APT preset registry, query parser and deb822 renderer from `server/conf/apt/` directly in the browser. It does not call `/conf/apt`. The HTTP handler injects the real inline-key loader; the browser module supplies its own loader so Worker and OpenPGP key code stay outside the client bundle.
