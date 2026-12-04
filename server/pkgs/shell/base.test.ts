import { describe, expect, it } from "vitest";

import { shell } from "./index";

describe("shell value helpers", () => {
  it("replaces rendered content and preserves an empty node", () => {
    expect(shell.replace(() => "apt update", "update", "upgrade")()).toBe(
      "apt upgrade",
    );
    expect(shell.replace(() => null, /update/, "upgrade")()).toBeNull();
  });

  it("renders optional sudo, boolean and keyed arguments", () => {
    expect(shell.sudo(true)()).toBe("sudo");
    expect(shell.sudo(false)()).toBeNull();
    expect(shell.boolArg("-D", true)()).toBe("-D");
    expect(shell.boolArg("-D", false)()).toBeNull();
    expect(shell.optionalArg("--config", "config.yaml")()).toBe(
      "--config config.yaml",
    );
    expect(shell.optionalArg("--config", "config.yaml", "=")()).toBe(
      "--config=config.yaml",
    );
    expect(shell.optionalArg("--config", false)()).toBeNull();
    expect(shell.optionalArg("--config")()).toBeNull();
  });

  it("serializes JSON with readable indentation", () => {
    expect(shell.json({ enabled: true, count: 2 })).toBe(
      '{\n  "enabled": true,\n  "count": 2\n}',
    );
  });
});

describe("shell composition", () => {
  it("joins scripts and blocks while omitting empty nodes", () => {
    expect(shell.script(["first", () => null, "second"])()).toBe(
      "first\n\nsecond",
    );
    expect(shell.block(["first", () => null, "second"])()).toBe(
      "first\nsecond",
    );
    expect(shell.script([() => null])()).toBeNull();
  });

  it("renders non-empty scripts with exactly one trailing newline", () => {
    expect(shell.render(shell.block(["first", "second"]))).toBe(
      "first\nsecond\n",
    );
    expect(shell.render(() => "content\n\n")).toBe("content\n");
    expect(shell.render(() => null)).toBe("");
    expect(shell.render(() => "")).toBe("");
  });

  it("joins an unwrapped command on one line", () => {
    expect(shell.line.nowrap(["apt-get install -y", "docker-ce", "docker-ce-cli"])()).toBe(
      "apt-get install -y docker-ce docker-ce-cli",
    );
  });

  it("wraps long commands without dropping their final argument", () => {
    expect(shell.line(["one", "two", "three"], { lineWidth: 8 })()).toBe(
      "one two \\\n  three",
    );
    expect(shell.line(["apt-get", "update"])()).toBe("apt-get update");
    expect(shell.line([() => null])()).toBeNull();
  });
});

describe("shell heredoc", () => {
  it("creates an expanding heredoc and normalizes its final newline", () => {
    expect(shell.heredoc("install /dev/stdin /tmp/config", "content")()).toBe(
      "install /dev/stdin /tmp/config <<EOF\ncontent\nEOF",
    );
    expect(shell.heredoc("command", "content\n\n")()).toBe(
      "command <<EOF\ncontent\nEOF",
    );
  });

  it("supports quoted and custom delimiters", () => {
    expect(
      shell.heredoc("command", "$HOME", { expand: false })(),
    ).toBe("command <<'EOF'\n$HOME\nEOF");
    expect(
      shell.heredoc("command", "content", { delimiter: "CONFIG" })(),
    ).toBe("command <<CONFIG\ncontent\nCONFIG");
  });

  it("handles an empty body and preserves empty nodes", () => {
    expect(shell.heredoc("command", "")()).toBe("command <<EOF\nEOF");
    expect(shell.heredoc("command", () => null)()).toBeNull();
    expect(shell.heredoc(() => null, "content")()).toBeNull();
  });
});
