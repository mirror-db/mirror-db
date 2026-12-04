import { describe, expect, it } from "vitest";

import {
  createMdbEndpoints,
  MdbOciHosts,
} from "./endpoint-catalog";

const current = {
  origin: "https://relay.example.com:8443",
  protocol: "https:",
  host: "relay.example.com:8443",
};

describe("createMdbEndpoints", () => {
  it("keeps the active relay origin and port", () => {
    const endpoints = createMdbEndpoints(current);
    expect(endpoints.server).toBe("https://relay.example.com:8443");
    expect(endpoints.npm).toBe("https://relay.example.com:8443/npm");
    expect(endpoints.conf.apt).toBe("https://relay.example.com:8443/conf/apt");
    expect(endpoints.apt.debianSecurity).toBe(
      "https://relay.example.com:8443/debian-security",
    );
    expect(endpoints.files.debianSnapshot).toBe(
      "https://relay.example.com:8443/debian-snapshot",
    );
  });

  it("builds every OCI host from the current protocol and host", () => {
    const endpoints = createMdbEndpoints(current);
    expect(Object.keys(endpoints.oci)).toEqual(MdbOciHosts);
    for (const name of MdbOciHosts) {
      expect(endpoints.oci[name]).toBe(
        `https://${name}.relay.example.com:8443`,
      );
    }
  });

  it("does not force HTTPS on a plain-HTTP development origin", () => {
    const endpoints = createMdbEndpoints({
      origin: "http://mirs.uk:5173",
      protocol: "http:",
      host: "mirs.uk:5173",
    });
    expect(endpoints.oci.dcr).toBe("http://dcr.mirs.uk:5173");
  });
});
