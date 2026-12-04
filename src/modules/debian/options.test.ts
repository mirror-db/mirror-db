import { describe, expect, it } from "vitest";

import {
  createDebianFormState,
  createDebianQuery,
  formatDebianError,
  getDebianRelease,
} from "./options";

describe("Debian form options", () => {
  it.each(["12", "13", "14"])(
    "omits every default query field for Debian %s",
    (version) => {
      expect(createDebianQuery(createDebianFormState(version)).toString()).toBe(
        "",
      );
    },
  );

  it("uses only canonical parameters and preserves token order", () => {
    const state = createDebianFormState();
    state.suites = ["trixie"];
    state.customSuites = "trixie-backports, sid";
    state.components = ["main"];
    state.customComponents = "contrib, main";
    state.architectures = ["amd64"];
    state.customArchitectures = "arm64,amd64";
    state.protocol = "http";

    const query = createDebianQuery(state);
    expect([...query.keys()]).toEqual([
      "suites",
      "components",
      "architectures",
      "protocol",
    ]);
    expect(query.get("suites")).toBe("trixie,trixie-backports,sid");
    expect(query.get("components")).toBe("main,contrib");
    expect(query.get("architectures")).toBe("amd64,arm64");
    expect(query.get("protocol")).toBe("http");
  });

  it("represents an explicitly empty Components field", () => {
    const state = createDebianFormState();
    state.components = [];
    expect(createDebianQuery(state).toString()).toBe("components=");
  });

  it("resets each release to its published defaults", () => {
    const forky = createDebianFormState("14");
    expect(forky.suites).toEqual(["forky"]);
    expect(getDebianRelease("13").codename).toBe("trixie");
    expect(() => getDebianRelease("11")).toThrow(/Unknown Debian release/);
  });

  it("presents validation failures in Chinese", () => {
    expect(formatDebianError(new Error("suites must not be empty"))).toBe(
      "至少保留一个 archive suite。",
    );
    expect(
      formatDebianError(new Error("invalid components value: bad token")),
    ).toBe("Components 包含无效值：bad token");
    expect(formatDebianError(new Error("unexpected"))).toBe(
      "生成配置时发生错误，请检查选项后重试。",
    );
  });
});
