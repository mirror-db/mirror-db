import { afterEach, describe, expect, it, vi } from "vitest";

import { createDebianFormState } from "./options";
import {
  createDebianInstallScript,
  renderDebianConfiguration,
} from "./render";

afterEach(() => {
  vi.restoreAllMocks();
});

describe("renderDebianConfiguration", () => {
  it("renders archive and fixed security stanzas without fetching", async () => {
    const fetchSpy = vi.spyOn(globalThis, "fetch");
    const result = await renderDebianConfiguration(
      createDebianFormState(),
      "https://relay.example.com:8443",
    );

    expect(result.filename).toBe("debian.sources");
    expect(result.source).toContain(
      "URIs: https://relay.example.com:8443/debian/\n",
    );
    expect(result.source).toContain(
      "URIs: https://relay.example.com:8443/debian-security/\n",
    );
    expect(result.source).toContain(
      "Suites: trixie trixie-updates trixie-backports",
    );
    expect(result.source).toContain("Suites: trixie-security");
    expect(result.source.match(/Signed-By:/g)).toHaveLength(2);
    expect(fetchSpy).not.toHaveBeenCalled();
  });

  it("passes overrides through the server's own query parser", async () => {
    const state = createDebianFormState("12");
    state.suites = ["bookworm"];
    state.components = [];
    state.architectures = ["arm64"];
    state.protocol = "http";

    const { source } = await renderDebianConfiguration(
      state,
      "https://mirs.uk",
    );
    expect(source).toContain("URIs: http://mirs.uk/debian/");
    expect(source).toContain("Suites: bookworm\n");
    expect(source).toContain("Suites: bookworm-security");
    expect(source).toContain("Architectures: arm64");
    expect(source).not.toContain("Components:");
  });

  it("uses debian.sources for every release", async () => {
    for (const version of ["12", "13", "14"]) {
      const result = await renderDebianConfiguration(
        createDebianFormState(version),
        "https://mirs.uk",
      );
      expect(result.filename).toBe("debian.sources");
      expect(result.script).toContain("/etc/apt/sources.list.d/debian.sources");
    }
  });

  it("rejects an empty Suites override instead of retaining stale output", async () => {
    const state = createDebianFormState();
    state.suites = [];
    await expect(
      renderDebianConfiguration(state, "https://mirs.uk"),
    ).rejects.toThrow(/suites must not be empty/);
  });

  it("rejects invalid free-form tokens with the shared validator", async () => {
    const state = createDebianFormState();
    state.customComponents = "main,invalid token";
    await expect(
      renderDebianConfiguration(state, "https://mirs.uk"),
    ).rejects.toThrow(/invalid components value/);
  });
});

describe("createDebianInstallScript", () => {
  it("uses a quoted heredoc and exactly the rendered source", () => {
    const source = "Types: deb\nSuites: trixie\n";
    expect(createDebianInstallScript(source)).toBe(
      "install -m 0644 /dev/stdin /etc/apt/sources.list.d/debian.sources <<'EOF'\n" +
        source +
        "EOF\n",
    );
  });
});
