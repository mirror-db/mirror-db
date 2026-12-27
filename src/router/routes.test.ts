import { describe, expect, it } from "vitest";
import { createMemoryHistory, createRouter } from "vue-router";
import {
  coreWebRoutes,
  directoryMounts,
  directoryRouteName,
  webRoutes,
} from "@server/web-routes";
import { routes } from "./routes";

const router = createRouter({ history: createMemoryHistory(), routes });

describe("SPA route catalog", () => {
  it("matches every fixed route declared by the server", () => {
    for (const route of coreWebRoutes) {
      expect(router.resolve(route.path).name).toBe(route.name);
    }
  });

  it("matches the shared APT index and both CodePage resources", () => {
    expect(router.resolve("/conf/apt/").name).toBe(webRoutes.aptIndex.name);
    expect(router.resolve("/conf/apt/debian-12.sources").name).toBe(webRoutes.aptSource.name);
    expect(router.resolve("/scripts/oci/docker.sh?sudo=true").name).toBe(webRoutes.ociScript.name);
  });

  it("matches the use-gget guide page", () => {
    expect(router.resolve("/scripts/use-gget").name).toBe(webRoutes.useGgetScript.name);
  });

  it("matches root and nested paths for every browsable mirror", () => {
    for (const mount of directoryMounts) {
      expect(router.resolve(`/${mount}`).name).toBe(directoryRouteName(mount));
      expect(router.resolve(`/${mount}/`).name).toBe(directoryRouteName(mount));
      expect(router.resolve(`/${mount}/dists/stable/`).name).toBe(directoryRouteName(mount));
    }
  });

  it("does not treat passthrough mounts or unknown pages as directories", () => {
    expect(directoryMounts).not.toContain("npm");
    expect(directoryMounts).not.toContain("pigsty");
    expect(router.resolve("/not-a-page").name).toBe("not-found");
    expect(router.resolve("/npm/").name).toBe("not-found");
  });
});
