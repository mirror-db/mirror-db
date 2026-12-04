import { afterEach, describe, expect, it, vi } from "vitest";

import { UbuntuReleases } from "@server/conf/apt/presets/os";

import { createUbuntuFormState, formatUbuntuError } from "./options";
import {
  createUbuntuInstallScript,
  renderUbuntuConfiguration,
} from "./render";

afterEach(() => {
  vi.restoreAllMocks();
});

describe("renderUbuntuConfiguration", () => {
  it("renders the default LTS release without fetching", async () => {
    const fetchSpy = vi.spyOn(globalThis, "fetch");
    const result = await renderUbuntuConfiguration(
      createUbuntuFormState(),
      "https://relay.example.com:8443",
    );

    expect(result.filename).toBe("ubuntu.sources");
    expect(result.source).toContain(
      "URIs: https://relay.example.com:8443/ubuntu/\n",
    );
    expect(result.source).toContain(
      "Suites: resolute resolute-updates resolute-backports resolute-security",
    );
    expect(result.source).toContain(
      "Components: main restricted universe multiverse",
    );
    expect(result.source).toContain(
      "Signed-By: /usr/share/keyrings/ubuntu-archive-keyring.gpg",
    );
    expect(fetchSpy).not.toHaveBeenCalled();
  });

  it("passes suite, component, architecture and protocol overrides", async () => {
    const state = createUbuntuFormState("24.04");
    state.suites = ["noble", "noble-security"];
    state.components = [];
    state.architectures = ["arm64"];
    state.protocol = "http";

    const { source } = await renderUbuntuConfiguration(
      state,
      "https://mirs.uk",
    );
    expect(source).toContain("URIs: http://mirs.uk/ubuntu/");
    expect(source).toContain("Suites: noble noble-security\n");
    expect(source).toContain("Architectures: arm64");
    expect(source).not.toContain("Components:");
  });

  it("uses ubuntu.sources for every release", async () => {
    for (const { version } of UbuntuReleases) {
      const result = await renderUbuntuConfiguration(
        createUbuntuFormState(version),
        "https://mirs.uk",
      );
      expect(result.filename).toBe("ubuntu.sources");
      expect(result.script).toContain("/etc/apt/sources.list.d/ubuntu.sources");
    }
  });

  it("rejects an empty Suites override with an Ubuntu-specific message", async () => {
    const state = createUbuntuFormState();
    state.suites = [];
    await expect(
      renderUbuntuConfiguration(state, "https://mirs.uk"),
    ).rejects.toThrow(/suites must not be empty/);
    expect(formatUbuntuError(new Error("suites must not be empty"))).toBe(
      "至少保留一个 suite。",
    );
  });

  it("rejects invalid free-form tokens with the shared validator", async () => {
    const state = createUbuntuFormState();
    state.customComponents = "main,invalid token";
    await expect(
      renderUbuntuConfiguration(state, "https://mirs.uk"),
    ).rejects.toThrow(/invalid components value/);
  });
});

describe("createUbuntuInstallScript", () => {
  it("uses a quoted heredoc and exactly the rendered source", () => {
    const source = "Types: deb\nSuites: resolute\n";
    expect(createUbuntuInstallScript(source)).toBe(
      "install -m 0644 /dev/stdin /etc/apt/sources.list.d/ubuntu.sources <<'EOF'\n" +
        source +
        "EOF\n",
    );
  });
});
